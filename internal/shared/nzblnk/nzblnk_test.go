package nzblnk

import (
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/token"
)

func newToken(t *testing.T) token.Token {
	t.Helper()
	tok, err := token.New(1_000_000, 128, "mkv", 10)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestParsesAUS3Link(t *testing.T) {
	tok := newToken(t)
	l, err := ParseLink("nzblnk:?t=Mountain.Hike.2026.1080p&h=" + tok.String())
	if err != nil {
		t.Fatal(err)
	}
	if l.Title != "Mountain.Hike.2026.1080p" {
		t.Errorf("title %q", l.Title)
	}
	if l.Token.String() != tok.String() {
		t.Error("token differs")
	}
	if want := "Mountain.Hike.2026.1080p.mkv"; l.Path() != want {
		t.Errorf("path %q, want %q — the title is taken unchanged (Spec §11.3)", l.Path(), want)
	}
}

// Spec §11.1: order carries no meaning, p and g are read and discarded,
// anything else is ignored.
func TestParameterOrderAndExtrasDoNotMatter(t *testing.T) {
	tok := newToken(t)
	l, err := ParseLink("nzblnk:?h=" + tok.String() + "&x=1&p=secret&g=a.b.test&t=Mountain+Hike+(2026)")
	if err != nil {
		t.Fatal(err)
	}
	if l.Title != "Mountain Hike (2026)" {
		t.Errorf("title %q", l.Title)
	}
}

func TestAcceptsTheDoubleSlashForm(t *testing.T) {
	tok := newToken(t)
	if _, err := ParseLink("nzblnk://?t=A&h=" + tok.String()); err != nil {
		t.Fatal(err)
	}
}

// The foreign reference: the example from nzblnk.info is a classic link
// and must be recognised as not ours (Spec §11.2).
func TestClassicLinkFromTheSpecIsForeign(t *testing.T) {
	_, err := ParseLink("nzblnk:?t=Our+Sommervacation&h=fbzzreinpngvba&g=a.b.documentaries&p=v4c4t10n4tw1n")
	if !IsForeign(err) {
		t.Fatalf("got %v, want a foreign link", err)
	}
}

// The CRC is what makes recognition dependable: a damaged token is not a
// US3 link, however much it looks like one.
func TestDamagedTokenIsForeign(t *testing.T) {
	s := newToken(t).String()
	last := "A"
	if strings.HasSuffix(s, "A") {
		last = "B"
	}
	_, err := ParseLink("nzblnk:?t=A&h=" + s[:len(s)-1] + last)
	if !IsForeign(err) {
		t.Fatalf("got %v, want a foreign link", err)
	}
}

func TestTitleBecomesPath(t *testing.T) {
	tok := newToken(t)
	cases := map[string]string{
		"Series/Sintel/S01E01": "Series/Sintel/S01E01.mkv",
		"../../etc/passwd":     "etc/passwd.mkv",
		"a//b/./c/":            "a/b/c.mkv",
		`What? Why: "Now"`:     "What_ Why_ _Now_.mkv",
	}
	for title, want := range cases {
		l := Link{Title: title, Token: tok}
		l, err := ParseLink(l.String())
		if err != nil {
			t.Errorf("%q: %v", title, err)
			continue
		}
		if l.Path() != want {
			t.Errorf("%q → %q, want %q", title, l.Path(), want)
		}
	}
}

func TestEmptyTitleIsRejected(t *testing.T) {
	tok := newToken(t)
	for _, title := range []string{"", "/", "../..", "./"} {
		_, err := ParseLink(Link{Title: title, Token: tok}.String())
		if err == nil || IsForeign(err) {
			t.Errorf("title %q: got %v, want a rejected link", title, err)
		}
	}
}

func TestOtherSchemesAreRejected(t *testing.T) {
	tok := newToken(t)
	_, err := ParseLink("https://example.invalid/?t=A&h=" + tok.String())
	if err == nil || IsForeign(err) {
		t.Fatalf("got %v, want a rejected link", err)
	}
}

// A rejected link must not quote itself: the token in it is the password.
func TestErrorsDoNotCarryTheToken(t *testing.T) {
	tok := newToken(t)
	for _, s := range []string{
		"nzblnk:?t=%zz&h=" + tok.String(),
		"https://example.invalid/?t=A&h=" + tok.String(),
		"nzblnk:?t=&h=" + tok.String(),
	} {
		_, err := ParseLink(s)
		if err != nil && strings.Contains(err.Error(), tok.String()[3:20]) {
			t.Errorf("error quotes the token: %v", err)
		}
	}
}

// Spec §11.1: further parameters MUST be ignored rather than rejected.
func TestMalformedExtraParameterIsIgnored(t *testing.T) {
	tok := newToken(t)
	l, err := ParseLink("nzblnk:?t=A&h=" + tok.String() + "&x=%zz")
	if err != nil {
		t.Fatal(err)
	}
	if l.Title != "A" {
		t.Errorf("title %q, want \"A\"", l.Title)
	}
	if l.Token.String() != tok.String() {
		t.Error("token differs")
	}
}

// Link.Path() is exported; anyone can build a Link. Unusable titles must not panic.
func TestPathOfAnUnusableTitleIsEmpty(t *testing.T) {
	tok := newToken(t)
	for _, title := range []string{"", "/", "../.."} {
		l := Link{Title: title, Token: tok}
		path := l.Path()
		if path != "" {
			t.Errorf("title %q: path %q, want empty", title, path)
		}
	}
}

// Spec §1.1: an extension outside [a-z0-9]{3} would reach the path ("a./.."
// makes a folder "a." holding ".."). token.ParseToken refuses such a token, so
// the link counts as foreign — not ours to serve — rather than as a bad line.
func TestBadExtensionMakesTheLinkForeign(t *testing.T) {
	for _, ext := range []string{"/..", "a/b", "MKV", ".\x00."} {
		blob := make([]byte, 55)
		blob[0] = 1
		binary.LittleEndian.PutUint16(blob[45:47], 128)
		copy(blob[47:50], ext)
		binary.LittleEndian.PutUint32(blob[51:55], crc32.ChecksumIEEE(blob[0:51]))
		h := "us3" + base64.RawURLEncoding.EncodeToString(blob)

		l, err := ParseLink("nzblnk:?t=a&h=" + h)
		if !IsForeign(err) {
			t.Errorf("extension %q: got %v (path %q), want a foreign link", ext, err, l.Path())
		}
	}
}

// Titles are edited by hand. Characters a URL parser gives meaning to — "#"
// starts a fragment, ";" once separated pairs, "%" starts an escape — must
// not cost the link its token or its title.
func TestHandEditedTitlesKeepTheirCharacters(t *testing.T) {
	tok := newToken(t)
	h := tok.String()
	for _, c := range []struct{ link, title string }{
		{"nzblnk:?t=Episode #1&h=" + h, "Episode #1"},
		{"nzblnk:?t=Part 1; Part 2&h=" + h, "Part 1; Part 2"},
		{"nzblnk:?t=50%off&h=" + h, "50%off"},
		{"nzblnk:?h=" + h + "&t=a#b", "a#b"},
		{"NZBLNK:?t=Upper&h=" + h, "Upper"},
		{"nzblnk:?t=First&t=Second&h=" + h, "First"},
		{"nzblnk:?t=A%26B+C&h=" + h, "A&B C"},
	} {
		l, err := ParseLink(c.link)
		if err != nil {
			t.Errorf("%q: %v", c.title, err)
			continue
		}
		if l.Title != c.title {
			t.Errorf("title %q, want %q", l.Title, c.title)
		}
		if l.Token.String() != h {
			t.Errorf("%q: token differs", c.title)
		}
	}
}

func TestLinkWithoutQueryIsForeign(t *testing.T) {
	if _, err := ParseLink("nzblnk:"); !IsForeign(err) {
		t.Errorf("got %v, want a foreign link", err)
	}
}

// Spec §13.8: a version 2 entry is a folder; t names it and no extension
// is added.
func TestV2LinkPathHasNoExtension(t *testing.T) {
	tok, err := token.NewV2(5_000_000, 128, 10)
	if err != nil {
		t.Fatal(err)
	}
	l, err := ParseLink("nzblnk:?t=Trips%2FMountain+Hike+2026&h=" + tok.String())
	if err != nil {
		t.Fatal(err)
	}
	if want := "Trips/Mountain Hike 2026"; l.Path() != want {
		t.Errorf("path %q, want %q", l.Path(), want)
	}
}
