package sevenz

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/segwin"
)

// Archive is the opened directory of a version 2 stream. Its files are read
// segment by segment, fetching only what a range needs (Spec §13.8).
type Archive struct {
	layout   *Layout
	keys     Keys
	block    cipher.Block
	w        *segwin.Window
	blockLen int
	dirFrom  int

	files    map[string]*member // every entry and every implicit folder
	content  []string           // paths of the files with content, by k
	crcKnown bool
}

// member is a file or folder of the archive as fs.FS sees it.
type member struct {
	name     string // base name; "." for the root
	dir      bool
	size     int64
	k        int   // index among the files with content, -1 without
	off      int64 // fileOff(k)
	crc      uint32
	children []*member // sorted by name
}

// Open fetches segment 0 and the last segment in parallel, then the header
// (Spec §13.8, steps 2 to 4). A segment that cannot be fetched fails with
// that fetch error; a stream that is not what the keys and streamSize
// describe fails with ErrNotThisArchive.
func Open(k Keys, streamSize int64, blockLen int, fetch segwin.FetchFunc) (*Archive, error) {
	if len(k.Salt) != 16 || len(k.HeaderIV) != 16 || k.FileIV == nil {
		return nil, errors.New(i18n.T("the archive keys are incomplete"))
	}
	if blockLen < 16 || blockLen%16 != 0 {
		return nil, errors.New(i18n.Tf("the block length %d is not a positive multiple of 16", blockLen))
	}
	if streamSize < startHeaderLen+minPointerLen {
		return nil, notThis(nil)
	}
	nSeg, lastLen := segments(streamSize, blockLen)
	a := &Archive{keys: k, blockLen: blockLen, w: segwin.New(nSeg, blockLen, lastLen, fetch)}

	// Step 2: both ends at once.
	d := &dirReader{w: a.w, blockLen: blockLen, held: map[int][]byte{}}
	if err := d.fetch(slices.Compact([]int{0, nSeg - 1})); err != nil {
		return nil, err
	}

	start, err := d.bytes(0, startHeaderLen)
	if err != nil {
		return nil, err
	}
	next, ptrLen, err := startFields(start)
	if err != nil {
		return nil, err
	}
	if ptrLen < minPointerLen || ptrLen > maxPointerLen || startHeaderLen+next+ptrLen != streamSize {
		return nil, notThis(nil)
	}

	// Step 3.
	ptr, err := d.bytes(streamSize-ptrLen, streamSize)
	if err != nil {
		return nil, err
	}
	dataLen, hLen, salt, headerIV, err := parsePointer(ptr)
	if err != nil {
		return nil, err
	}
	// The rebuilt start header also covers the CRC over the pointer.
	if !bytes.Equal(salt, k.Salt) || !bytes.Equal(headerIV, k.HeaderIV) || hLen > next ||
		dataLen != next-pad16(hLen) || !bytes.Equal(start, startHeader(next, ptr)) {
		return nil, notThis(nil)
	}

	// Step 4.
	h, err := d.bytes(startHeaderLen+dataLen, startHeaderLen+next)
	if err != nil {
		return nil, err
	}
	a.block, err = aes.NewCipher(k.AESKey())
	if err != nil {
		return nil, err
	}
	cipher.NewCBCDecrypter(a.block, k.HeaderIV).CryptBlocks(h, h)
	l, crcs, err := readDirectory(h, hLen, dataLen, k)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(l.Pointer(), ptr) || !bytes.Equal(l.StartHeader(), start) {
		return nil, notThis(nil)
	}
	a.finish(l, crcs)
	return a, nil
}

// OpenKnown builds the archive from a directory an earlier Open returned
// for the same keys, fetching nothing (Spec §13.8, step 5): a token fixes
// its directory for good. The entries are checked as NewLayout checks
// them, but the caller vouches that they belong to the stream: nothing is
// checked against a stream size or fetched. The header's CRCs are not part
// of the list, so CRC reports none.
func OpenKnown(k Keys, entries []Entry, blockLen int, fetch segwin.FetchFunc) (*Archive, error) {
	if blockLen < 16 || blockLen%16 != 0 {
		return nil, errors.New(i18n.Tf("the block length %d is not a positive multiple of 16", blockLen))
	}
	l, err := NewLayout(entries, k)
	if err != nil {
		return nil, err
	}
	nSeg, lastLen := segments(l.StreamSize(), blockLen)
	a := &Archive{keys: k, blockLen: blockLen, w: segwin.New(nSeg, blockLen, lastLen, fetch)}
	if a.block, err = aes.NewCipher(k.AESKey()); err != nil {
		return nil, err
	}
	a.finish(l, nil)
	return a, nil
}

// finish is the part of opening that only needs the layout. crcs is nil
// when the header was not read.
func (a *Archive) finish(l *Layout, crcs []uint32) {
	a.layout = l
	a.dirFrom = l.DirFrom(a.blockLen)
	dirFrom := a.dirFrom
	// Zeros in these segments would be parsed as structure (Spec §13.9).
	a.w.NeverFill(func(i int) bool { return i == 0 || i >= dirFrom })
	a.index(crcs)
}

func segments(streamSize int64, blockLen int) (nSeg, lastLen int) {
	bl := int64(blockLen)
	n := (streamSize + bl - 1) / bl
	return int(n), int(streamSize - (n-1)*bl)
}

func dirError(err error) error {
	return fmt.Errorf("%s: %w", i18n.T("the directory of the archive cannot be fetched"), err)
}

// dirReader holds on to every directory segment it fetched while Open runs:
// a header with many entries spans more segments than the window caches,
// and none of them may be fetched twice.
type dirReader struct {
	w        *segwin.Window
	blockLen int
	held     map[int][]byte
}

const maxInFlight = 8

// fetch gets the segments not yet held, at most maxInFlight at a time, and
// starts none after the first failure: the header is useless without every
// one of its segments.
func (d *dirReader) fetch(idx []int) error {
	segs := make([][]byte, len(idx))
	errs := make([]error, len(idx))
	sem := make(chan struct{}, maxInFlight)
	var failed atomic.Bool
	var wg sync.WaitGroup
	for j, i := range idx {
		if _, ok := d.held[i]; ok {
			continue
		}
		sem <- struct{}{}
		if failed.Load() {
			<-sem
			break
		}
		wg.Go(func() {
			defer func() { <-sem }()
			segs[j], _, errs[j] = d.w.Get(i)
			if errs[j] != nil {
				failed.Store(true)
			}
		})
	}
	wg.Wait()
	// One line for the user: the failure at the lowest segment stands for all.
	first := -1
	for j, err := range errs {
		if err != nil && (first < 0 || idx[j] < idx[first]) {
			first = j
		}
	}
	if first >= 0 {
		return dirError(errs[first])
	}
	for j, i := range idx {
		if segs[j] != nil {
			d.held[i] = segs[j]
		}
	}
	return nil
}

// bytes returns a fresh copy of the stream bytes [from, to).
func (d *dirReader) bytes(from, to int64) ([]byte, error) {
	if from >= to {
		return nil, notThis(nil)
	}
	bl := int64(d.blockLen)
	var idx []int
	for i := from / bl; i*bl < to; i++ {
		idx = append(idx, int(i))
	}
	if err := d.fetch(idx); err != nil {
		return nil, err
	}
	out := make([]byte, 0, to-from)
	for _, i := range idx {
		s, segStart := d.held[i], int64(i)*bl
		lo, hi := max(from-segStart, 0), min(to-segStart, bl)
		if int64(len(s)) < hi {
			return nil, dirError(errors.New(i18n.Tf("segment %d is %d bytes short", i, hi-int64(len(s)))))
		}
		out = append(out, s[lo:hi]...)
	}
	return out, nil
}

// index builds the tree that fs.FS and ReaderAt serve.
func (a *Archive) index(crcs []uint32) {
	root := &member{name: ".", dir: true, k: -1}
	a.files = map[string]*member{".": root}
	var parent func(p string) *member
	parent = func(p string) *member {
		d := path.Dir(p)
		if m, ok := a.files[d]; ok {
			return m
		}
		m := &member{name: path.Base(d), dir: true, k: -1}
		a.files[d] = m
		pp := parent(d)
		pp.children = append(pp.children, m)
		return m
	}
	a.crcKnown = crcs != nil
	k := 0
	for _, e := range a.layout.entries {
		m := &member{name: path.Base(e.Path), dir: e.Dir, size: e.Size, k: -1}
		if e.Size > 0 {
			a.content = append(a.content, e.Path)
			m.k, m.off = k, a.layout.FileOff(k)
			if crcs != nil {
				m.crc = crcs[k]
			}
			k++
		}
		a.files[e.Path] = m
		p := parent(e.Path)
		p.children = append(p.children, m)
	}
	for _, m := range a.files {
		slices.SortFunc(m.children, func(x, y *member) int { return strings.Compare(x.name, y.name) })
	}
}

func (a *Archive) Entries() []Entry { return a.layout.Entries() }

// Keys are the keys the archive was opened with. A copy of keys from
// KeysOf shares their derived AES key, so handing them to OpenKnown later
// skips the 2^19 rounds (Spec §13.2).
func (a *Archive) Keys() Keys { return a.keys }

// DirFrom is the first segment that carries header or pointer bytes.
func (a *Archive) DirFrom() int { return a.dirFrom }

// SegmentFile names the first file with content whose bytes, padding
// included, lie in segment i: what a lost segment damages, for a caller
// that reports it. A segment of start header, header and pointer alone
// names none.
func (a *Archive) SegmentFile(i int) (string, bool) {
	bl := int64(a.blockLen)
	from, to := int64(i)*bl, int64(i+1)*bl
	l := a.layout
	k, _ := slices.BinarySearchFunc(l.offs, from, func(off, from int64) int {
		if off < from {
			return -1
		}
		return 1
	})
	// k is the first file starting at or after from; the one before may
	// reach into the segment.
	if k > 0 && l.offs[k-1]+pad16(l.sizes[k-1]) > from {
		k--
	}
	if i < 0 || k == len(l.offs) || l.offs[k] >= to {
		return "", false
	}
	return a.content[k], true
}

// FileSegments are the first and the last segment holding bytes of the file
// at p, padding included; ok is false for a folder, an empty file or a path
// the archive does not hold.
func (a *Archive) FileSegments(p string) (first, last int, ok bool) {
	m, found := a.files[p]
	if !found || m.k < 0 {
		return 0, 0, false
	}
	bl := int64(a.blockLen)
	return int(m.off / bl), int((m.off + pad16(m.size) - 1) / bl), true
}

// Window is for FillMissing, OnFill, OnGiveUp, ReadAhead and the counters.
// Segment 0 and the segments from DirFrom on are never filled.
func (a *Archive) Window() *segwin.Window { return a.w }

// CRC is the CRC-32 of a file's plaintext as the header states it; an empty
// file has CRC 0. Nothing here verifies it: a streaming reader never holds a
// whole file. An archive from OpenKnown has not read the header and knows
// no CRC.
func (a *Archive) CRC(p string) (uint32, bool) {
	m, ok := a.files[p]
	if !ok || m.dir || !a.crcKnown {
		return 0, false
	}
	return m.crc, true
}

// ReaderAt serves the plaintext of a file, with or without content. Reads
// end at the file's size, never in its padding.
func (a *Archive) ReaderAt(p string) (io.ReaderAt, int64, error) {
	m, ok := a.files[p]
	if !ok || m.dir {
		return nil, 0, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
	}
	return &fileReader{a: a, m: m}, m.size, nil
}

type fileReader struct {
	a *Archive
	m *member
}

// ReadAt follows Spec §13.8, step 6: decrypt from the first needed cipher
// block, with the block before it as IV. It returns io.EOF as bytes.Reader
// does: only when fewer than len(p) bytes are returned.
func (r *fileReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New(i18n.Tf("negative offset %d", off))
	}
	size := r.m.size
	if off >= size {
		return 0, io.EOF
	}
	want := min(int64(len(p)), size-off)
	if want == 0 {
		return 0, nil
	}
	a, b := off, off+want-1
	b0 := a / 16
	c0 := r.m.off + 16*b0
	end := r.m.off + 16*(b/16+1)
	from := c0
	if b0 > 0 {
		from -= 16
	}
	buf, zeroed, err := r.a.data(from, end)
	if err != nil {
		return 0, err
	}
	iv := r.a.keys.FileIV(uint64(r.m.k))
	if b0 > 0 {
		iv, buf = buf[:16], buf[16:]
	}
	cipher.NewCBCDecrypter(r.a.block, iv).CryptBlocks(buf, buf)
	// Plaintext from invented ciphertext is not plaintext; the block after a
	// gap stays garbage, as Spec §13.9 allows.
	for _, z := range zeroed {
		lo, hi := max(z[0]-c0, 0), max(z[1]-c0, 0)
		clear(buf[lo:hi])
	}
	n := copy(p, buf[a-16*b0:a-16*b0+want])
	if want < int64(len(p)) {
		return n, io.EOF
	}
	return n, nil
}

// data returns a fresh copy of the stream bytes [from, to), each segment
// through the window, and the stream ranges that were filled with zeros.
func (a *Archive) data(from, to int64) ([]byte, [][2]int64, error) {
	bl := int64(a.blockLen)
	out := make([]byte, 0, to-from)
	var zeroed [][2]int64
	for i := int(from / bl); int64(i)*bl < to; i++ {
		s, filled, err := a.w.Get(i)
		if err != nil {
			return nil, nil, err
		}
		segStart := int64(i) * bl
		lo, hi := max(from-segStart, 0), min(to-segStart, bl)
		if int64(len(s)) < hi {
			return nil, nil, errors.New(i18n.Tf("segment %d is %d bytes short", i, hi-int64(len(s))))
		}
		out = append(out, s[lo:hi]...)
		if filled {
			zeroed = append(zeroed, [2]int64{segStart + lo, segStart + hi})
		}
	}
	return out, zeroed, nil
}

// Open implements fs.FS. Files also satisfy io.ReaderAt and io.Seeker.
func (a *Archive) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	m, ok := a.files[name]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	if m.dir {
		return &dirFile{m: m, path: name}, nil
	}
	return &file{r: &fileReader{a: a, m: m}, path: name}, nil
}

// member is both the fs.FileInfo and the fs.DirEntry of an entry.
func (m *member) Name() string { return m.name }
func (m *member) Size() int64  { return m.size }
func (m *member) Mode() fs.FileMode {
	if m.dir {
		return fs.ModeDir | 0o555
	}
	return 0o444
}

// ModTime is the zero time: the archive carries no timestamps (Spec §13.3).
func (m *member) ModTime() time.Time         { return time.Time{} }
func (m *member) IsDir() bool                { return m.dir }
func (m *member) Sys() any                   { return nil }
func (m *member) Type() fs.FileMode          { return m.Mode().Type() }
func (m *member) Info() (fs.FileInfo, error) { return m, nil }
func (m *member) String() string             { return fs.FormatDirEntry(m) }

func closedErr(op, p string) error { return &fs.PathError{Op: op, Path: p, Err: fs.ErrClosed} }

type file struct {
	r      *fileReader
	path   string
	pos    int64
	closed bool
}

func (f *file) Read(p []byte) (int, error) {
	if f.closed {
		return 0, closedErr("read", f.path)
	}
	if f.pos >= f.r.m.size {
		return 0, io.EOF
	}
	n, err := f.r.ReadAt(p, f.pos)
	f.pos += int64(n)
	if err == io.EOF && n > 0 {
		err = nil
	}
	return n, err
}

func (f *file) Seek(offset int64, whence int) (int64, error) {
	if f.closed {
		return 0, closedErr("seek", f.path)
	}
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += f.pos
	case io.SeekEnd:
		offset += f.r.m.size
	default:
		return 0, &fs.PathError{Op: "seek", Path: f.path, Err: fs.ErrInvalid}
	}
	if offset < 0 {
		return 0, &fs.PathError{Op: "seek", Path: f.path, Err: fs.ErrInvalid}
	}
	f.pos = offset
	return offset, nil
}

func (f *file) ReadAt(p []byte, off int64) (int, error) {
	if f.closed {
		return 0, closedErr("read", f.path)
	}
	return f.r.ReadAt(p, off)
}

func (f *file) Stat() (fs.FileInfo, error) { return f.r.m, nil }
func (f *file) Close() error               { f.closed = true; return nil }

type dirFile struct {
	m      *member
	path   string
	next   int
	closed bool
}

func (d *dirFile) ReadDir(n int) ([]fs.DirEntry, error) {
	if d.closed {
		return nil, closedErr("readdir", d.path)
	}
	rest := d.m.children[d.next:]
	if n > 0 && len(rest) == 0 {
		return nil, io.EOF
	}
	if n > 0 && n < len(rest) {
		rest = rest[:n]
	}
	d.next += len(rest)
	out := make([]fs.DirEntry, len(rest))
	for i, m := range rest {
		out[i] = m
	}
	return out, nil
}

func (d *dirFile) Stat() (fs.FileInfo, error) { return d.m, nil }
func (d *dirFile) Close() error               { d.closed = true; return nil }
func (d *dirFile) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.path, Err: fs.ErrInvalid}
}

// DirFrom reads the plaintext pointer from the last segment, and from the
// one before only when the pointer reaches into it, and returns the first
// directory segment (Spec §13.7). It needs no key: the pointer is found by
// its shape and by the stream size it must add up to.
func DirFrom(streamSize int64, blockLen int, fetch segwin.FetchFunc) (int, error) {
	if blockLen < 16 || blockLen%16 != 0 {
		return 0, errors.New(i18n.Tf("the block length %d is not a positive multiple of 16", blockLen))
	}
	if streamSize < startHeaderLen+minPointerLen {
		return 0, notThis(nil)
	}
	nSeg, lastLen := segments(streamSize, blockLen)
	tail, err := fetchFull(fetch, nSeg-1, lastLen)
	if err != nil {
		return 0, err
	}
	if from, ok := findPointer(tail, streamSize, blockLen); ok {
		return from, nil
	}
	if lastLen >= maxPointerLen || nSeg == 1 {
		return 0, notThis(nil)
	}
	prev, err := fetchFull(fetch, nSeg-2, blockLen)
	if err != nil {
		return 0, err
	}
	if from, ok := findPointer(append(slices.Clone(prev), tail...), streamSize, blockLen); ok {
		return from, nil
	}
	return 0, notThis(nil)
}

func fetchFull(fetch segwin.FetchFunc, i, n int) ([]byte, error) {
	s, err := fetch(i)
	if err != nil {
		return nil, dirError(err)
	}
	if len(s) < n {
		return nil, dirError(errors.New(i18n.Tf("segment %d is %d bytes short", i, n-len(s))))
	}
	return s[:n], nil
}

// findPointer looks for exactly one pointer of the shape of Spec §13.4 at
// the end of tail that adds up to streamSize.
func findPointer(tail []byte, streamSize int64, blockLen int) (int, bool) {
	found := -1
	for ptrLen := minPointerLen; ptrLen <= min(maxPointerLen, len(tail)); ptrLen++ {
		dataLen, hLen, _, _, err := parsePointer(tail[len(tail)-ptrLen:])
		if err != nil || dataLen > streamSize || hLen > streamSize ||
			startHeaderLen+dataLen+pad16(hLen)+int64(ptrLen) != streamSize {
			continue
		}
		if found >= 0 {
			return 0, false
		}
		found = int((startHeaderLen + dataLen) / int64(blockLen))
	}
	return found, found >= 0
}
