package sevenz

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math/rand/v2"
	"testing"
	"unicode/utf16"
)

func randomBytes(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, seed^0x5EED))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// memFiles serves contents from memory and records what was opened and
// closed.
type memFiles struct {
	data   map[string][]byte
	opened []string
	open   int
}

func (m *memFiles) Open(p string) (io.ReadCloser, error) {
	d, ok := m.data[p]
	if !ok {
		return nil, errors.New("no such file: " + p)
	}
	m.opened = append(m.opened, p)
	m.open++
	return &memFile{Reader: bytes.NewReader(d), m: m}, nil
}

type memFile struct {
	*bytes.Reader
	m *memFiles
}

func (f *memFile) Close() error { f.m.open--; return nil }

func sampleFiles() map[string][]byte {
	return map[string][]byte{
		"film.mkv":       randomBytes(100_000, 1),
		"film.nfo":       randomBytes(333, 2),
		"Subs/de.srt":    randomBytes(4096, 3),
		"Subs/en.srt":    randomBytes(17, 4),
		"leer.txt":       nil,
		"Ünïcödé/日本.txt": randomBytes(31, 5),
	}
}

func sampleLayout(t *testing.T, files map[string][]byte) *Layout {
	t.Helper()
	var entries []Entry
	for p, d := range files {
		entries = append(entries, Entry{Path: p, Size: int64(len(d))})
	}
	entries = append(entries, Entry{Path: "Extras", Dir: true})
	l, err := NewLayout(arranged(t, entries), testKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func writeAll(t *testing.T, l *Layout, m *memFiles) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(&buf, l, m.Open); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Each run lays the folder out on its own, from entries listed in map order,
// as a resume or a repost does: only names, sizes and keys may matter.
func TestWriteIsDeterministic(t *testing.T) {
	files := sampleFiles()
	l := sampleLayout(t, files)
	var entries []Entry
	for p, d := range files {
		entries = append(entries, Entry{Path: p, Size: int64(len(d))})
	}
	entries = append(entries, Entry{Path: "Extras", Dir: true})
	l2, err := NewLayout(arranged(t, entries), l.keys)
	if err != nil {
		t.Fatal(err)
	}
	a := writeAll(t, l, &memFiles{data: files})
	b := writeAll(t, l2, &memFiles{data: files})
	if !bytes.Equal(a, b) {
		t.Error("two runs over the same files and keys differ")
	}
}

func TestWriteStartsAndEndsAsTheLayoutSays(t *testing.T) {
	files := sampleFiles()
	l := sampleLayout(t, files)
	m := &memFiles{data: files}
	s := writeAll(t, l, m)
	if int64(len(s)) != l.StreamSize() {
		t.Fatalf("stream is %d bytes, layout says %d", len(s), l.StreamSize())
	}
	if !bytes.Equal(s[:32], l.StartHeader()) {
		t.Error("stream does not start with the start header")
	}
	if !bytes.HasSuffix(s, l.Pointer()) {
		t.Error("stream does not end with the pointer")
	}
	var want []string
	for _, e := range l.Entries() {
		if e.Size > 0 {
			want = append(want, e.Path)
		}
	}
	if len(m.opened) != len(want) {
		t.Fatalf("opened %v, want %v", m.opened, want)
	}
	for i := range want {
		if m.opened[i] != want[i] {
			t.Fatalf("opened %v, want %v", m.opened, want)
		}
	}
	if m.open != 0 {
		t.Errorf("%d files left open", m.open)
	}
}

func TestWriteFailsWhenAFileGrew(t *testing.T) {
	testSizeChange(t, func(d []byte) []byte { return append(d, 'x') })
}

func TestWriteFailsWhenAFileShrank(t *testing.T) {
	testSizeChange(t, func(d []byte) []byte { return d[:len(d)-1] })
}

func testSizeChange(t *testing.T, change func([]byte) []byte) {
	t.Helper()
	files := sampleFiles()
	l := sampleLayout(t, files)
	for _, p := range []string{"Subs/en.srt", "film.mkv"} {
		changed := make(map[string][]byte, len(files))
		for k, v := range files {
			changed[k] = v
		}
		changed[p] = change(bytes.Clone(files[p]))
		m := &memFiles{data: changed}
		err := Write(io.Discard, l, m.Open)
		if !errors.Is(err, ErrSizeChanged) {
			t.Errorf("%s: err = %v, want ErrSizeChanged", p, err)
		}
		if m.open != 0 {
			t.Errorf("%s: %d files left open after the error", p, m.open)
		}
	}
}

func TestWriteStopsAtAWriterError(t *testing.T) {
	files := sampleFiles()
	l := sampleLayout(t, files)
	m := &memFiles{data: files}
	boom := errors.New("boom")
	err := Write(&failAfter{n: 50_000, err: boom}, l, m.Open)
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want the writer's error", err)
	}
	if m.open != 0 {
		t.Errorf("%d files left open after the error", m.open)
	}
}

type failAfter struct {
	n   int
	err error
}

func (f *failAfter) Write(p []byte) (int, error) {
	if len(p) > f.n {
		return 0, f.err
	}
	f.n -= len(p)
	return len(p), nil
}

func TestNoNameInTheStream(t *testing.T) {
	files := map[string][]byte{
		"Geheimfilm.mkv":           randomBytes(70_000, 7),
		"Untertitelordner/nur.srt": randomBytes(200, 8),
		"Ölbild-Ordner/Ärger.txt":  randomBytes(90, 9),
	}
	l := sampleLayout(t, files)
	s := writeAll(t, l, &memFiles{data: files})
	for _, name := range []string{"Geheimfilm", "Untertitelordner", "Ölbild-Ordner", "Ärger", "Extras", ".mkv", ".srt"} {
		if bytes.Contains(s, []byte(name)) {
			t.Errorf("%q appears as UTF-8 in the stream", name)
		}
		var u16 []byte
		for _, u := range utf16.Encode([]rune(name)) {
			u16 = binary.LittleEndian.AppendUint16(u16, u)
		}
		if bytes.Contains(s, u16) {
			t.Errorf("%q appears as UTF-16LE in the stream", name)
		}
	}
}
