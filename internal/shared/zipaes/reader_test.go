package zipaes

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"testing"
	"time"
)

// segmentsOf splits a finished stream the way it would lie in articles.
func segmentsOf(z []byte, blockLen int) [][]byte {
	var out [][]byte
	for off := 0; off < len(z); off += blockLen {
		end := min(off+blockLen, len(z))
		s := make([]byte, end-off)
		copy(s, z[off:end])
		out = append(out, s)
	}
	return out
}

func newTestReader(t testing.TB, plain []byte, blockLen int) (*Reader, [][]byte) {
	t.Helper()
	z := build(t, plain, "mkv")
	segs := segmentsOf(z, blockLen)
	l, err := NewLayout(testPassword, testSalt, int64(len(plain)), "mkv")
	if err != nil {
		t.Fatal(err)
	}
	return NewReader(l, blockLen, func(i int) ([]byte, error) {
		if i < 0 || i >= len(segs) {
			return nil, fmt.Errorf("segment %d does not exist", i)
		}
		return segs[i], nil
	}), segs
}

// The actual question: request an arbitrary slice, get the right bytes.
func TestReadAtArbitraryRanges(t *testing.T) {
	const (
		n        = 3_000_000
		blockLen = 384_000
	)
	plain := deterministic(n, 31)
	r, segs := newTestReader(t, plain, blockLen)

	cases := []struct{ off, length int }{
		{0, 1}, {0, 16}, {1, 15}, {88, 3}, {89, 3},
		{blockLen - 89, 2},     // exactly on the first segment boundary
		{blockLen - 100, 1000}, // across the boundary
		{1_234_567, 654_321},   // spanning several segments
		{n - 1, 1},             // last byte
		{n - 50_000, 50_000},   // tail
		{0, n},                 // everything at once
	}
	for _, c := range cases {
		buf := make([]byte, c.length)
		got, err := r.ReadAt(buf, int64(c.off))
		if err != nil && err != io.EOF {
			t.Fatalf("ReadAt(%d, +%d): %v", c.off, c.length, err)
		}
		if got != c.length {
			t.Errorf("ReadAt(%d, +%d): %d bytes", c.off, c.length, got)
			continue
		}
		if !bytes.Equal(buf, plain[c.off:c.off+c.length]) {
			t.Errorf("ReadAt(%d, +%d): wrong bytes", c.off, c.length)
		}
	}
	t.Logf("%d ranges read, %d segments fetched, %d cache hits (of %d)",
		len(cases), r.Fetched, r.Hits, len(segs))
}

// Random ranges, so no cherry-picked selection flatters the test.
func TestReadAtRandom(t *testing.T) {
	const (
		n        = 500_000
		blockLen = 65_536
	)
	plain := deterministic(n, 32)
	r, _ := newTestReader(t, plain, blockLen)

	rng := rand.New(rand.NewSource(4711))
	for i := 0; i < 400; i++ {
		off := rng.Intn(n)
		length := 1 + rng.Intn(min(200_000, n-off))
		buf := make([]byte, length)
		if _, err := r.ReadAt(buf, int64(off)); err != nil && err != io.EOF {
			t.Fatalf("ReadAt(%d, +%d): %v", off, length, err)
		}
		if !bytes.Equal(buf, plain[off:off+length]) {
			t.Fatalf("ReadAt(%d, +%d): wrong bytes", off, length)
		}
	}
	t.Logf("400 random ranges correct, %d segments fetched, %d hits", r.Fetched, r.Hits)
}

// Only the segments a range actually touches may be fetched — otherwise the
// streaming promise would be worthless.
func TestOnlyNecessarySegments(t *testing.T) {
	const (
		n        = 10_000_000
		blockLen = 384_000
	)
	plain := deterministic(n, 33)
	r, segs := newTestReader(t, plain, blockLen)

	// A byte far into the video.
	buf := make([]byte, 1)
	if _, err := r.ReadAt(buf, int64(n-1)); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if r.Fetched != 1 {
		t.Errorf("%d segments fetched for a single byte, want 1", r.Fetched)
	}
	if buf[0] != plain[n-1] {
		t.Error("wrong byte")
	}
	t.Logf("last video byte: %d of %d segments fetched", r.Fetched, len(segs))

	// The same range again — now the cache must kick in.
	before := r.Fetched
	if _, err := r.ReadAt(buf, int64(n-1)); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if r.Fetched != before {
		t.Errorf("second access fetched again (%d -> %d)", before, r.Fetched)
	}
}

// Claim: header and trailer are derivable from the token — the reader could
// generate them instead of fetching them from Usenet.
func TestHeaderAndTrailerAreDerivable(t *testing.T) {
	const n = 250_000
	plain := deterministic(n, 34)
	z := build(t, plain, "mkv")

	l, err := NewLayout(testPassword, testSalt, int64(n), "mkv")
	if err != nil {
		t.Fatal(err)
	}

	head := l.Header()
	if len(head) != DataStart {
		t.Fatalf("header is %d bytes, not %d", len(head), DataStart)
	}
	if !bytes.Equal(head, z[:DataStart]) {
		t.Error("derived header differs from the stream")
	}

	tail := l.Trailer()
	wantLen := CentralDirLen + Zip64EOCDLen + Zip64LocLen + EOCDLen
	if len(tail) != wantLen {
		t.Fatalf("trailer is %d bytes, not %d", len(tail), wantLen)
	}
	if !bytes.Equal(tail, z[len(z)-wantLen:]) {
		t.Error("derived trailer differs from the stream")
	}

	// What remains is exactly the HMAC — the only part that needs the whole
	// ciphertext.
	rest := len(z) - DataStart - n - wantLen
	if rest != MacLen {
		t.Errorf("non-derivable remainder is %d bytes, want %d", rest, MacLen)
	}
	t.Logf("of %d overhead bytes, %d are derivable, only the %d HMAC bytes are not",
		Overhead, Overhead-MacLen, MacLen)
}

// The practical payoff of derivability: if segment 0 is lost, its header
// can be replaced locally; only the ciphertext part needs to be sourced.
func TestSegmentZeroReconstructible(t *testing.T) {
	const (
		n        = 400_000
		blockLen = 65_536
	)
	plain := deterministic(n, 35)
	z := build(t, plain, "mkv")
	l, err := NewLayout(testPassword, testSalt, int64(n), "mkv")
	if err != nil {
		t.Fatal(err)
	}

	// Segment 0 = 89 bytes header + ciphertext. We generate the header
	// ourselves and take the ciphertext part from the stream (in production:
	// from PAR2).
	rebuilt := append(l.Header(), z[DataStart:blockLen]...)
	if !bytes.Equal(rebuilt, z[:blockLen]) {
		t.Fatal("reconstructed segment 0 differs")
	}
	t.Logf("segment 0 (%d bytes) reconstructed: %d bytes from the token, %d from the data",
		blockLen, DataStart, blockLen-DataStart)
}

// The reader fits http.ServeContent without any adapter — range requests,
// as a video player issues them, are served correctly.
func TestOverHTTPRange(t *testing.T) {
	const (
		n        = 2_000_000
		blockLen = 384_000
	)
	plain := deterministic(n, 36)
	r, _ := newTestReader(t, plain, blockLen)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.ServeContent(w, req, "stream.mkv", zeroTime, r.SectionReader())
	}))
	defer srv.Close()

	for _, c := range []struct{ from, to int }{
		{0, 99}, {1_000_000, 1_500_000}, {n - 10, n - 1},
	} {
		req, _ := http.NewRequest("GET", srv.URL, nil)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", c.from, c.to))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != http.StatusPartialContent {
			t.Errorf("range %d-%d: status %d, want 206", c.from, c.to, resp.StatusCode)
		}
		if want := plain[c.from : c.to+1]; !bytes.Equal(body, want) {
			t.Errorf("range %d-%d: %d bytes, content differs", c.from, c.to, len(body))
			continue
		}
		t.Logf("range %d-%d -> 206, %d bytes correct (%s)",
			c.from, c.to, len(body), resp.Header.Get("Content-Range"))
	}
}

// Reading past the end must yield io.EOF, or the io.ReaderAt contract
// breaks and http.ServeContent chokes.
func TestReadAtBoundaries(t *testing.T) {
	const n = 1000
	plain := deterministic(n, 37)
	r, _ := newTestReader(t, plain, 4096)

	buf := make([]byte, 100)
	got, err := r.ReadAt(buf, int64(n-10))
	if got != 10 || err != io.EOF {
		t.Errorf("at the end: %d bytes, err=%v; want 10 and io.EOF", got, err)
	}
	if !bytes.Equal(buf[:10], plain[n-10:]) {
		t.Error("last bytes wrong")
	}
	if _, err := r.ReadAt(buf, int64(n)); err != io.EOF {
		t.Errorf("past the end: err=%v, want io.EOF", err)
	}
}

// lostErr stands in for source.ErrMissing without importing source, which
// zipaes must not depend on.
type lostErr struct{}

func (lostErr) Error() string { return "lost" }

// transportErr stands in for an ordinary fetch failure that is not a
// definitive loss — a server hiccup, not a gap to fill.
type transportErr struct{}

func (transportErr) Error() string { return "connection reset" }

// newTestReaderMissing builds the same fixture as newTestReader, but the
// FetchFunc reports segment `missing` (or the last segment, if negative) as
// lost. want is the expected plaintext with that segment's range zeroed —
// built by overwriting the range directly, never by re-running the
// computation the reader itself performs.
func newTestReaderMissing(t testing.TB, plain []byte, blockLen int, missing int) (*Reader, []byte) {
	t.Helper()
	z := build(t, plain, "mkv")
	segs := segmentsOf(z, blockLen)
	if missing < 0 {
		missing = len(segs) - 1
	}
	l, err := NewLayout(testPassword, testSalt, int64(len(plain)), "mkv")
	if err != nil {
		t.Fatal(err)
	}
	r := NewReader(l, blockLen, func(i int) ([]byte, error) {
		if i < 0 || i >= len(segs) {
			return nil, fmt.Errorf("segment %d does not exist", i)
		}
		if i == missing {
			return nil, lostErr{}
		}
		return segs[i], nil
	})

	want := append([]byte(nil), plain...)
	segStart := int64(missing) * int64(blockLen)
	segEnd := segStart + int64(len(segs[missing]))
	from := max(segStart-DataStart, 0)
	to := min(segEnd-DataStart, int64(len(plain)))
	for i := from; i < to; i++ {
		want[i] = 0
	}
	return r, want
}

func isLost(err error) bool { _, ok := err.(lostErr); return ok }

func TestMissingSegmentIsFilledWithZeros(t *testing.T) {
	const (
		n        = 2_000_000
		blockLen = 128_000
	)
	plain := deterministic(n, 7)
	r, want := newTestReaderMissing(t, plain, blockLen, 3) // segment 3 is gone
	r.FillMissing(isLost, 4)

	got := make([]byte, n)
	if _, err := r.ReadAt(got, 0); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("filled read differs from the expected plaintext with a zeroed segment")
	}
	if r.Filled != 1 {
		t.Errorf("Filled = %d, want 1", r.Filled)
	}
}

// Without FillMissing nothing is filled — that is what keeps fetch and the
// legacy export honest (Spec §8.1).
func TestWithoutFillMissingTheReadFails(t *testing.T) {
	const (
		n        = 2_000_000
		blockLen = 128_000
	)
	plain := deterministic(n, 7)
	r, _ := newTestReaderMissing(t, plain, blockLen, 3)

	got := make([]byte, n)
	if _, err := r.ReadAt(got, 0); err == nil {
		t.Fatal("expected an error, since FillMissing was never called")
	}
	if r.Filled != 0 {
		t.Errorf("Filled = %d, want 0", r.Filled)
	}
}

// A transport error is not a loss: the predicate says no, the read fails.
func TestOnlyTheFlaggedErrorIsFilled(t *testing.T) {
	const (
		n        = 2_000_000
		blockLen = 128_000
	)
	plain := deterministic(n, 7)
	z := build(t, plain, "mkv")
	segs := segmentsOf(z, blockLen)
	l, err := NewLayout(testPassword, testSalt, int64(n), "mkv")
	if err != nil {
		t.Fatal(err)
	}
	r := NewReader(l, blockLen, func(i int) ([]byte, error) {
		if i == 3 {
			return nil, transportErr{}
		}
		return segs[i], nil
	})
	r.FillMissing(isLost, 4)

	got := make([]byte, n)
	if _, err := r.ReadAt(got, 0); err == nil {
		t.Fatal("expected an error for a fetch failure the predicate does not recognize")
	}
	if r.Filled != 0 {
		t.Errorf("Filled = %d, want 0", r.Filled)
	}
}

// Spec §8.1: more than maxRun consecutive segments is a broken film, not a
// glitch.
func TestTooManyConsecutiveGapsFail(t *testing.T) {
	const (
		n        = 2_000_000
		blockLen = 128_000
		maxRun   = 4
	)
	plain := deterministic(n, 7)
	z := build(t, plain, "mkv")
	segs := segmentsOf(z, blockLen)
	l, err := NewLayout(testPassword, testSalt, int64(n), "mkv")
	if err != nil {
		t.Fatal(err)
	}
	lost := map[int]bool{3: true, 4: true, 5: true, 6: true, 7: true} // one more than maxRun
	r := NewReader(l, blockLen, func(i int) ([]byte, error) {
		if lost[i] {
			return nil, lostErr{}
		}
		return segs[i], nil
	})
	r.FillMissing(isLost, maxRun)

	got := make([]byte, n)
	if _, err := r.ReadAt(got, 0); err == nil {
		t.Fatal("expected an error for a run longer than maxRun")
	}
	if r.Filled != maxRun {
		t.Errorf("Filled = %d, want %d (the read must fail right after the limit)", r.Filled, maxRun)
	}
}

// Spec §8.1 through a windowed caller (mount, §8.2): a filled segment is
// never cached, so a caller reading in fixed-size windows revisits the
// segment straddling two windows. That revisit must not reset the run —
// five consecutive losses must still fail even though no single ReadAt
// call ever sees all five in one pass.
func TestOverlappingReadsStillCountTheRun(t *testing.T) {
	const (
		n        = 1_000_000
		blockLen = 128 * 1024 // matches the FUSE kernel's fixed max_read
	)
	plain := deterministic(n, 7)
	z := build(t, plain, "mkv")
	segs := segmentsOf(z, blockLen)
	l, err := NewLayout(testPassword, testSalt, int64(n), "mkv")
	if err != nil {
		t.Fatal(err)
	}
	lost := map[int]bool{2: true, 3: true, 4: true, 5: true, 6: true} // one more than DefaultMaxRun
	r := NewReader(l, blockLen, func(i int) ([]byte, error) {
		if lost[i] {
			return nil, lostErr{}
		}
		return segs[i], nil
	})
	r.FillMissing(isLost, DefaultMaxRun)

	var lastErr error
	buf := make([]byte, blockLen)
	for off := int64(0); off < n; off += blockLen {
		want := buf
		if off+blockLen > n {
			want = buf[:n-off]
		}
		if _, err := r.ReadAt(want, off); err != nil && err != io.EOF {
			lastErr = err
		}
	}
	if lastErr == nil {
		t.Fatal("five consecutive losses across overlapping windows must fail, got no error")
	}
}

// Same gap as above, but discovered from the high end: a parallel reader,
// async kernel readahead, or a player seeking backwards may close a run at
// its top rather than its bottom. The run must still be seen in full,
// whichever end completes it.
func TestBackwardReadsStillCountTheRun(t *testing.T) {
	const (
		n        = 1_000_000
		blockLen = 128 * 1024 // matches the FUSE kernel's fixed max_read
	)
	plain := deterministic(n, 7)
	z := build(t, plain, "mkv")
	segs := segmentsOf(z, blockLen)
	l, err := NewLayout(testPassword, testSalt, int64(n), "mkv")
	if err != nil {
		t.Fatal(err)
	}
	lost := map[int]bool{2: true, 3: true, 4: true, 5: true, 6: true} // one more than DefaultMaxRun
	r := NewReader(l, blockLen, func(i int) ([]byte, error) {
		if lost[i] {
			return nil, lostErr{}
		}
		return segs[i], nil
	})
	r.FillMissing(isLost, DefaultMaxRun)

	var offsets []int64
	for off := int64(0); off < n; off += blockLen {
		offsets = append(offsets, off)
	}

	var lastErr error
	buf := make([]byte, blockLen)
	for i := len(offsets) - 1; i >= 0; i-- {
		off := offsets[i]
		want := buf
		if off+blockLen > n {
			want = buf[:n-off]
		}
		if _, err := r.ReadAt(want, off); err != nil && err != io.EOF {
			lastErr = err
		}
	}
	if lastErr == nil {
		t.Fatal("five consecutive losses read from the end of the file backwards must fail, got no error")
	}
}

// A segment that was lost and later becomes available again (the
// newsserver came back, or a repair posted a later generation) must stop
// counting towards a run: shelf keeps readers per token and shares them
// across dav and mount, so a stale record would turn a later, unrelated
// single gap into an abort.
func TestARecoveredSegmentForgetsItsLoss(t *testing.T) {
	const (
		n        = 2_000_000
		blockLen = 128_000
		maxRun   = 4
	)
	plain := deterministic(n, 7)
	z := build(t, plain, "mkv")
	segs := segmentsOf(z, blockLen)
	l, err := NewLayout(testPassword, testSalt, int64(n), "mkv")
	if err != nil {
		t.Fatal(err)
	}
	lost := map[int]bool{2: true, 3: true, 4: true, 5: true} // exactly maxRun
	r := NewReader(l, blockLen, func(i int) ([]byte, error) {
		if lost[i] {
			return nil, lostErr{}
		}
		return segs[i], nil
	})
	r.FillMissing(isLost, maxRun)

	// Segment 6 must stay untouched (and so uncached) until the third read:
	// a cache hit would answer it from the earlier, successful fetch and
	// never re-run the predicate, which would make this test pass for the
	// wrong reason. before covers exactly segments 0..5.
	before := 6*blockLen - DataStart
	got := make([]byte, n)
	if _, err := r.ReadAt(got[:before], 0); err != nil && err != io.EOF {
		t.Fatalf("first read: expected filling, got %v", err)
	}

	// The newsserver has segment 3 again.
	delete(lost, 3)
	if _, err := r.ReadAt(got[:before], 0); err != nil && err != io.EOF {
		t.Fatalf("recovery read: expected success, got %v", err)
	}

	// One more, unrelated loss must be judged on its own, not stacked onto
	// the stale record of segment 3. The full read reaches segment 6 for
	// the first time.
	lost[6] = true
	if _, err := r.ReadAt(got, 0); err != nil && err != io.EOF {
		t.Fatalf("a stale loss record made an unrelated single gap abort: %v", err)
	}
}

// The last segment is shorter than blockLen; filling it must not invent
// bytes beyond the end of the ZIP stream.
func TestTheLastSegmentIsFilledToItsRealLength(t *testing.T) {
	const (
		n        = 2_000_000
		blockLen = 384_000
	)
	plain := deterministic(n, 7)
	r, want := newTestReaderMissing(t, plain, blockLen, -1) // -1: the last segment
	r.FillMissing(isLost, 4)

	got := make([]byte, n)
	if _, err := r.ReadAt(got, 0); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("filled read differs from the expected plaintext with the last segment zeroed")
	}
	if r.Filled != 1 {
		t.Errorf("Filled = %d, want 1", r.Filled)
	}
}

// zeroTime keeps the HTTP response free of variable timestamps.
var zeroTime time.Time

// http.ServeContent calls ReadAt from as many goroutines as there are
// requests; two players on one file are enough to get here.
func TestConcurrentReadsAreSafe(t *testing.T) {
	const (
		n        = 2_000_000
		blockLen = 128_000
	)
	plain := deterministic(n, 41)
	r, _ := newTestReader(t, plain, blockLen)

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewSource(int64(g)))
			for range 50 {
				off := rng.Intn(n)
				length := 1 + rng.Intn(min(300_000, n-off))
				buf := make([]byte, length)
				if _, err := r.ReadAt(buf, int64(off)); err != nil && err != io.EOF {
					errs <- err
					return
				}
				if !bytes.Equal(buf, plain[off:off+length]) {
					errs <- fmt.Errorf("range %d+%d differs", off, length)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// Spec §8.6: reading one segment pulls the following ones in behind it.
func TestReadAheadFetchesTheFollowingSegments(t *testing.T) {
	const (
		n        = 3_000_000
		blockLen = 384_000
		depth    = 4
	)
	plain := deterministic(n, 31)
	z := build(t, plain, "mkv")
	segs := segmentsOf(z, blockLen)
	l, err := NewLayout(testPassword, testSalt, int64(len(plain)), "mkv")
	if err != nil {
		t.Fatal(err)
	}

	fetched := make(chan int, len(segs))
	r := NewReader(l, blockLen, func(i int) ([]byte, error) {
		if i < 0 || i >= len(segs) {
			return nil, fmt.Errorf("segment %d does not exist", i)
		}
		fetched <- i
		return segs[i], nil
	})
	r.ReadAhead(depth)

	if _, err := r.ReadAt(make([]byte, 1), 0); err != nil {
		t.Fatal(err)
	}

	got := map[int]bool{}
	deadline := time.After(2 * time.Second)
	for len(got) < depth+1 {
		select {
		case i := <-fetched:
			got[i] = true
		case <-deadline:
			t.Fatalf("fetched %d segments, want %d", len(got), depth+1)
		}
	}
	for i := 0; i <= depth; i++ {
		if !got[i] {
			t.Errorf("segment %d was never fetched", i)
		}
	}
}

// A read that arrives while its own prefetch is still running must wait for
// it, not ask for the same segment a second time.
func TestReadAheadFetchesEachSegmentOnce(t *testing.T) {
	const (
		n        = 3_000_000
		blockLen = 384_000
	)
	plain := deterministic(n, 31)
	z := build(t, plain, "mkv")
	segs := segmentsOf(z, blockLen)
	l, err := NewLayout(testPassword, testSalt, int64(len(plain)), "mkv")
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	count := map[int]int{}
	r := NewReader(l, blockLen, func(i int) ([]byte, error) {
		if i < 0 || i >= len(segs) {
			return nil, fmt.Errorf("segment %d does not exist", i)
		}
		mu.Lock()
		count[i]++
		mu.Unlock()
		time.Sleep(5 * time.Millisecond) // long enough for the race to happen
		return segs[i], nil
	})
	r.ReadAhead(4)

	// Straddle the first segment boundary: segment 1 is wanted immediately
	// after its prefetch was started.
	off := int64(blockLen - DataStart - 100)
	if _, err := r.ReadAt(make([]byte, 200), off); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	for i, c := range count {
		if c > 1 {
			t.Errorf("segment %d fetched %d times, want 1", i, c)
		}
	}
}

// Spec §8.1: a prefetch that misses is a wrong guess, not a gap. Nobody
// asked for those bytes, so nothing may be filled and the run of consecutive
// losses must stay untouched — otherwise a stretch nobody has reached yet
// would decide that the film is broken.
func TestFailedPrefetchFillsNothing(t *testing.T) {
	const (
		n        = 2_000_000
		blockLen = 128_000
	)
	plain := deterministic(n, 7)
	z := build(t, plain, "mkv")
	segs := segmentsOf(z, blockLen)
	l, err := NewLayout(testPassword, testSalt, int64(len(plain)), "mkv")
	if err != nil {
		t.Fatal(err)
	}

	gone := map[int]bool{2: true, 3: true, 4: true, 5: true}
	tried := make(chan int, len(segs))
	r := NewReader(l, blockLen, func(i int) ([]byte, error) {
		if i < 0 || i >= len(segs) {
			return nil, fmt.Errorf("segment %d does not exist", i)
		}
		tried <- i
		if gone[i] {
			return nil, lostErr{}
		}
		return segs[i], nil
	})
	r.FillMissing(isLost, 4)
	r.ReadAhead(8)

	if _, err := r.ReadAt(make([]byte, 1), 0); err != nil {
		t.Fatal(err)
	}

	// Wait for the whole window, including the four that are gone.
	seen := map[int]bool{}
	deadline := time.After(2 * time.Second)
	for len(seen) < 9 {
		select {
		case i := <-tried:
			seen[i] = true
		case <-deadline:
			t.Fatalf("only %d of 9 segments were tried", len(seen))
		}
	}

	if r.Filled != 0 {
		t.Errorf("Filled = %d after prefetching four lost segments, want 0", r.Filled)
	}

	// The reader arrives at the gap for real: now it is filled.
	off := int64(2*blockLen - DataStart)
	if _, err := r.ReadAt(make([]byte, 1), off); err != nil {
		t.Fatalf("reading the gap failed: %v", err)
	}
	if r.Filled != 1 {
		t.Errorf("Filled = %d after reading the gap, want 1", r.Filled)
	}
}

// A player reads a segment in many small pieces, and every piece reaches
// segment() again. Refilling the window each time would start depth
// goroutines per read — for one segment of 32 KB reads that is a hundred,
// all of which find the segment already there. Only what is genuinely
// missing may be started.
// The window has to be marked in flight before prefetch returns: if the
// goroutines registered themselves, a read arriving before they are
// scheduled would start the same window again (seen on a slow CI runner).
func TestPrefetchMarksTheWindowInFlightBeforeReturning(t *testing.T) {
	const blockLen, depth = 384_000, 8
	plain := deterministic(6_000_000, 31) // 16 segments: the window fits behind segment 0
	segs := segmentsOf(build(t, plain, "mkv"), blockLen)
	l, err := NewLayout(testPassword, testSalt, int64(len(plain)), "mkv")
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	defer close(release)
	r := NewReader(l, blockLen, func(i int) ([]byte, error) {
		<-release
		return segs[i], nil
	})
	r.ReadAhead(depth)

	r.prefetch(0)
	r.mu.Lock()
	got := len(r.inflight)
	r.mu.Unlock()
	if got != depth {
		t.Errorf("%d segments in flight right after prefetch, want %d", got, depth)
	}
}

func TestReadAheadStartsNothingForSegmentsAlreadyInFlight(t *testing.T) {
	const (
		n        = 3_000_000
		blockLen = 384_000
		depth    = 8
	)
	plain := deterministic(n, 31)
	z := build(t, plain, "mkv")
	segs := segmentsOf(z, blockLen)
	l, err := NewLayout(testPassword, testSalt, int64(len(plain)), "mkv")
	if err != nil {
		t.Fatal(err)
	}

	release := make(chan struct{})
	r := NewReader(l, blockLen, func(i int) ([]byte, error) {
		if i < 0 || i >= len(segs) {
			return nil, fmt.Errorf("segment %d does not exist", i)
		}
		if i > 0 {
			<-release // hold the prefetches open so they stay countable
		}
		return segs[i], nil
	})
	r.ReadAhead(depth)
	defer close(release)

	base := runtime.NumGoroutine()

	// Ten 32 KB reads, all well inside the first segment, which is served
	// at once. Every one reaches segment() and may refill the window.
	for k := 0; k < 10; k++ {
		if _, err := r.ReadAt(make([]byte, 32<<10), int64(k)*(32<<10)); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond) // let the started goroutines arrive
	peak := runtime.NumGoroutine() - base

	// depth prefetches plus slack; a window refilled per read would be
	// around twelve times that.
	if peak > 3*depth {
		t.Errorf("%d goroutines still running after 10 reads of one segment, want at most %d",
			peak, 3*depth)
	}
}

// segLen is handed an index by fill(), which today can only come from the
// range ReadAt walks. A future caller getting that wrong should see an empty
// segment and a clean short-read error, not a panic from make([]byte, -1).
func TestSegLenOutsideTheStreamIsZero(t *testing.T) {
	const blockLen = 128_000
	l, err := NewLayout(testPassword, testSalt, 500_000, "mkv")
	if err != nil {
		t.Fatal(err)
	}
	r := NewReader(l, blockLen, func(int) ([]byte, error) { return nil, nil })

	last := r.NSeg() - 1
	if n := r.segLen(last); n <= 0 || n > blockLen {
		t.Errorf("segLen(%d) = %d, want the short last segment", last, n)
	}
	for _, i := range []int{last + 1, last + 99, -1} {
		if n := r.segLen(i); n != 0 {
			t.Errorf("segLen(%d) = %d, want 0 for an index outside the stream", i, n)
		}
	}
}

// The segment that ends the read is reported, so the status page can say
// where the film stops (docs/web-design.md §5.1).
func TestGiveUpIsReported(t *testing.T) {
	const (
		n        = 2_000_000
		blockLen = 128_000
		maxRun   = 4
	)
	plain := deterministic(n, 7)
	z := build(t, plain, "mkv")
	segs := segmentsOf(z, blockLen)
	l, err := NewLayout(testPassword, testSalt, int64(n), "mkv")
	if err != nil {
		t.Fatal(err)
	}
	lost := map[int]bool{3: true, 4: true, 5: true, 6: true, 7: true}
	r := NewReader(l, blockLen, func(i int) ([]byte, error) {
		if lost[i] {
			return nil, lostErr{}
		}
		return segs[i], nil
	})
	r.FillMissing(isLost, maxRun)
	var gaveUp []int
	r.OnGiveUp(func(i int) { gaveUp = append(gaveUp, i) })

	if _, err := r.ReadAt(make([]byte, n), 0); err == nil {
		t.Fatal("expected the read to fail")
	}
	if len(gaveUp) != 1 || gaveUp[0] != 7 {
		t.Errorf("gave up on %v, want [7]", gaveUp)
	}
}

// Without FillMissing a lost segment is an ordinary error, not a give-up:
// fetch and the export report nothing (Spec §8.1).
func TestWithoutFillMissingNothingIsGivenUp(t *testing.T) {
	plain := deterministic(2_000_000, 7)
	r, _ := newTestReaderMissing(t, plain, 128_000, 3)
	called := false
	r.OnGiveUp(func(int) { called = true })
	r.ReadAt(make([]byte, len(plain)), 0)
	if called {
		t.Error("OnGiveUp was called without FillMissing")
	}
}
