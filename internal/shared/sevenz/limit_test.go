package sevenz

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// A folder whose header would pass the limit is refused by the writer
// (Spec §13.3): long names on empty files, no content needed.
func TestLayoutRefusesAHeaderBeyondTheLimit(t *testing.T) {
	name := strings.Repeat(strings.Repeat("x", 250)+"/", 4)
	n := MaxHeaderLen/(2*len(name)+2) + 100
	entries := []Entry{{Path: "film.mkv", Size: 1}}
	for i := range n {
		entries = append(entries, Entry{Path: fmt.Sprintf("%s%06d", name, i)})
	}
	if _, err := StreamSize(arranged(t, entries)); err == nil || !strings.Contains(err.Error(), "64 MiB") {
		t.Errorf("StreamSize: %v; want the refusal naming the limit", err)
	}
	if _, err := NewLayout(arranged(t, entries[:n/2]), readerKeys(t)); err != nil {
		t.Errorf("half as many entries: %v; want a layout", err)
	}
}

// tailOnly is a stream whose start header and pointer claim a header of
// hLen bytes; every byte between them is zero and nothing is stored, so a
// claim of many megabytes costs nothing but the requests it provokes.
type tailOnly struct {
	start, ptr []byte
	size       int64
	blockLen   int

	mu      sync.Mutex
	fetched map[int]int
}

func newTailOnly(k Keys, hLen int64, blockLen int) *tailOnly {
	const dataLen = 32
	ptr := pointer(dataLen, hLen, k.Salt, k.HeaderIV)
	return &tailOnly{start: startHeader(dataLen+pad16(hLen), ptr), ptr: ptr,
		size: startHeaderLen + dataLen + pad16(hLen) + int64(len(ptr)), blockLen: blockLen, fetched: map[int]int{}}
}

func (s *tailOnly) fetch(i int) ([]byte, error) {
	s.mu.Lock()
	s.fetched[i]++
	s.mu.Unlock()
	bl := int64(s.blockLen)
	from, to := int64(i)*bl, min(int64(i+1)*bl, s.size)
	if from >= to {
		return nil, fmt.Errorf("no segment %d", i)
	}
	seg := make([]byte, to-from)
	copy(seg, s.start[min(from, startHeaderLen):min(to, startHeaderLen)])
	if p := s.size - int64(len(s.ptr)); to > p {
		copy(seg[max(p-from, 0):], s.ptr[max(from-p, 0):])
	}
	return seg, nil
}

// pointerBeyondTheLimit is a case of TestHostileHeaders: a forged pointer
// that claims a header past the limit is rejected before any header segment
// is requested (Spec §13.8, step 3), only segment 0 and the segments that
// hold the pointer.
func pointerBeyondTheLimit(t *testing.T, k Keys) {
	s := newTailOnly(k, MaxHeaderLen+1, 1024)
	nSeg := int((s.size + 1023) / 1024)
	if _, err := Open(k, s.size, s.blockLen, s.fetch); !errors.Is(err, ErrNotThisArchive) {
		t.Errorf("Open: %v, want ErrNotThisArchive", err)
	}
	for i := range s.fetched {
		if i != 0 && i < nSeg-2 {
			t.Errorf("Open fetched %d segments, among them %d; want only 0 and the pointer's", len(s.fetched), i)
			break
		}
	}
	s.fetched = map[int]int{}
	if _, err := DirFrom(s.size, s.blockLen, s.fetch); !errors.Is(err, ErrNotThisArchive) {
		t.Errorf("DirFrom: %v, want ErrNotThisArchive", err)
	}
	if len(s.fetched) > 2 {
		t.Errorf("DirFrom fetched %v; want the pointer's segments only", s.fetched)
	}

	// The same forge at the limit is taken as a header and read: the forge
	// is sound, it is the length that is refused.
	ok := newTailOnly(k, 64*1024, 1024)
	if _, err := Open(k, ok.size, ok.blockLen, ok.fetch); !errors.Is(err, ErrNotThisArchive) {
		t.Fatalf("Open within the limit: %v, want ErrNotThisArchive from the zero header", err)
	}
	if len(ok.fetched) < 64 {
		t.Errorf("a header within the limit was not fetched: %d segments", len(ok.fetched))
	}
}

// A header segment that fails stops further requests: at most the fetches
// already in flight finish.
func TestAFailingHeaderSegmentStopsTheFetches(t *testing.T) {
	f := newFixture(t, manyFiles(), nil, 128)
	from := f.layout.DirFrom(f.blockLen)
	header := f.nSeg() - 1 - from
	if header < 64 {
		t.Fatalf("fixture: header spans only %d segments", header)
	}
	f.lose(from)
	slow := func(i int) ([]byte, error) {
		if i != from {
			time.Sleep(2 * time.Millisecond)
		}
		return f.fetch(i)
	}
	_, err := Open(f.keys, int64(len(f.stream)), f.blockLen, slow)
	if !errors.Is(err, errLost) {
		t.Fatalf("Open: %v, want the fetch error", err)
	}
	if n := len(f.took()); n > 2+2*maxInFlight {
		t.Errorf("%d segments requested of a header of %d after its first segment failed; want at most %d",
			n, header, 2+2*maxInFlight)
	}
}
