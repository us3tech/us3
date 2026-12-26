// Package segwin fetches the segments of a stream on demand: cached,
// deduplicated, read ahead, and a definitively lost one filled with zeros
// where the caller allows it (Spec §8.1, §8.6). It knows nothing about what
// the segments contain; zipaes and sevenz decrypt on top of it.
package segwin

import (
	"fmt"
	"sync"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// FetchFunc returns the i-th segment of the stream — in production an NNTP
// fetch using the message ID derived from the token.
type FetchFunc func(i int) ([]byte, error)

// DefaultMaxRun is what Spec §8.1 recommends: beyond four consecutive gaps a
// stream is broken rather than glitchy, and the read fails instead of filling.
const DefaultMaxRun = 4

// Window serves the segments of one stream. Fetched, Hits and Filled are
// written only by the window, under its lock; a caller reads them without
// the lock once its own Gets have returned, or mirrors them through OnCount.
type Window struct {
	nSeg, blockLen, lastLen int
	fetch                   FetchFunc

	mu       sync.Mutex // guards cache, order, the counters and the fill state below
	cache    map[int][]byte
	order    []int // insertion order, for eviction
	limit    int
	inflight map[int]*fetchOp

	Fetched int // how many segments were actually fetched
	Hits    int // how often the cache was enough
	Filled  int // how often a segment was served as zeros

	onCount func(fetched, hits, filled int)

	isMissing func(error) bool // recognizes a definitive loss; nil disables filling
	maxRun    int              // longest run of consecutive gaps still filled
	missing   map[int]bool     // every index found definitively lost so far
	neverFill func(i int) bool // segments whose zeros would be read as data
	onFill    func(i int)      // told about a gap that was actually served
	onGiveUp  func(i int)      // told about a loss in a run too long to fill

	ahead int // segments to keep in flight beyond the one being read
}

// New returns a window over nSeg segments, each blockLen long except the
// last, which is lastLen long.
func New(nSeg, blockLen int, lastLen int, fetch FetchFunc) *Window {
	return &Window{nSeg: nSeg, blockLen: blockLen, lastLen: lastLen, fetch: fetch,
		cache: map[int][]byte{}, limit: 16, inflight: map[int]*fetchOp{}}
}

// fetchOp is one running fetch. Everyone who wants the same segment waits on
// it and shares its result, so a read never asks for a segment its own
// prefetch is already fetching.
type fetchOp struct {
	done chan struct{}
	s    []byte
	err  error
}

// FillMissing serves a definitively lost segment as zeros instead of failing
// the read (Spec §8.1). Only the caller knows which error means that, and
// only streaming may do it at all: fetch and the legacy export leave this
// off, so a gap makes them fail as before. maxRun caps how many consecutive
// segments may be filled before a run is treated as a broken stream rather
// than a glitch; maxRun <= 0 uses DefaultMaxRun.
func (w *Window) FillMissing(is func(error) bool, maxRun int) {
	if maxRun <= 0 {
		maxRun = DefaultMaxRun
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.isMissing, w.maxRun, w.missing = is, maxRun, map[int]bool{}
}

// NeverFill names segments that fail rather than being served as zeros even
// with FillMissing on: those whose content is parsed rather than played,
// where zeros would be taken for structure.
func (w *Window) NeverFill(is func(i int) bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.neverFill = is
}

// OnFill is told about each segment actually served as zeros. It is the only
// honest place to report a gap: a fetch that fails may be a prefetch, and a
// prefetch that misses serves nobody (docs/spike-readahead.md).
func (w *Window) OnFill(f func(i int)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onFill = f
}

// OnGiveUp is told about a lost segment that was not filled because its run
// is longer than maxRun (Spec §8.1): the read fails from here. Like OnFill
// it is only called for a segment a read asked for, never for a prefetch.
func (w *Window) OnGiveUp(f func(i int)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onGiveUp = f
}

// OnCount is called with the new counters every time one changes, while the
// window's lock is held: a holder that mirrors them into its own fields
// writes them under the same lock as the window does. f must not call back
// into the window.
func (w *Window) OnCount(f func(fetched, hits, filled int)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onCount = f
}

// counted reports the counters to onCount. Called with w.mu held.
func (w *Window) counted() {
	if w.onCount != nil {
		w.onCount(w.Fetched, w.Hits, w.Filled)
	}
}

// ReadAhead keeps depth segments beyond the one being read in flight, so a
// sequential reader waits on the network once rather than once per segment
// (Spec §8.6). depth <= 0 leaves it off, which is what fetch and the legacy
// export want: they read every segment anyway.
//
// The window is refilled on every access instead of advanced by one. A depth
// of one would otherwise never make the pipeline deeper than one segment,
// which measures the same as no read-ahead at all (docs/spike-readahead.md).
func (w *Window) ReadAhead(depth int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ahead = depth
	// The window must not evict itself: it needs room for the segments read
	// ahead plus the ones still being read.
	if n := 2 * depth; n > w.limit {
		w.limit = n
	}
}

// prefetch pulls the window behind i without blocking the caller. Only
// segments that are neither cached nor already on their way get a goroutine:
// a player reads one segment in a dozen small pieces, and each of them lands
// here again — starting the whole window every time would be a hundred
// goroutines for one segment, all of them finding it already there.
func (w *Window) prefetch(i int) {
	last := w.nSeg - 1
	w.mu.Lock()
	ops := map[int]*fetchOp{}
	for j := i + 1; j <= i+w.ahead && j <= last; j++ {
		if _, ok := w.cache[j]; ok {
			continue
		}
		if _, ok := w.inflight[j]; ok {
			continue
		}
		// Marked under the lock, before any goroutine runs: the next read
		// may arrive first and must see the window as already on its way.
		op := &fetchOp{done: make(chan struct{})}
		w.inflight[j] = op
		ops[j] = op
	}
	w.mu.Unlock()
	// A prefetch never prefetches in turn, so one read pulls in one window
	// rather than a chain. A failure is dropped: a guess that misses is not a
	// gap, and must not count towards the run of consecutive losses that
	// fill() tracks (Spec §8.1).
	for j, op := range ops {
		go w.run(j, op)
	}
}

// once fetches segment i, or joins the fetch already running for it, and
// caches the result. Sharing one fetch is what keeps a read from asking for
// a segment its own prefetch is still fetching.
func (w *Window) once(i int) ([]byte, error) {
	w.mu.Lock()
	if s, ok := w.cache[i]; ok {
		w.mu.Unlock()
		return s, nil
	}
	if op, running := w.inflight[i]; running {
		w.mu.Unlock()
		<-op.done
		return op.s, op.err
	}
	op := &fetchOp{done: make(chan struct{})}
	w.inflight[i] = op
	w.mu.Unlock()
	return w.run(i, op)
}

// run performs the fetch registered as op in w.inflight, then caches it.
// Fetched outside the lock: two ranges of the same film should be able to
// wait on the network at the same time. Leaving the in-flight set and
// entering the cache happen in one critical section: in between, a prefetch
// would find the segment in neither and fetch it a second time.
func (w *Window) run(i int, op *fetchOp) ([]byte, error) {
	op.s, op.err = w.fetch(i)

	w.mu.Lock()
	delete(w.inflight, i)
	if op.err == nil {
		w.store(i, op.s)
	}
	w.mu.Unlock()
	close(op.done)
	return op.s, op.err
}

// Get returns the i-th segment. The second result reports whether it was
// invented to fill a definitive loss (Spec §8.1) rather than fetched: the
// caller must not decrypt those zeros into keystream.
func (w *Window) Get(i int) ([]byte, bool, error) {
	w.mu.Lock()
	if s, ok := w.cache[i]; ok {
		w.Hits++
		w.counted()
		w.mu.Unlock()
		w.prefetch(i)
		return s, false, nil
	}
	w.mu.Unlock()

	s, err := w.once(i)
	if err != nil {
		zeros, filled, notify := w.fill(i, err)
		if notify != nil {
			notify(i) // outside the lock: the caller logs from here
		}
		if !filled {
			return nil, false, fmt.Errorf("%s: %w", i18n.Tf("segment %d", i), err)
		}
		return zeros, true, nil
	}

	w.prefetch(i)
	return s, false, nil
}

// store puts a fetched segment into the cache, evicting the oldest once the
// window is full. i is no longer missing: the newsserver came back, or a
// repair posted a later generation, and a stale entry would turn a later,
// unrelated single gap into a run long enough to abort (Spec §8.1).
// Called with w.mu held.
func (w *Window) store(i int, s []byte) {
	w.Fetched++
	w.counted()
	delete(w.missing, i)
	if _, ok := w.cache[i]; ok {
		return
	}
	if len(w.order) >= w.limit {
		delete(w.cache, w.order[0])
		w.order = w.order[1:]
	}
	w.cache[i] = s
	w.order = append(w.order, i)
}

// fill decides whether segment i may be served as zeros. A run of
// consecutive gaps is a broken stream, not a glitch, so beyond maxRun the
// read fails after all. The invented ciphertext never enters the cache:
// source's own negative cache already makes a second attempt cheap, and
// once cached a filled segment would be indistinguishable from real data.
// Because it is never cached, an overlapping caller (mount's fixed-size
// read windows, for one) revisits it — recording i in missing rather than
// counting calls means that revisit yields the same run instead of
// resetting it. The run is counted on both sides of i: a caller need not
// visit a lost stretch left to right — parallel readers, kernel readahead,
// or a player seeking backwards may close the gap from the high end, and
// that visit must see the same run the low end would have.
//
// A NeverFill segment is still recorded as missing, since it is lost and
// belongs to its neighbours' run, but it fails without a callback: it is
// not a gap in the picture, it is a stream that cannot be read.
//
// The third result is the OnFill or OnGiveUp callback, handed back rather
// than called here so the caller can run it without holding the lock.
func (w *Window) fill(i int, err error) ([]byte, bool, func(int)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.isMissing == nil || !w.isMissing(err) {
		return nil, false, nil
	}
	w.missing[i] = true
	if w.neverFill != nil && w.neverFill(i) {
		return nil, false, nil
	}
	run := 1
	for j := i - 1; w.missing[j]; j-- {
		run++
	}
	for j := i + 1; w.missing[j]; j++ {
		run++
	}
	if run > w.maxRun {
		return nil, false, w.onGiveUp
	}
	w.Filled++
	w.counted()
	return make([]byte, w.SegLen(i)), true, w.onFill
}

// SegLen is blockLen for every segment but the last one, which is lastLen.
// An index outside the stream yields 0, so a caller that miscounts gets a
// short read rather than a panic out of make([]byte, negative).
func (w *Window) SegLen(i int) int {
	if i < 0 || i >= w.nSeg {
		return 0
	}
	if i == w.nSeg-1 {
		return w.lastLen
	}
	return w.blockLen
}
