package sevenz

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/us3tech/us3/internal/shared/token"
)

var (
	readerKeysOnce sync.Once
	readerKeysVal  Keys
)

// readerKeys derives one key for all reader tests: 2^19 rounds per test
// would dominate the run.
func readerKeys(t *testing.T) Keys {
	t.Helper()
	readerKeysOnce.Do(func() {
		tok, err := token.NewV2(1, 384, 10)
		if err != nil {
			panic(err)
		}
		readerKeysVal = KeysOf(tok)
		readerKeysVal.AESKey()
	})
	return readerKeysVal
}

var errLost = errors.New("article lost")

func isLost(err error) bool { return errors.Is(err, errLost) }

// fixture is a stream written by Write, served as segments of blockLen
// bytes; fetch counts every access and fails for segments marked lost.
type fixture struct {
	files    map[string][]byte
	layout   *Layout
	keys     Keys
	stream   []byte
	blockLen int

	mu      sync.Mutex
	fetched map[int]int
	lost    map[int]bool
}

func newFixture(t *testing.T, files map[string][]byte, dirs []string, blockLen int) *fixture {
	t.Helper()
	var entries []Entry
	for p, d := range files {
		entries = append(entries, Entry{Path: p, Size: int64(len(d))})
	}
	for _, d := range dirs {
		entries = append(entries, Entry{Path: d, Dir: true})
	}
	k := readerKeys(t)
	l, err := NewLayout(arranged(t, entries), k)
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{files: files, layout: l, keys: k, stream: writeAll(t, l, &memFiles{data: files}),
		blockLen: blockLen, fetched: map[int]int{}, lost: map[int]bool{}}
}

func readerFiles() map[string][]byte {
	return map[string][]byte{
		"film.mkv":       randomBytes(100_000, 11),
		"film.nfo":       randomBytes(333, 12),
		"Subs/de.srt":    randomBytes(4096, 13), // a multiple of 16
		"Subs/en.srt":    randomBytes(17, 14),
		"leer.txt":       nil,
		"Ünïcödé/日本.txt": randomBytes(31, 15),
	}
}

func (f *fixture) nSeg() int { return (len(f.stream) + f.blockLen - 1) / f.blockLen }

func (f *fixture) fetch(i int) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fetched[i]++
	if f.lost[i] {
		return nil, fmt.Errorf("segment %d: %w", i, errLost)
	}
	if i < 0 || i >= f.nSeg() {
		return nil, fmt.Errorf("no segment %d", i)
	}
	return bytes.Clone(f.stream[i*f.blockLen : min((i+1)*f.blockLen, len(f.stream))]), nil
}

func (f *fixture) lose(i ...int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, j := range i {
		f.lost[j] = true
	}
}

// took returns and resets the fetch counts.
func (f *fixture) took() map[int]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	got := f.fetched
	f.fetched = map[int]int{}
	return got
}

func (f *fixture) open(t *testing.T) *Archive {
	t.Helper()
	a, err := Open(f.keys, int64(len(f.stream)), f.blockLen, f.fetch)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// off is the stream offset of the file at p.
func (f *fixture) off(t *testing.T, p string) int64 {
	t.Helper()
	k := 0
	for _, e := range f.layout.Entries() {
		if e.Size == 0 {
			continue
		}
		if e.Path == p {
			return f.layout.FileOff(k)
		}
		k++
	}
	t.Fatalf("%s has no content", p)
	return 0
}

func wantFetched(t *testing.T, got map[int]int, want ...int) {
	t.Helper()
	w := map[int]int{}
	for _, i := range want {
		w[i] = 1
	}
	if fmt.Sprint(got) != fmt.Sprint(w) {
		t.Errorf("fetched %v, want each of %v once", got, want)
	}
}

func TestOpenFetchesTwoSegments(t *testing.T) {
	f := newFixture(t, readerFiles(), []string{"Extras"}, 16384)
	if f.layout.DirFrom(f.blockLen) != f.nSeg()-1 {
		t.Fatalf("fixture: header and pointer are not in the last segment alone")
	}
	a := f.open(t)
	wantFetched(t, f.took(), 0, f.nSeg()-1)
	if a.DirFrom() != f.nSeg()-1 {
		t.Errorf("DirFrom = %d, want %d", a.DirFrom(), f.nSeg()-1)
	}
	if !slices.Equal(a.Entries(), f.layout.Entries()) {
		t.Errorf("Entries = %v, want %v", a.Entries(), f.layout.Entries())
	}
}

func manyFiles() map[string][]byte {
	files := map[string][]byte{}
	for i := range 230 {
		files[fmt.Sprintf("Disc %d/Track %03d.mp3", i%3, i)] = randomBytes(100+i*7, uint64(i))
	}
	return files
}

func TestOpenWith230FilesFetchesTheHeaderSegments(t *testing.T) {
	f := newFixture(t, manyFiles(), nil, 1024)
	from := f.layout.DirFrom(f.blockLen)
	if f.nSeg()-from < 3 {
		t.Fatalf("fixture: header spans only %d segments", f.nSeg()-from)
	}
	a := f.open(t)
	want := []int{0}
	for i := from; i < f.nSeg(); i++ {
		want = append(want, i)
	}
	wantFetched(t, f.took(), want...)
	if len(a.Entries()) != 230 {
		t.Errorf("%d entries, want 230", len(a.Entries()))
	}
	for _, p := range []string{"Disc 0/Track 000.mp3", "Disc 1/Track 229.mp3", "Disc 1/Track 100.mp3"} {
		checkWhole(t, a, p, f.files[p])
	}
}

func checkWhole(t *testing.T, a *Archive, p string, want []byte) {
	t.Helper()
	r, size, err := a.ReaderAt(p)
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	if size != int64(len(want)) {
		t.Fatalf("%s: size %d, want %d", p, size, len(want))
	}
	got := make([]byte, size)
	if n, err := r.ReadAt(got, 0); n != len(got) || (err != nil && err != io.EOF) {
		t.Fatalf("%s: ReadAt = %d, %v", p, n, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s: content differs", p)
	}
}

// Each range is compared with bytes.Reader, which also fixes when io.EOF
// comes: only when fewer bytes than asked for are returned.
func TestReadRanges(t *testing.T) {
	f := newFixture(t, readerFiles(), []string{"Extras"}, 1024)
	a := f.open(t)
	paths := slices.Sorted(func(yield func(string) bool) {
		for p := range f.files {
			if !yield(p) {
				return
			}
		}
	})
	rnd := rand.New(rand.NewPCG(7, 8))
	for i := range 300 {
		p := paths[rnd.IntN(len(paths))]
		src := f.files[p]
		off := int64(rnd.IntN(len(src) + 2))
		n := rnd.IntN(min(len(src), 5000) + 40)
		r, _, err := a.ReaderAt(p)
		if err != nil {
			t.Fatal(err)
		}
		got := make([]byte, n)
		gn, gerr := r.ReadAt(got, off)
		want := make([]byte, n)
		wn, werr := bytes.NewReader(src).ReadAt(want, off)
		if gn != wn || (gerr == io.EOF) != (werr == io.EOF) || (gerr != nil && gerr != io.EOF) {
			t.Fatalf("#%d %s [%d,+%d): got %d, %v; want %d, %v", i, p, off, n, gn, gerr, wn, werr)
		}
		if !bytes.Equal(got[:gn], want[:wn]) {
			t.Fatalf("#%d %s [%d,+%d): content differs", i, p, off, n)
		}
	}
}

// The five edges of the plan's review focus, point 5.
func TestReadEdges(t *testing.T) {
	f := newFixture(t, readerFiles(), []string{"Extras"}, 1024)
	a := f.open(t)
	read := func(p string, off int64, n int) ([]byte, error) {
		t.Helper()
		r, _, err := a.ReaderAt(p)
		if err != nil {
			t.Fatal(err)
		}
		b := make([]byte, n)
		got, err := r.ReadAt(b, off)
		return b[:got], err
	}

	t.Run("first byte", func(t *testing.T) {
		for p, src := range f.files {
			if len(src) == 0 {
				continue
			}
			b, err := read(p, 0, 1)
			if err != nil && len(src) > 1 || !bytes.Equal(b, src[:1]) {
				t.Errorf("%s: first byte %x, %v; want %x", p, b, err, src[:1])
			}
		}
	})

	t.Run("block at a segment boundary", func(t *testing.T) {
		film := f.files["film.mkv"]
		off := f.off(t, "film.mkv")
		m := off/int64(f.blockLen) + 5
		a0 := m*int64(f.blockLen) - off // the file block starting segment m
		fresh := f.open(t)
		f.took()
		r, _, _ := fresh.ReaderAt("film.mkv")
		b := make([]byte, 100)
		if _, err := r.ReadAt(b, a0); err != nil || !bytes.Equal(b, film[a0:a0+100]) {
			t.Fatalf("read at the boundary: %v", err)
		}
		wantFetched(t, f.took(), int(m)-1, int(m))

		fresh = f.open(t)
		f.took()
		r, _, _ = fresh.ReaderAt("film.mkv")
		if _, err := r.ReadAt(b, a0+16); err != nil || !bytes.Equal(b, film[a0+16:a0+116]) {
			t.Fatalf("read one block later: %v", err)
		}
		wantFetched(t, f.took(), int(m))
	})

	t.Run("last incomplete piece", func(t *testing.T) {
		src := f.files["film.nfo"] // 333 bytes: the last block holds 13
		b, err := read("film.nfo", 320, 100)
		if err != io.EOF || !bytes.Equal(b, src[320:]) {
			t.Errorf("got %d bytes, %v; want the last 13 and io.EOF", len(b), err)
		}
		b, err = read("film.nfo", 330, 3)
		if err != nil || !bytes.Equal(b, src[330:]) {
			t.Errorf("exactly to the end: got %d bytes, %v", len(b), err)
		}
	})

	t.Run("size divisible by 16", func(t *testing.T) {
		src := f.files["Subs/de.srt"]
		b, err := read("Subs/de.srt", int64(len(src))-16, 16)
		if err != nil || !bytes.Equal(b, src[len(src)-16:]) {
			t.Errorf("last block: %d bytes, %v", len(b), err)
		}
		b, err = read("Subs/de.srt", int64(len(src)), 1)
		if err != io.EOF || len(b) != 0 {
			t.Errorf("at the end: %d bytes, %v; want 0, io.EOF", len(b), err)
		}
		checkWhole(t, a, "Subs/de.srt", src)
	})

	t.Run("empty file", func(t *testing.T) {
		b, err := read("leer.txt", 0, 10)
		if err != io.EOF || len(b) != 0 {
			t.Errorf("got %d bytes, %v; want 0, io.EOF", len(b), err)
		}
	})
}

func TestEmptyFileAndEmptyDir(t *testing.T) {
	f := newFixture(t, readerFiles(), []string{"Extras"}, 1024)
	a := f.open(t)
	_, size, err := a.ReaderAt("leer.txt")
	if err != nil || size != 0 {
		t.Errorf("leer.txt: size %d, %v", size, err)
	}
	if _, _, err := a.ReaderAt("Extras"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReaderAt on a folder: %v, want fs.ErrNotExist", err)
	}
	list, err := fs.ReadDir(a, ".")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, d := range list {
		seen[d.Name()] = d.IsDir()
	}
	if isDir, ok := seen["leer.txt"]; !ok || isDir {
		t.Errorf("leer.txt listed as %v, %v", isDir, ok)
	}
	if isDir, ok := seen["Extras"]; !ok || !isDir {
		t.Errorf("Extras listed as %v, %v", isDir, ok)
	}
	if sub, err := fs.ReadDir(a, "Extras"); err != nil || len(sub) != 0 {
		t.Errorf("Extras holds %v, %v", sub, err)
	}
}

func TestArchiveIsAnFS(t *testing.T) {
	f := newFixture(t, readerFiles(), []string{"Extras", "Subs/Forced"}, 1024)
	a := f.open(t)
	var want []string
	for p := range f.files {
		want = append(want, p)
	}
	want = append(want, "Extras", "Subs", "Subs/Forced", "Ünïcödé")
	if err := fstest.TestFS(a, want...); err != nil {
		t.Fatal(err)
	}
	got, err := fs.ReadFile(a, "film.mkv")
	if err != nil || !bytes.Equal(got, f.files["film.mkv"]) {
		t.Errorf("fs.ReadFile: %d bytes, %v", len(got), err)
	}
	file, err := a.Open("film.nfo")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, ok := file.(io.ReaderAt); !ok {
		t.Error("a file is no io.ReaderAt")
	}
	if _, ok := file.(io.Seeker); !ok {
		t.Error("a file is no io.Seeker")
	}
}

func TestCRCsComeFromTheHeader(t *testing.T) {
	f := newFixture(t, readerFiles(), []string{"Extras"}, 1024)
	a := f.open(t)
	for p, src := range f.files {
		got, ok := a.CRC(p)
		if !ok || got != crc32.ChecksumIEEE(src) {
			t.Errorf("%s: CRC %08x, %v; want %08x", p, got, ok, crc32.ChecksumIEEE(src))
		}
	}
	if _, ok := a.CRC("Extras"); ok {
		t.Error("a folder has a CRC")
	}
}

func TestWrongKeysAreNotThisArchive(t *testing.T) {
	f := newFixture(t, readerFiles(), nil, 1024)
	other, err := token.NewV2(1, 384, 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(KeysOf(other), int64(len(f.stream)), f.blockLen, f.fetch); !errors.Is(err, ErrNotThisArchive) {
		t.Errorf("another token: %v, want ErrNotThisArchive", err)
	}
	// Same salt and IVs, other password: only the header shows it.
	k := Keys{Password: "wrong", Salt: f.keys.Salt, HeaderIV: f.keys.HeaderIV, FileIV: f.keys.FileIV}
	if _, err := Open(k, int64(len(f.stream)), f.blockLen, f.fetch); !errors.Is(err, ErrNotThisArchive) {
		t.Errorf("wrong password: %v, want ErrNotThisArchive", err)
	}
	if _, err := Open(f.keys, int64(len(f.stream))+16, f.blockLen, f.fetch); !errors.Is(err, ErrNotThisArchive) {
		t.Errorf("wrong stream size: %v, want ErrNotThisArchive", err)
	}
}

func TestForeignSevenZipIsNotThisArchive(t *testing.T) {
	lookup7zz(t)
	k := readerKeys(t)
	root := filepath.Join(t.TempDir(), "src")
	writeTree(t, root, map[string][]byte{"a.txt": randomBytes(5000, 1), "b/c.txt": randomBytes(70, 2)})
	path := filepath.Join(t.TempDir(), "foreign.7z")
	if out, err := run7zz(t, "a", "-mhe=on", "-p"+k.Password, path, root); err != nil {
		t.Fatalf("7zz a: %v\n%s", err, out)
	}
	stream, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{stream: stream, blockLen: 1024, fetched: map[int]int{}, lost: map[int]bool{}}
	if _, err := Open(k, int64(len(stream)), f.blockLen, f.fetch); !errors.Is(err, ErrNotThisArchive) {
		t.Errorf("Open: %v, want ErrNotThisArchive", err)
	}
	if _, err := DirFrom(int64(len(stream)), f.blockLen, f.fetch); !errors.Is(err, ErrNotThisArchive) {
		t.Errorf("DirFrom: %v, want ErrNotThisArchive", err)
	}
}

// hostile describes a header written by hand rather than by Layout, so each
// case can break exactly one rule of Spec §13.4.
type hostile struct {
	sizes       []int64  // files with content, in order
	names       []string // all entries, in order
	emptyStream []bool
	emptyFile   []bool
	folder      func(k int) []byte
	extra       []byte // a property inserted before the names
	nameLenPlus int
}

func (h hostile) header(k Keys) []byte {
	n := uint64(len(h.sizes))
	b := []byte{0x01, 0x04, 0x06, 0x00}
	b = append(b, number(n)...)
	b = append(b, 0x09)
	for _, s := range h.sizes {
		b = append(b, number(uint64(pad16(s)))...)
	}
	b = append(b, 0x00, 0x07, 0x0B)
	b = append(b, number(n)...)
	b = append(b, 0x00)
	for i := range h.sizes {
		if h.folder != nil {
			b = append(b, h.folder(i)...)
		} else {
			b = append(b, folder(k.Salt, k.FileIV(uint64(i)))...)
		}
	}
	b = append(b, 0x0C)
	for _, s := range h.sizes {
		b = append(b, number(uint64(s))...)
	}
	b = append(b, 0x0A, 0x01)
	b = append(b, make([]byte, 4*len(h.sizes))...)
	b = append(b, 0x00, 0x08, 0x00, 0x00, 0x05)
	b = append(b, number(uint64(len(h.names)))...)
	if h.emptyStream != nil {
		b = appendBits(b, 0x0E, h.emptyStream)
	}
	if h.emptyFile != nil {
		b = appendBits(b, 0x0F, h.emptyFile)
	}
	b = append(b, h.extra...)
	var names []byte
	for _, p := range h.names {
		for _, r := range p {
			names = append(names, byte(r), byte(r>>8)) // test names are BMP
		}
		names = append(names, 0, 0)
	}
	b = append(b, 0x11)
	b = append(b, number(uint64(len(names)+1+h.nameLenPlus))...)
	b = append(b, 0x00)
	b = append(b, names...)
	return append(b, 0x00, 0x00)
}

// forge builds a stream around a plaintext header with a matching start
// header and pointer, so only the header itself can be wrong.
func forge(t *testing.T, k Keys, header []byte, sizes []int64) *fixture {
	t.Helper()
	var dataLen int64
	for _, s := range sizes {
		dataLen += pad16(s)
	}
	hLen := int64(len(header))
	ptr := pointer(dataLen, hLen, k.Salt, k.HeaderIV)
	s := startHeader(dataLen+pad16(hLen), ptr)
	s = append(s, randomBytes(int(dataLen), 3)...)
	h := append(bytes.Clone(header), make([]byte, pad16(hLen)-hLen)...)
	block, err := aes.NewCipher(k.AESKey())
	if err != nil {
		t.Fatal(err)
	}
	cipher.NewCBCEncrypter(block, k.HeaderIV).CryptBlocks(h, h)
	s = append(s, h...)
	s = append(s, ptr...)
	return &fixture{stream: s, keys: k, blockLen: 1024, fetched: map[int]int{}, lost: map[int]bool{}}
}

func TestHostileHeaders(t *testing.T) {
	k := readerKeys(t)
	valid := hostile{sizes: []int64{20}, names: []string{"a"}}

	many := hostile{sizes: []int64{20}}
	for i := range 65535 {
		many.names = append(many.names, fmt.Sprintf("e%05d", i))
		many.emptyStream = append(many.emptyStream, true)
		many.emptyFile = append(many.emptyFile, true)
	}
	many.names = append(many.names, "f")
	many.emptyStream = append(many.emptyStream, false)

	twoCoders := valid
	twoCoders.folder = func(int) []byte {
		b := []byte{0x02, 0x24, 0x06, 0xF1, 0x07, 0x01, 0x22, 0xD3, 0xFF}
		b = append(b, k.Salt...)
		b = append(b, k.FileIV(0)...)
		return append(b, 0x01, 0x00, 0x01, 0x00) // a Copy coder and a bind pair
	}
	timestamp := valid
	timestamp.extra = []byte{0x14, 0x0A, 0x01, 0x00, 1, 2, 3, 4, 5, 6, 7, 8}
	tooLong := valid
	tooLong.nameLenPlus = 1000

	cases := map[string]hostile{
		"length beyond hLen": tooLong,
		"65536 entries":      many,
		"path ../x":          {sizes: []int64{20}, names: []string{"../x"}},
		"duplicate path":     {sizes: []int64{20, 30}, names: []string{"a", "a"}},
		"two coders":         twoCoders,
		"timestamp property": timestamp,
	}
	if _, err := forge(t, k, valid.header(k), valid.sizes).openErr(); err != nil {
		t.Fatalf("the forge itself is broken: a valid header fails with %v", err)
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := forge(t, k, h.header(k), h.sizes).openErr()
			if !errors.Is(err, ErrNotThisArchive) {
				t.Errorf("Open: %v, want ErrNotThisArchive", err)
			}
		})
	}
	t.Run("pointer claims a header longer than the limit", func(t *testing.T) { pointerBeyondTheLimit(t, k) })
}

func (f *fixture) openErr() (*Archive, error) {
	return Open(f.keys, int64(len(f.stream)), f.blockLen, f.fetch)
}

func TestLostDirectorySegmentFailsOpen(t *testing.T) {
	f := newFixture(t, readerFiles(), nil, 1024)
	for _, i := range []int{0, f.nSeg() - 1} {
		f.lost = map[int]bool{}
		f.lose(i)
		_, err := f.openErr()
		if !errors.Is(err, errLost) || errors.Is(err, ErrNotThisArchive) {
			t.Errorf("segment %d lost: %v, want the fetch error", i, err)
		}
	}

	// After Open, segment 0 is never invented, even with filling on: the
	// first file starts in it, but so does the start header.
	f.lost = map[int]bool{}
	a := f.open(t)
	a.Window().FillMissing(isLost, 4)
	r, size, _ := a.ReaderAt("film.mkv")
	if _, err := r.ReadAt(make([]byte, size), 0); err != nil && err != io.EOF {
		t.Fatal(err) // pushes segment 0 out of the cache
	}
	f.lose(0)
	first := a.Entries()[slices.IndexFunc(a.Entries(), func(e Entry) bool { return e.Size > 0 })]
	r, _, _ = a.ReaderAt(first.Path)
	if _, err := r.ReadAt(make([]byte, 1), 0); !errors.Is(err, errLost) {
		t.Errorf("segment 0 lost after Open: %v, want the fetch error", err)
	}
	if a.Window().Filled != 0 {
		t.Errorf("Filled = %d, want 0", a.Window().Filled)
	}
}

func TestLostDataSegmentIsFilled(t *testing.T) {
	f := newFixture(t, readerFiles(), nil, 1024)
	a := f.open(t)
	a.Window().FillMissing(isLost, 4)
	film := f.files["film.mkv"]
	off := f.off(t, "film.mkv")
	j := int(off/int64(f.blockLen)) + 10
	f.lose(j)
	lo := int64(j*f.blockLen) - off // first byte of the film in segment j
	hi := lo + int64(f.blockLen)

	r, _, _ := a.ReaderAt("film.mkv")
	got := make([]byte, len(film))
	if n, err := r.ReadAt(got, 0); n != len(film) || err != nil {
		t.Fatalf("ReadAt = %d, %v", n, err)
	}
	if !bytes.Equal(got[:lo], film[:lo]) {
		t.Error("bytes before the gap differ")
	}
	if !bytes.Equal(got[lo:hi], make([]byte, hi-lo)) {
		t.Error("the gap is not zeros")
	}
	// CBC carries the loss one block further (Spec §13.9).
	if !bytes.Equal(got[hi+16:], film[hi+16:]) {
		t.Error("bytes after the first block behind the gap differ")
	}
	if a.Window().Filled == 0 {
		t.Error("Filled = 0")
	}

	// A read starting right behind the gap takes its IV from the zeros.
	b := make([]byte, 100)
	if _, err := r.ReadAt(b, hi); err != nil {
		t.Fatalf("read behind the gap: %v", err)
	}
	if !bytes.Equal(b[16:], film[hi+16:hi+100]) {
		t.Error("read behind the gap: bytes after the first block differ")
	}
}

func TestDirFromNeedsNoKey(t *testing.T) {
	f := newFixture(t, manyFiles(), nil, 1024)
	size := int64(len(f.stream))
	ptrLen := int64(len(f.layout.Pointer()))
	// Last segments shorter than the pointer, and just long enough for it.
	var short, snug int
	for bl := 1024; bl < 1<<16 && (short == 0 || snug == 0); bl += 16 {
		switch r := size % int64(bl); {
		case r > 0 && r < ptrLen && short == 0:
			short = bl
		case r >= ptrLen && r < maxPointerLen && snug == 0:
			snug = bl
		}
	}
	if short == 0 || snug == 0 {
		t.Fatal("fixture: no block length with a short last segment")
	}
	for _, bl := range []int{1024, 4096, 65536, short, snug} {
		f.blockLen = bl
		f.took()
		got, err := DirFrom(size, bl, f.fetch)
		if err != nil || got != f.layout.DirFrom(bl) {
			t.Errorf("blockLen %d: DirFrom = %d, %v; want %d", bl, got, err, f.layout.DirFrom(bl))
		}
		want := []int{f.nSeg() - 1}
		if r := size % int64(bl); r > 0 && r < ptrLen {
			want = []int{f.nSeg() - 2, f.nSeg() - 1}
		}
		wantFetched(t, f.took(), want...)
	}

	f.blockLen = 1024
	f.stream = bytes.Clone(f.stream)
	f.stream[len(f.stream)-2] = 0x01 // the pointer's closing 00 00
	if _, err := DirFrom(size, f.blockLen, f.fetch); !errors.Is(err, ErrNotThisArchive) {
		t.Errorf("altered pointer: %v, want ErrNotThisArchive", err)
	}
}

func TestLostMiddleHeaderSegmentFailsOpen(t *testing.T) {
	f := newFixture(t, manyFiles(), nil, 1024)
	from := f.layout.DirFrom(f.blockLen)
	mid := (from + f.nSeg() - 1) / 2
	if mid <= from || mid >= f.nSeg()-1 {
		t.Fatalf("fixture: no header segment between %d and %d", from, f.nSeg()-1)
	}
	f.lose(mid)
	_, err := f.openErr()
	if !errors.Is(err, errLost) || errors.Is(err, ErrNotThisArchive) {
		t.Errorf("segment %d lost: %v, want the fetch error", mid, err)
	}
}

// Readers share one window and one cipher; each ReadAt must stay on its own
// buffer.
func TestConcurrentReadAt(t *testing.T) {
	f := newFixture(t, readerFiles(), []string{"Extras"}, 1024)
	a := f.open(t)
	a.Window().FillMissing(isLost, 4)
	a.Window().ReadAhead(4)
	off := f.off(t, "film.mkv")
	j := int(off/int64(f.blockLen)) + 10
	f.lose(j)
	lo := int64(j*f.blockLen) - off
	hi := lo + int64(f.blockLen) + 16 // the gap and the block behind it (Spec §13.9)

	paths := slices.Sorted(maps.Keys(f.files))
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			rnd := rand.New(rand.NewPCG(uint64(g), 99))
			for i := range 100 {
				p := paths[rnd.IntN(len(paths))]
				if i == 0 {
					p = "film.mkv" // every goroutine crosses the gap at least once
				}
				src := f.files[p]
				r, _, err := a.ReaderAt(p)
				if err != nil {
					t.Error(err)
					return
				}
				start := int64(rnd.IntN(len(src) + 1))
				got := make([]byte, rnd.IntN(3000)+1)
				if i == 0 {
					start, got = lo-100, make([]byte, hi-lo+200)
				}
				n, err := r.ReadAt(got, start)
				if err != nil && err != io.EOF {
					t.Errorf("%s at %d: %v", p, start, err)
					return
				}
				for i := range int64(n) {
					at := start + i
					if p == "film.mkv" && at >= lo && at < hi {
						continue
					}
					if got[i] != src[at] {
						t.Errorf("%s at %d: byte %d differs", p, start, at)
						return
					}
				}
			}
		})
	}
	wg.Wait()
	if a.Window().Filled == 0 {
		t.Error("no read was served from the gap")
	}
}

// A directory kept from a real Open gives an archive that fetches nothing
// until a file is read, and then reads exactly what Open's archive reads.
func TestOpenKnownFetchesNothing(t *testing.T) {
	f := newFixture(t, readerFiles(), []string{"Extras"}, 1024)
	a := f.open(t)
	f.took()
	b, err := OpenKnown(f.keys, a.Entries(), f.blockLen, f.fetch)
	if err != nil {
		t.Fatal(err)
	}
	wantFetched(t, f.took())
	if !slices.Equal(b.Entries(), a.Entries()) || b.DirFrom() != a.DirFrom() {
		t.Errorf("OpenKnown: entries %v from %d, want %v from %d", b.Entries(), b.DirFrom(), a.Entries(), a.DirFrom())
	}
	for p, src := range f.files {
		checkWhole(t, b, p, src)
	}
	ra, _, _ := a.ReaderAt("film.mkv")
	rb, _, _ := b.ReaderAt("film.mkv")
	for _, at := range []int64{0, 15, 16, 1000, 1023, 1024, 50_001, 99_990} {
		x, y := make([]byte, 777), make([]byte, 777)
		nx, ex := ra.ReadAt(x, at)
		ny, ey := rb.ReadAt(y, at)
		if nx != ny || ex != ey || !bytes.Equal(x, y) {
			t.Errorf("at %d: Open read %d, %v; OpenKnown read %d, %v", at, nx, ex, ny, ey)
		}
	}
	if _, ok := b.CRC("film.mkv"); ok {
		t.Error("an archive from a known directory claims to know the CRCs")
	}
}

func TestOpenKnownRefusesWhatALayoutRefuses(t *testing.T) {
	f := newFixture(t, readerFiles(), nil, 1024)
	good := f.layout.Entries()
	swapped := slices.Clone(good)
	swapped[0], swapped[len(swapped)-1] = swapped[len(swapped)-1], swapped[0]
	for name, entries := range map[string][]Entry{
		"out of order": swapped,
		"bad path":     append(slices.Clone(good), Entry{Path: "../x", Size: 1 << 40}),
		"no content":   {{Path: "a", Size: 0}},
		"empty":        nil,
	} {
		if _, err := OpenKnown(f.keys, entries, f.blockLen, f.fetch); err == nil {
			t.Errorf("%s: OpenKnown accepted the list", name)
		}
	}
	if _, err := OpenKnown(f.keys, good, 1000, f.fetch); err == nil {
		t.Error("OpenKnown accepted a block length that is no multiple of 16")
	}
	wantFetched(t, f.took())
}

// Spec §13.9: segment 0 and the directory segments stay unfilled, also
// when the archive was opened from a known directory.
func TestOpenKnownNeverFillsDirectorySegments(t *testing.T) {
	f := newFixture(t, readerFiles(), nil, 1024)
	b, err := OpenKnown(f.keys, f.layout.Entries(), f.blockLen, f.fetch)
	if err != nil {
		t.Fatal(err)
	}
	b.Window().FillMissing(isLost, 4)
	off, size := f.off(t, "film.mkv"), int64(len(f.files["film.mkv"]))
	if (off+size-1)/int64(f.blockLen) != int64(b.DirFrom()) {
		t.Fatal("fixture: the film does not end in the first directory segment")
	}
	f.lose(0, b.DirFrom())
	first := b.Entries()[slices.IndexFunc(b.Entries(), func(e Entry) bool { return e.Size > 0 })]
	r, _, _ := b.ReaderAt(first.Path)
	if _, err := r.ReadAt(make([]byte, 1), 0); !errors.Is(err, errLost) {
		t.Errorf("segment 0 lost: %v, want the fetch error", err)
	}
	r, _, _ = b.ReaderAt("film.mkv")
	if _, err := r.ReadAt(make([]byte, 1), size-1); !errors.Is(err, errLost) {
		t.Errorf("segment %d lost: %v, want the fetch error", b.DirFrom(), err)
	}
	if b.Window().Filled != 0 {
		t.Errorf("Filled = %d, want 0", b.Window().Filled)
	}
}

func TestSegmentFileNamesTheFirstFileInASegment(t *testing.T) {
	f := newFixture(t, readerFiles(), []string{"Extras"}, 1024)
	a := f.open(t)
	var content []Entry
	for _, e := range a.Entries() {
		if e.Size > 0 {
			content = append(content, e)
		}
	}
	film := f.off(t, "film.mkv")
	before := content[len(content)-2] // the file that ends where the film begins
	if content[len(content)-1].Path != "film.mkv" || film%1024 == 0 {
		t.Fatal("fixture: the film is not last, or begins on a segment boundary")
	}
	want := map[int]string{
		0:                   content[0].Path, // behind the start header
		int(film / 1024):    before.Path,     // shared: the first file in it
		int(film/1024) + 10: "film.mkv",
		a.DirFrom():         "film.mkv", // the film's tail, then the header
	}
	for seg, p := range want {
		if got, ok := a.SegmentFile(seg); !ok || got != p {
			t.Errorf("segment %d: %q, %v; want %q", seg, got, ok, p)
		}
	}
	for _, seg := range []int{f.nSeg(), -1} {
		if got, ok := a.SegmentFile(seg); ok {
			t.Errorf("segment %d: %q, want none", seg, got)
		}
	}
}

func TestFileSegmentsSpanTheFileWithItsPadding(t *testing.T) {
	f := newFixture(t, readerFiles(), []string{"Extras"}, 1024)
	a := f.open(t)
	for p, data := range readerFiles() {
		if len(data) == 0 {
			continue
		}
		off := f.off(t, p)
		end := off + (int64(len(data))+15)/16*16 // pad16
		first, last, ok := a.FileSegments(p)
		if !ok || first != int(off/1024) || last != int((end-1)/1024) {
			t.Errorf("%s: %d..%d, %v; want %d..%d", p, first, last, ok, off/1024, (end-1)/1024)
		}
	}
	for _, p := range []string{"leer.txt", "Extras", "Subs", "nothing"} {
		if _, _, ok := a.FileSegments(p); ok {
			t.Errorf("%s has segments", p)
		}
	}
}
