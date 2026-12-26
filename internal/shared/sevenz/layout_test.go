package sevenz

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"strconv"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/token"
)

func testKeys(t *testing.T) Keys {
	t.Helper()
	tok, err := token.NewV2(1<<20, 384, 10)
	if err != nil {
		t.Fatal(err)
	}
	return KeysOf(tok)
}

func TestFolderRecordIs41Bytes(t *testing.T) {
	salt := bytes.Repeat([]byte{0xA5}, 16)
	iv := bytes.Repeat([]byte{0x5A}, 16)
	f := folder(salt, iv)
	if len(f) != 41 {
		t.Fatalf("folder record is %d bytes, want 41", len(f))
	}
	head := []byte{0x01, 0x24, 0x06, 0xF1, 0x07, 0x01, 0x22, 0xD3, 0xFF}
	if !bytes.Equal(f[:9], head) {
		t.Errorf("folder record starts % X, want % X", f[:9], head)
	}
	if !bytes.Equal(f[9:25], salt) || !bytes.Equal(f[25:41], iv) {
		t.Error("folder record does not end with salt and IV")
	}
}

func sizeSets() map[string][]Entry {
	sets := map[string][]Entry{
		"one byte": {{Path: "a", Size: 1}},
		"four files": {
			{Path: "a.srt", Size: 16},
			{Path: "b.nfo", Size: 17},
			{Path: "c.txt", Size: 5000},
			{Path: "film.mkv", Size: 31 << 20},
		},
	}
	var many []Entry
	for i := range 230 {
		many = append(many, Entry{Path: "Disc " + strconv.Itoa(i%3) + "/Track " + strconv.Itoa(i) + ".mp3", Size: int64(1000 + 37*i)})
	}
	sets["230 files"] = many
	return sets
}

func arranged(t *testing.T, entries []Entry) []Entry {
	t.Helper()
	a, err := Arrange(entries)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestStreamSizeMatchesLayout(t *testing.T) {
	k := testKeys(t)
	for name, set := range sizeSets() {
		entries := arranged(t, set)
		size, err := StreamSize(entries)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		l, err := NewLayout(entries, k)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if size != l.StreamSize() {
			t.Errorf("%s: StreamSize = %d, Layout.StreamSize = %d", name, size, l.StreamSize())
		}
		ptr := len(l.Pointer())
		if want := 32 + l.DataLen() + pad16(l.HeaderLen()) + int64(ptr); size != want {
			t.Errorf("%s: StreamSize = %d, want %d", name, size, want)
		}
		wantPtr := 53 + numberLen(uint64(l.DataLen())) + numberLen(uint64(pad16(l.HeaderLen()))) + numberLen(uint64(l.HeaderLen()))
		if ptr != wantPtr {
			t.Errorf("%s: pointer is %d bytes, want %d", name, ptr, wantPtr)
		}
		var data int64
		for _, e := range entries {
			data += pad16(e.Size)
		}
		if l.DataLen() != data {
			t.Errorf("%s: DataLen = %d, want %d", name, l.DataLen(), data)
		}
		h, err := l.header(make([]uint32, len(l.sizes)))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := int64(len(h)); got != l.HeaderLen() {
			t.Errorf("%s: header is %d bytes, HeaderLen says %d", name, got, l.HeaderLen())
		}
		for _, wrong := range []int{len(l.sizes) - 1, len(l.sizes) + 1} {
			if _, err := l.header(make([]uint32, wrong)); err == nil {
				t.Errorf("%s: header accepted %d CRCs for %d files", name, wrong, len(l.sizes))
			}
		}
	}
}

func TestFileOffsets(t *testing.T) {
	entries := arranged(t, []Entry{
		{Path: "d", Dir: true},
		{Path: "e", Size: 0},
		{Path: "a", Size: 1},
		{Path: "b", Size: 17},
		{Path: "c", Size: 32},
	})
	l, err := NewLayout(entries, testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range []int64{32, 48, 80} {
		if got := l.FileOff(k); got != want {
			t.Errorf("FileOff(%d) = %d, want %d", k, got, want)
		}
	}
	if l.DataLen() != 80 {
		t.Errorf("DataLen = %d, want 80", l.DataLen())
	}
	if got := l.DirFrom(64); got != 1 {
		t.Errorf("DirFrom(64) = %d, want 1", got)
	}
}

func TestStartHeaderFields(t *testing.T) {
	l, err := NewLayout(arranged(t, sizeSets()["four files"]), testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	sh := l.StartHeader()
	if len(sh) != 32 {
		t.Fatalf("start header is %d bytes", len(sh))
	}
	if !bytes.Equal(sh[:6], []byte{0x37, 0x7A, 0xBC, 0xAF, 0x27, 0x1C}) {
		t.Errorf("signature % X", sh[:6])
	}
	if sh[6] != 0x00 || sh[7] != 0x04 {
		t.Errorf("version % X, want 00 04", sh[6:8])
	}
	if got, want := binary.LittleEndian.Uint32(sh[8:12]), crc32.ChecksumIEEE(sh[12:32]); got != want {
		t.Errorf("start header CRC %08X, want %08X", got, want)
	}
	if got, want := int64(binary.LittleEndian.Uint64(sh[12:20])), l.DataLen()+pad16(l.HeaderLen()); got != want {
		t.Errorf("NextHeaderOffset %d, want %d", got, want)
	}
	if got := binary.LittleEndian.Uint64(sh[20:28]); got != uint64(len(l.Pointer())) {
		t.Errorf("NextHeaderSize %d, want %d", got, len(l.Pointer()))
	}
	if got, want := binary.LittleEndian.Uint32(sh[28:32]), crc32.ChecksumIEEE(l.Pointer()); got != want {
		t.Errorf("pointer CRC %08X, want %08X", got, want)
	}
}

func TestLayoutDependsOnNamesAndSizesOnly(t *testing.T) {
	k := testKeys(t)
	entries := arranged(t, sizeSets()["230 files"])
	a, err := NewLayout(entries, k)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewLayout(append([]Entry(nil), entries...), k)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.StartHeader(), b.StartHeader()) || !bytes.Equal(a.Pointer(), b.Pointer()) {
		t.Error("two layouts of the same entries differ")
	}
}

func TestLayoutRejectsUnarrangedInput(t *testing.T) {
	entries := []Entry{{Path: "big", Size: 900}, {Path: "a", Size: 5}}
	if _, err := StreamSize(entries); err == nil {
		t.Error("StreamSize accepted entries out of order")
	}
	if _, err := NewLayout(entries, testKeys(t)); err == nil {
		t.Error("NewLayout accepted entries out of order")
	}
}

func TestHeaderMarksEmptyStreams(t *testing.T) {
	k := testKeys(t)
	cases := []struct {
		name         string
		entries      []Entry
		has0E, has0F bool
		bits0F       byte
	}{
		{"files only", []Entry{{Path: "a", Size: 1}}, false, false, 0},
		{"empty dir", []Entry{{Path: "d", Dir: true}, {Path: "a", Size: 1}}, true, false, 0},
		{"empty file", []Entry{{Path: "e"}, {Path: "a", Size: 1}}, true, true, 0x80},
		// "b" sorts after "a": empty file first, then the directory.
		{"empty file and dir", []Entry{{Path: "a"}, {Path: "b", Dir: true}, {Path: "c", Size: 1}}, true, true, 0x80},
	}
	for _, c := range cases {
		l, err := NewLayout(arranged(t, c.entries), k)
		if err != nil {
			t.Fatal(err)
		}
		h, err := l.header([]uint32{0})
		if err != nil {
			t.Fatal(err)
		}
		// The files info starts after the streams info, which ends 00 00.
		props := h[bytes.LastIndex(h, []byte{0x00, 0x00, 0x05})+3:]
		props = props[1:] // N(m), m < 128
		if (props[0] == 0x0E) != c.has0E {
			t.Errorf("%s: 0E present = %v, want %v", c.name, props[0] == 0x0E, c.has0E)
		}
		var want0E byte
		for i, e := range l.Entries() {
			if e.Size == 0 {
				want0E |= 0x80 >> i
			}
		}
		if c.has0E {
			props = props[2:] // 0E, len 1
			if props[0] != want0E {
				t.Errorf("%s: empty-stream bits %02X, want %02X", c.name, props[0], want0E)
			}
			props = props[1:]
		}
		if (props[0] == 0x0F) != c.has0F {
			t.Errorf("%s: 0F present = %v, want %v", c.name, props[0] == 0x0F, c.has0F)
		}
		if c.has0F {
			if props[1] != 1 || props[2] != c.bits0F {
				t.Errorf("%s: 0F carries % X, want 01 %02X", c.name, props[1:3], c.bits0F)
			}
		}
	}
}

func TestAESKeyIsSharedByCopies(t *testing.T) {
	k := testKeys(t)
	c := k
	key := k.AESKey()
	if len(key) != 32 {
		t.Fatalf("key is %d bytes", len(key))
	}
	if c.key.key == nil {
		t.Error("a copy does not see the computed key")
	}
	if !bytes.Equal(c.AESKey(), key) {
		t.Error("a copy derives a different key")
	}
}

func TestLayoutEntriesIsACopy(t *testing.T) {
	l, err := NewLayout(arranged(t, []Entry{{Path: "a", Size: 1}}), testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	l.Entries()[0].Path = "changed"
	if l.Entries()[0].Path != "a" {
		t.Error("Entries exposes the layout's own slice")
	}
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	var digits strings.Builder
	for line := range strings.Lines(s) {
		line, _, _ = strings.Cut(line, "//")
		digits.WriteString(strings.Join(strings.Fields(line), ""))
	}
	b, err := hex.DecodeString(digits.String())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The expected bytes are written out by hand from Spec §13.4, not produced by
// the code under test.
func TestHeaderAndPointerBytes(t *testing.T) {
	salt := unhex(t, "000102030405060708090A0B0C0D0E0F")
	hiv := unhex(t, "202122232425262728292A2B2C2D2E2F")
	k := Keys{Salt: salt, HeaderIV: hiv, FileIV: func(k uint64) []byte {
		return bytes.Repeat([]byte{0x10 + byte(k)}, 16)
	}}
	entries := arranged(t, []Entry{{Path: "a", Size: 1}, {Path: "e"}, {Path: "d", Dir: true}})
	l, err := NewLayout(entries, k)
	if err != nil {
		t.Fatal(err)
	}
	folderHead := "01 24 06 F1 07 01 22 D3 FF"
	wantHeader := unhex(t, `
		01                                  // Header
		04                                  // Streams
		06 00 01 09 10 00                   // pack info: pos 0, 1 stream, pad16(1) = 16
		07 0B 01 00 `+folderHead+`         // one folder
		   000102030405060708090A0B0C0D0E0F // salt
		   10101010101010101010101010101010 // FileIV(0)
		0C 01                               // unpacked size 1
		0A 01 78563412                      // all CRCs defined, CRC LE
		00                                  // end of folders
		08 00                               // SubStreamsInfo, empty
		00                                  // end of streams
		05 03                               // 3 entries: d, e, a
		0E 01 C0                            // empty streams: 110
		0F 01 40                            // empty files among them: d dir, e file = 01
		11 0D 00 6400 0000 6500 0000 6100 0000 // names, len 13 with the leading 00
		00 00`)
	wantPointer := unhex(t, `
		17
		06 10 01                            // dataLen 16, one stream
		09 60 00                            // pad16(hLen) = 96
		07 0B 01 00 `+folderHead+`
		   000102030405060708090A0B0C0D0E0F
		   202122232425262728292A2B2C2D2E2F // HeaderIV
		0C 5A                               // hLen = 90
		00 00                               // no CRC over the header`)
	h, err := l.header([]uint32{0x12345678})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(h, wantHeader) {
		t.Errorf("header\n got % X\nwant % X", h, wantHeader)
	}
	if l.HeaderLen() != 90 {
		t.Errorf("HeaderLen = %d, want 90", l.HeaderLen())
	}
	if !bytes.Equal(l.Pointer(), wantPointer) {
		t.Errorf("pointer\n got % X\nwant % X", l.Pointer(), wantPointer)
	}
}
