package sevenz

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

func TestNumberEncoding(t *testing.T) {
	cases := []struct {
		v    uint64
		want []byte
	}{
		{0, []byte{0x00}},
		{127, []byte{0x7F}},
		{128, []byte{0x80, 0x80}},
		{16383, []byte{0xBF, 0xFF}},
		{16384, []byte{0xC0, 0x00, 0x40}},
		{1 << 56, []byte{0xFF, 0, 0, 0, 0, 0, 0, 0, 0x01}},
	}
	for _, c := range cases {
		got := number(c.v)
		if !bytes.Equal(got, c.want) {
			t.Errorf("number(%d) = % X, want % X", c.v, got, c.want)
		}
		if numberLen(c.v) != len(c.want) {
			t.Errorf("numberLen(%d) = %d, want %d", c.v, numberLen(c.v), len(c.want))
		}
	}
}

func TestNumberEncodingIsShortestAtEveryBoundary(t *testing.T) {
	for e := 0; e < 8; e++ {
		limit := uint64(1) << (7 * (e + 1))
		if l := len(number(limit - 1)); l != e+1 {
			t.Errorf("number(2^%d - 1) has %d bytes, want %d", 7*(e+1), l, e+1)
		}
		want := e + 2
		if e == 7 {
			want = 9
		}
		if l := len(number(limit)); l != want {
			t.Errorf("number(2^%d) has %d bytes, want %d", 7*(e+1), l, want)
		}
	}
}

func TestCheckPath(t *testing.T) {
	valid := []string{"a/b.srt", norm.NFC.String("Ä.mkv")}
	for _, p := range valid {
		if err := CheckPath(p); err != nil {
			t.Errorf("CheckPath(%q) = %v, want nil", p, err)
		}
	}
	invalid := []string{"", "/a", "a/", "a//b", "a/./b", "../a", "a/..", "a\\b", "a\x00", "a\tb", "a\nb", "a\x7f", "a\u0085b", strings.Repeat("a", 256), "d/" + strings.Repeat("ä", 128),
		norm.NFD.String("Ä.mkv"), "\xff"}
	for _, p := range invalid {
		if err := CheckPath(p); err == nil {
			t.Errorf("CheckPath(%q) = nil, want an error", p)
		}
	}
}

func TestArrangeOrdersBySizeThenPath(t *testing.T) {
	in := []Entry{
		{Path: "b", Size: 5},
		{Path: "a", Size: 5},
		{Path: "big", Size: 900},
		{Path: "dir", Dir: true},
		{Path: "empty", Size: 0},
	}
	orig := append([]Entry(nil), in...)
	got, err := Arrange(in)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"dir", "empty", "a", "b", "big"}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d", len(got), len(want))
	}
	for i, p := range want {
		if got[i].Path != p {
			t.Errorf("entry %d is %q, want %q", i, got[i].Path, p)
		}
	}
	for i := range in {
		if in[i] != orig[i] {
			t.Fatal("Arrange modified its input")
		}
	}
}

func TestArrangeRejects(t *testing.T) {
	many := make([]Entry, 65536)
	for i := range many {
		many[i] = Entry{Path: "f" + strconv.Itoa(i), Size: 1}
	}
	cases := map[string][]Entry{
		"invalid path":       {{Path: "a//b", Size: 1}},
		"duplicate":          {{Path: "a", Size: 1}, {Path: "a", Size: 2}},
		"case only":          {{Path: "Film.mkv", Size: 1}, {Path: "film.mkv", Size: 2}},
		"file and level":     {{Path: "a", Size: 1}, {Path: "a/b", Size: 2}},
		"empty dir as level": {{Path: "a", Dir: true}, {Path: "a/b", Size: 2}},
		"no content":         {{Path: "a", Size: 0}, {Path: "d", Dir: true}},
		"nothing":            {},
		"too many":           many,
		"negative size":      {{Path: "a", Size: -1}, {Path: "b", Size: 1}},
		"dir with size":      {{Path: "d", Dir: true, Size: 3}, {Path: "b", Size: 1}},
	}
	for name, entries := range cases {
		if _, err := Arrange(entries); err == nil {
			t.Errorf("%s: Arrange succeeded, want an error", name)
		}
	}
}

func TestArrangeLimitIsInclusive(t *testing.T) {
	many := make([]Entry, 65535)
	for i := range many {
		many[i] = Entry{Path: "f" + strconv.Itoa(i), Size: 1}
	}
	if _, err := Arrange(many); err != nil {
		t.Errorf("65535 entries: %v", err)
	}
}

func TestReaderRulesSkipOnlyTheCaseFold(t *testing.T) {
	entries := []Entry{{Path: "Film.mkv", Size: 1}, {Path: "film.mkv", Size: 2}}
	if _, err := arrange(entries, false); err != nil {
		t.Errorf("non-strict arrange rejected a case-only difference: %v", err)
	}
	if _, err := arrange([]Entry{{Path: "a", Size: 1}, {Path: "a", Size: 2}}, false); err == nil {
		t.Error("non-strict arrange accepted a duplicate")
	}
}

// Spec §13.3: an entry and a level of another path that differ only in case
// clash on a case-insensitive file system; the writer refuses them, the
// reader does not. Levels of two paths may differ in case: they only merge.
func TestCaseFoldCoversLevels(t *testing.T) {
	for name, entries := range map[string][]Entry{
		"file and level":      {{Path: "a", Size: 1}, {Path: "A/b", Size: 2}},
		"empty dir and level": {{Path: "Extras", Dir: true}, {Path: "extras/x", Size: 2}},
		"deeper level":        {{Path: "S1/E1", Size: 1}, {Path: "s1/e1/x", Size: 2}},
	} {
		_, err := Arrange(entries)
		if err == nil || !strings.Contains(err.Error(), "differ only in case") {
			t.Errorf("%s: Arrange = %v; want the case refusal", name, err)
		}
		if _, err := arrange(entries, false); err != nil {
			t.Errorf("%s: the reader's rules rejected it: %v", name, err)
		}
	}
	if _, err := Arrange([]Entry{{Path: "Disc/a", Size: 1}, {Path: "disc/b", Size: 2}}); err != nil {
		t.Errorf("levels that differ only in case: %v; want them accepted", err)
	}
}
