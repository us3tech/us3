package segwin

import (
	"bytes"
	"errors"
	"testing"
)

var errLost = errors.New("lost")

func isLost(err error) bool { return errors.Is(err, errLost) }

// A segment that must never be invented — in version 2 the header, whose
// zeros would be parsed as structure — fails like a lost segment without
// FillMissing, while its lost neighbour is still filled.
func TestNeverFillFailsInsteadOfZeros(t *testing.T) {
	const blockLen = 1000
	w := New(3, blockLen, 400, func(int) ([]byte, error) { return nil, errLost })
	w.FillMissing(isLost, 4)
	w.NeverFill(func(i int) bool { return i == 0 })

	if s, filled, err := w.Get(0); !errors.Is(err, errLost) {
		t.Errorf("Get(0) = %d bytes, filled %v, err %v; want the loss", len(s), filled, err)
	}
	s, filled, err := w.Get(1)
	if err != nil || !filled {
		t.Fatalf("Get(1): filled %v, err %v; want zeros", filled, err)
	}
	if !bytes.Equal(s, make([]byte, blockLen)) {
		t.Errorf("Get(1) returned %d bytes that are not all zeros, want %d zeros", len(s), blockLen)
	}
	if w.Filled != 1 {
		t.Errorf("Filled = %d, want 1", w.Filled)
	}
}

// A player reads a segment in many small pieces, and every piece reaches
// Get() again. Refilling the window each time would start depth
// goroutines per read — for one segment of 32 KB reads that is a hundred,
// all of which find the segment already there. Only what is genuinely
// missing may be started.
// The window has to be marked in flight before prefetch returns: if the
// goroutines registered themselves, a read arriving before they are
// scheduled would start the same window again (seen on a slow CI runner).
func TestPrefetchMarksTheWindowInFlightBeforeReturning(t *testing.T) {
	const blockLen, depth = 384_000, 8
	release := make(chan struct{})
	defer close(release)
	w := New(16, blockLen, 1000, func(int) ([]byte, error) { // the window fits behind segment 0
		<-release
		return make([]byte, blockLen), nil
	})
	w.ReadAhead(depth)

	w.prefetch(0)
	w.mu.Lock()
	got := len(w.inflight)
	w.mu.Unlock()
	if got != depth {
		t.Errorf("%d segments in flight right after prefetch, want %d", got, depth)
	}
}

func TestSegLen(t *testing.T) {
	w := New(3, 1000, 400, nil)
	for i, want := range map[int]int{0: 1000, 1: 1000, 2: 400, 3: 0, -1: 0} {
		if got := w.SegLen(i); got != want {
			t.Errorf("SegLen(%d) = %d, want %d", i, got, want)
		}
	}
}

// The counter hook sees every change under the window's lock, so a holder
// that mirrors the counters stays in step.
func TestOnCountMirrorsTheCounters(t *testing.T) {
	w := New(2, 10, 5, func(i int) ([]byte, error) { return make([]byte, 10), nil })
	var fetched, hits, filled int
	w.OnCount(func(f, h, fl int) { fetched, hits, filled = f, h, fl })
	for _, i := range []int{0, 0, 1} {
		if _, _, err := w.Get(i); err != nil {
			t.Fatal(err)
		}
	}
	if fetched != 2 || hits != 1 || filled != 0 {
		t.Errorf("mirrored %d/%d/%d, want 2/1/0", fetched, hits, filled)
	}
	if fetched != w.Fetched || hits != w.Hits || filled != w.Filled {
		t.Errorf("mirror %d/%d/%d differs from window %d/%d/%d",
			fetched, hits, filled, w.Fetched, w.Hits, w.Filled)
	}
}

// A lost NeverFill segment is still lost: it counts toward the run of its
// neighbours, so with maxRun 1 the segment beside it is not filled either.
func TestALostNeverFillSegmentCountsTowardTheRun(t *testing.T) {
	w := New(3, 1000, 400, func(int) ([]byte, error) { return nil, errLost })
	w.FillMissing(isLost, 1)
	w.NeverFill(func(i int) bool { return i == 0 })
	var gaveUp []int
	w.OnGiveUp(func(i int) { gaveUp = append(gaveUp, i) })

	if _, _, err := w.Get(0); !errors.Is(err, errLost) {
		t.Fatalf("Get(0): err %v, want the loss", err)
	}
	if _, filled, err := w.Get(1); err == nil || filled {
		t.Errorf("Get(1): filled %v, err %v; want a give-up, its run is 2", filled, err)
	}
	if len(gaveUp) != 1 || gaveUp[0] != 1 {
		t.Errorf("OnGiveUp saw %v, want [1]", gaveUp)
	}
	if w.Filled != 0 {
		t.Errorf("Filled = %d, want 0", w.Filled)
	}
}
