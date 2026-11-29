// Package state keeps the service's state on disk: one JSON file with the
// metadata per job, plus a bitmap for the segment progress next to it.
//
// Why a bitmap and not a list: a 4K movie has around 160,000 segments at a
// 375 KiB block size. As a list, every article would mean rewriting a growing
// file; as a bitmap, it's 20 KB and a write to exactly one byte position.
package state

import (
	"encoding/binary"
	"errors"
	"os"
	"sync"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/source"
)

// headerLen is the length of the file header: magic, segment count, PAR2
// article count.
const headerLen = 16

var magic = [8]byte{'u', 's', '3', 'b', 'i', 't', 's', 1}

// Bitmap remembers which articles have arrived at the server. Segments and
// PAR2 articles sit as two ranges back to back in the same file.
type Bitmap struct {
	mu    sync.Mutex
	f     *os.File
	bits  []byte
	nSeg  int
	nPar2 int
}

// NewBitmap opens an existing bitmap or creates one. If the sizes don't match
// what's expected, it's another job's bitmap — better an error than a wrong
// progress.
func NewBitmap(path string, nSeg, nPar2 int) (*Bitmap, error) {
	if nSeg < 0 || nPar2 < 0 {
		return nil, errors.New(i18n.Tf("negative sizes: %d/%d", nSeg, nPar2))
	}
	length := headerLen + (nSeg+7)/8 + (nPar2+7)/8

	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}

	b := &Bitmap{f: f, nSeg: nSeg, nPar2: nPar2, bits: make([]byte, length)}
	if st.Size() == 0 {
		copy(b.bits[0:8], magic[:])
		binary.LittleEndian.PutUint32(b.bits[8:12], uint32(nSeg))
		binary.LittleEndian.PutUint32(b.bits[12:16], uint32(nPar2))
		if _, err := f.WriteAt(b.bits, 0); err != nil {
			f.Close()
			return nil, err
		}
		return b, nil
	}

	if st.Size() != int64(length) {
		f.Close()
		return nil, errors.New(i18n.Tf("%s is %d bytes, expected %d — that's another job's bitmap",
			path, st.Size(), length))
	}
	if _, err := f.ReadAt(b.bits, 0); err != nil {
		f.Close()
		return nil, err
	}
	if [8]byte(b.bits[0:8]) != magic {
		f.Close()
		return nil, errors.New(i18n.Tf("%s doesn't carry the expected magic", path))
	}
	if s := binary.LittleEndian.Uint32(b.bits[8:12]); int(s) != nSeg {
		f.Close()
		return nil, errors.New(i18n.Tf("%s names %d segments, expected %d", path, s, nSeg))
	}
	if p := binary.LittleEndian.Uint32(b.bits[12:16]); int(p) != nPar2 {
		f.Close()
		return nil, errors.New(i18n.Tf("%s names %d PAR2 articles, expected %d", path, p, nPar2))
	}
	return b, nil
}

// rangeFor returns the start byte and count for a kind.
func (b *Bitmap) rangeFor(kind source.Kind) (start, count int, ok bool) {
	switch kind {
	case source.Segment:
		return headerLen, b.nSeg, true
	case source.PAR2:
		return headerLen + (b.nSeg+7)/8, b.nPar2, true
	}
	return 0, 0, false
}

// Set marks the article as arrived and writes through the one affected byte.
// No sync here — that would cost too much at 50 articles a second; the caller
// takes care of that at calmer intervals (see Sync).
func (b *Bitmap) Set(kind source.Kind, index int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	start, count, ok := b.rangeFor(kind)
	if !ok {
		return errors.New(i18n.Tf("unknown kind %v", kind))
	}
	if index < 0 || index >= count {
		return errors.New(i18n.Tf("%v %d is outside 0..%d", kind, index, count-1))
	}
	pos := start + index/8
	b.bits[pos] |= 1 << (index % 8)
	_, err := b.f.WriteAt(b.bits[pos:pos+1], int64(pos))
	return err
}

func (b *Bitmap) Has(kind source.Kind, index int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	start, count, ok := b.rangeFor(kind)
	if !ok || index < 0 || index >= count {
		return false
	}
	return b.bits[start+index/8]&(1<<(index%8)) != 0
}

// Missing lists what hasn't arrived yet. The caller turns it into the
// map upload.Options.OnlySegments takes, pairing each index with the
// generation to post it under.
func (b *Bitmap) Missing(kind source.Kind) []int {
	b.mu.Lock()
	defer b.mu.Unlock()
	start, count, ok := b.rangeFor(kind)
	if !ok {
		return nil
	}
	var out []int
	for i := 0; i < count; i++ {
		if b.bits[start+i/8]&(1<<(i%8)) == 0 {
			out = append(out, i)
		}
	}
	return out
}

func (b *Bitmap) Count(kind source.Kind) (set, total int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	start, count, ok := b.rangeFor(kind)
	if !ok {
		return 0, 0
	}
	for i := 0; i < count; i++ {
		if b.bits[start+i/8]&(1<<(i%8)) != 0 {
			set++
		}
	}
	return set, count
}

// Sync pushes the state to disk. Called periodically and on shutdown, not on
// every article — what's lost between two syncs leads to a repeated POST on
// resume, and the server answers that with 441, which counts as success
// (docs/daemon-analysis.md §2).
func (b *Bitmap) Sync() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.f.Sync()
}

func (b *Bitmap) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.f == nil {
		return nil
	}
	err := b.f.Sync()
	if cerr := b.f.Close(); err == nil {
		err = cerr
	}
	b.f = nil
	return err
}
