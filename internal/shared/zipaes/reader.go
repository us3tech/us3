package zipaes

import (
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// Layout is everything about the ZIP stream that follows from the token
// alone: header, trailer, and every size. None of it needs network access.
type Layout struct {
	FileSize int64
	Ext      string

	salt   []byte
	aesKey []byte
	macKey []byte
	verify []byte
}

func NewLayout(password string, salt []byte, fileSize int64, ext string) (*Layout, error) {
	if len(salt) != SaltLen {
		return nil, errors.New(i18n.Tf("salt is %d bytes, not %d", len(salt), SaltLen))
	}
	if len(ext) != 3 {
		return nil, errors.New(i18n.Tf("extension %q is not three characters", ext))
	}
	aesKey, macKey, verify := DeriveKeys(password, salt)
	return &Layout{FileSize: fileSize, Ext: ext, salt: salt,
		aesKey: aesKey, macKey: macKey, verify: verify}, nil
}

func (l *Layout) ZipSize() int64   { return ZipSize(l.FileSize) }
func (l *Layout) fileName() string { return "stream." + l.Ext }

// Header depends only on file size, extension, and salt, so it is always
// derivable locally — even if segment 0 is lost.
func (l *Layout) Header() []byte {
	z := &Writer{fileName: l.fileName(), fileSize: l.FileSize}
	out := make([]byte, 0, DataStart)
	out = append(out, z.localHeader()...)
	out = append(out, l.salt...)
	return append(out, l.verify...)
}

// Trailer is fully derivable too — except the 10-byte HMAC before it, which
// depends on the entire ciphertext and can only be computed once everything
// has been read.
func (l *Layout) Trailer() []byte {
	z := &Writer{fileName: l.fileName(), fileSize: l.FileSize}
	cdOffset := int64(DataStart) + l.FileSize + MacLen
	out := make([]byte, 0, CentralDirLen+Zip64EOCDLen+Zip64LocLen+EOCDLen)
	out = append(out, z.centralDirectory()...)
	out = append(out, z.zip64EOCD(cdOffset, CentralDirLen)...)
	out = append(out, z.zip64Locator(cdOffset+CentralDirLen)...)
	return append(out, z.eocd()...)
}

// FetchFunc returns the i-th segment of the ZIP stream — in production an
// NNTP fetch using the message ID derived from the token.
type FetchFunc func(i int) ([]byte, error)

// Reader delivers video (plaintext) bytes for arbitrary ranges, fetching
// only the segments it actually needs.
//
// It satisfies io.ReaderAt and can therefore be handed unchanged to
// io.NewSectionReader and from there to http.ServeContent — range requests
// included.
type Reader struct {
	l        *Layout
	blockLen int
	fetch    FetchFunc

	mu       sync.Mutex // guards cache, order, Fetched, Hits and the fill state below
	cache    map[int][]byte
	order    []int // insertion order, for eviction
	limit    int
	inflight map[int]*fetchOp

	Fetched int // how many segments were actually fetched
	Hits    int // how often the cache was enough

	isMissing func(error) bool // recognizes a definitive loss; nil disables filling
	maxRun    int              // longest run of consecutive gaps still filled
	missing   map[int]bool     // every index found definitively lost so far
	Filled    int              // how often a segment was served as zeros
	onFill    func(i int)      // told about a gap that was actually served
	onGiveUp  func(i int)      // told about a loss in a run too long to fill

	ahead int // segments to keep in flight beyond the one being read
}

func NewReader(l *Layout, blockLen int, fetch FetchFunc) *Reader {
	return &Reader{l: l, blockLen: blockLen, fetch: fetch,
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

// DefaultMaxRun is what Spec §8.1 recommends: beyond four consecutive gaps a
// stream is broken rather than glitchy, and the read fails instead of filling.
const DefaultMaxRun = 4

// FillMissing serves a definitively lost segment as zeros instead of failing
// the read (Spec §8.1). Only the caller knows which error means that, and
// only streaming may do it at all: fetch and the legacy export leave this
// off, so a gap makes them fail as before. maxRun caps how many consecutive
// segments may be filled before a run is treated as a broken stream rather
// than a glitch; maxRun <= 0 uses DefaultMaxRun.
func (r *Reader) FillMissing(is func(error) bool, maxRun int) {
	if maxRun <= 0 {
		maxRun = DefaultMaxRun
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.isMissing, r.maxRun, r.missing = is, maxRun, map[int]bool{}
}

// OnFill is told about each segment actually served as zeros. It is the only
// honest place to report a gap: a fetch that fails may be a prefetch, and a
// prefetch that misses serves nobody (docs/spike-readahead.md).
func (r *Reader) OnFill(f func(i int)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onFill = f
}

// OnGiveUp is told about a lost segment that was not filled because its run
// is longer than maxRun (Spec §8.1): the read fails from here. Like OnFill
// it is only called for a segment a read asked for, never for a prefetch.
func (r *Reader) OnGiveUp(f func(i int)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onGiveUp = f
}

// ReadAhead keeps depth segments beyond the one being read in flight, so a
// sequential reader waits on the network once rather than once per segment
// (Spec §8.6). depth <= 0 leaves it off, which is what fetch and the legacy
// export want: they read every segment anyway.
//
// The window is refilled on every access instead of advanced by one. A depth
// of one would otherwise never make the pipeline deeper than one segment,
// which measures the same as no read-ahead at all (docs/spike-readahead.md).
func (r *Reader) ReadAhead(depth int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ahead = depth
	// The window must not evict itself: it needs room for the segments read
	// ahead plus the ones still being read.
	if n := 2 * depth; n > r.limit {
		r.limit = n
	}
}

// prefetch pulls the window behind i without blocking the caller. Only
// segments that are neither cached nor already on their way get a goroutine:
// a player reads one segment in a dozen small pieces, and each of them lands
// here again — starting the whole window every time would be a hundred
// goroutines for one segment, all of them finding it already there.
func (r *Reader) prefetch(i int) {
	last := r.NSeg() - 1
	r.mu.Lock()
	ops := map[int]*fetchOp{}
	for j := i + 1; j <= i+r.ahead && j <= last; j++ {
		if _, ok := r.cache[j]; ok {
			continue
		}
		if _, ok := r.inflight[j]; ok {
			continue
		}
		// Marked under the lock, before any goroutine runs: the next read
		// may arrive first and must see the window as already on its way.
		op := &fetchOp{done: make(chan struct{})}
		r.inflight[j] = op
		ops[j] = op
	}
	r.mu.Unlock()
	// A prefetch never prefetches in turn, so one read pulls in one window
	// rather than a chain. A failure is dropped: a guess that misses is not a
	// gap, and must not count towards the run of consecutive losses that
	// fill() tracks (Spec §8.1).
	for j, op := range ops {
		go r.run(j, op)
	}
}

// once fetches segment i, or joins the fetch already running for it, and
// caches the result. Sharing one fetch is what keeps a read from asking for
// a segment its own prefetch is still fetching.
func (r *Reader) once(i int) ([]byte, error) {
	r.mu.Lock()
	if s, ok := r.cache[i]; ok {
		r.mu.Unlock()
		return s, nil
	}
	if op, running := r.inflight[i]; running {
		r.mu.Unlock()
		<-op.done
		return op.s, op.err
	}
	op := &fetchOp{done: make(chan struct{})}
	r.inflight[i] = op
	r.mu.Unlock()
	return r.run(i, op)
}

// run performs the fetch registered as op in r.inflight, then caches it.
// Fetched outside the lock: two ranges of the same film should be able to
// wait on the network at the same time.
func (r *Reader) run(i int, op *fetchOp) ([]byte, error) {
	op.s, op.err = r.fetch(i)

	r.mu.Lock()
	delete(r.inflight, i)
	r.mu.Unlock()
	close(op.done)

	if op.err == nil {
		r.store(i, op.s)
	}
	return op.s, op.err
}

// Spec §4.3.
func (r *Reader) NSeg() int {
	bl := int64(r.blockLen)
	return int((r.l.ZipSize() + bl - 1) / bl)
}

// Size is the length of the video, not of the ZIP stream.
func (r *Reader) Size() int64 { return r.l.FileSize }

// segment returns the i-th segment's ciphertext. The second result reports
// whether it was invented to fill a definitive loss (Spec §8.1) rather than
// fetched.
func (r *Reader) segment(i int) ([]byte, bool, error) {
	r.mu.Lock()
	if s, ok := r.cache[i]; ok {
		r.Hits++
		r.mu.Unlock()
		r.prefetch(i)
		return s, false, nil
	}
	r.mu.Unlock()

	s, err := r.once(i)
	if err != nil {
		zeros, filled, notify := r.fill(i, err)
		if notify != nil {
			notify(i) // outside the lock: the caller logs from here
		}
		if !filled {
			return nil, false, fmt.Errorf("%s: %w", i18n.Tf("segment %d", i), err)
		}
		return zeros, true, nil
	}

	r.prefetch(i)
	return s, false, nil
}

// store puts a fetched segment into the cache, evicting the oldest once the
// window is full. i is no longer missing: the newsserver came back, or a
// repair posted a later generation, and a stale entry would turn a later,
// unrelated single gap into a run long enough to abort (Spec §8.1).
func (r *Reader) store(i int, s []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Fetched++
	delete(r.missing, i)
	if _, ok := r.cache[i]; ok {
		return
	}
	if len(r.order) >= r.limit {
		delete(r.cache, r.order[0])
		r.order = r.order[1:]
	}
	r.cache[i] = s
	r.order = append(r.order, i)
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
// The third result is the OnFill or OnGiveUp callback, handed back rather
// than called here so the caller can run it without holding the lock.
func (r *Reader) fill(i int, err error) ([]byte, bool, func(int)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.isMissing == nil || !r.isMissing(err) {
		return nil, false, nil
	}
	r.missing[i] = true
	run := 1
	for j := i - 1; r.missing[j]; j-- {
		run++
	}
	for j := i + 1; r.missing[j]; j++ {
		run++
	}
	if run > r.maxRun {
		return nil, false, r.onGiveUp
	}
	r.Filled++
	return make([]byte, r.segLen(i)), true, r.onFill
}

// segLen is blockLen for every segment but the last one, which is shorter.
// An index outside the stream yields 0, so a caller that miscounts gets a
// short read rather than a panic out of make([]byte, negative).
func (r *Reader) segLen(i int) int {
	if i < 0 || i >= r.NSeg() {
		return 0
	}
	if rest := r.l.ZipSize() - int64(i)*int64(r.blockLen); rest < int64(r.blockLen) {
		return int(rest)
	}
	return r.blockLen
}

// ReadAt fills p with video bytes starting at the plaintext offset off.
//
// The path follows Spec §8: plaintext offset -> ZIP offset (+89) -> segment
// indices -> fetch only those articles -> concatenate the ciphertext ->
// decrypt from the absolute ciphertext offset.
func (r *Reader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New(i18n.Tf("negative offset %d", off))
	}
	if off >= r.l.FileSize {
		return 0, io.EOF
	}
	// Reading past the end of the file is truncated and reported as EOF.
	want := int64(len(p))
	eof := false
	if off+want > r.l.FileSize {
		want = r.l.FileSize - off
		eof = true
	}

	zipFrom := int64(DataStart) + off
	zipTo := zipFrom + want // exclusive
	first := int(zipFrom / int64(r.blockLen))
	last := int((zipTo - 1) / int64(r.blockLen))

	filled := int64(0)
	// Destination ranges in p that came from a filled (invented) segment,
	// in copy order. XORKeyStreamAt below decrypts p as one ciphertext
	// buffer, which would turn these zero bytes into raw CTR keystream —
	// they are zeroed again, in plaintext, only once that is done.
	var zeroed [][2]int64
	for i := first; i <= last && filled < want; i++ {
		seg, wasFilled, err := r.segment(i)
		if err != nil {
			// No bytes alongside an error before XORKeyStreamAt: what p
			// holds so far is raw ciphertext, and io.SectionReader passes
			// a positive n on to http.ServeContent, which writes it.
			return 0, err
		}
		segStart := int64(i) * int64(r.blockLen)

		// The slice of this segment that falls within the range.
		from := int64(0)
		if zipFrom > segStart {
			from = zipFrom - segStart
		}
		to := int64(len(seg))
		if zipTo-segStart < to {
			to = zipTo - segStart
		}
		if from >= to {
			continue
		}
		if int(to) > len(seg) {
			return 0, errors.New(i18n.Tf("segment %d is %d bytes short", i, int(to)-len(seg)))
		}
		start := filled
		filled += int64(copy(p[filled:want], seg[from:to]))
		if wasFilled {
			zeroed = append(zeroed, [2]int64{start, filled})
		}
	}
	if filled < want {
		return 0, errors.New(i18n.Tf("only got %d of %d bytes", filled, want))
	}

	// The CTR counter follows from the absolute ciphertext offset, which is
	// also the plaintext offset — which is why any range can be read on its
	// own.
	if err := XORKeyStreamAt(r.l.aesKey, off, p[:want]); err != nil {
		return 0, err
	}
	for _, z := range zeroed {
		clear(p[z[0]:z[1]])
	}
	if eof {
		return int(want), io.EOF
	}
	return int(want), nil
}

func (r *Reader) SectionReader() *io.SectionReader {
	return io.NewSectionReader(r, 0, r.l.FileSize)
}

// AESKey exposes the derived key so a caller can decrypt on its own — e.g.
// when checking a stream assembled by someone else.
func (l *Layout) AESKey() []byte { return l.aesKey }
