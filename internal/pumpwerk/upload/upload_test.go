package upload

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/yenc"
	"github.com/us3tech/us3/internal/shared/zipaes"
)

// Some assertions here check error text verbatim; force English so they
// don't depend on the operator's locale.
func TestMain(m *testing.M) {
	i18n.SetLang("en")
	os.Exit(m.Run())
}

// spool accepts articles like a server and holds onto them so the reader can
// fetch them again afterward.
type spool struct {
	mu   sync.Mutex
	arts map[string][]byte // message ID → body
}

func newSpool() *spool { return &spool{arts: map[string][]byte{}} }

func (s *spool) conn() (Articles, error) { return &spoolConn{s: s}, nil }

func (s *spool) body(id string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.arts[id]
	if !ok {
		return nil, fmt.Errorf("430 no such article %s", id)
	}
	return b, nil
}

type spoolConn struct{ s *spool }

func (c *spoolConn) Close() error { return nil }

func (c *spoolConn) Post(article string) (string, error) {
	head, body, ok := strings.Cut(article, "\r\n\r\n")
	if !ok {
		return "", fmt.Errorf("article has no blank line separator")
	}
	var id string
	for _, l := range strings.Split(head, "\r\n") {
		if v, ok := strings.CutPrefix(l, "Message-ID: "); ok {
			id = v
		}
	}
	if id == "" {
		return "", fmt.Errorf("article has no Message-ID")
	}
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	if _, dup := c.s.arts[id]; dup {
		// Exactly the behavior the generation logic relies on.
		return "", &nntp.Error{Op: "POST", Code: 441, Line: "Message-ID is not unique"}
	}
	c.s.arts[id] = []byte(body)
	return "", nil
}

// The whole path in one piece: upload a file, then stream it back through the
// derived message IDs and compare it byte for byte.
func TestFullRunUploadAndStream(t *testing.T) {
	for _, tc := range []struct {
		name      string
		size      int
		blockSize uint16
		recovery  uint8
	}{
		{"small, no PAR2", 300_000, 128, 0},
		{"multiple segments", 1_500_000, 128, 0},
		{"with PAR2", 900_000, 128, 20},
		{"last segment exactly full", 131072 * 3, 128, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plain := deterministic(tc.size, 5)
			tok, err := token.New(uint64(len(plain)), tc.blockSize, "mkv", tc.recovery)
			if err != nil {
				t.Fatal(err)
			}
			sp := newSpool()

			res, err := Run(context.Background(), bytes.NewReader(plain), Options{
				Token: tok, Group: "alt.test", From: "t <t@example.invalid>",
				Workers: 4, Poster: sp.conn,
			})
			if err != nil {
				t.Fatalf("upload: %v", err)
			}
			if res.Segments != int(tok.NSeg()) {
				t.Errorf("%d segments sent, expected %d", res.Segments, tok.NSeg())
			}
			if (tc.recovery > 0) != (res.PAR2Parts > 0) {
				t.Errorf("PAR2 articles: %d for recovery=%d", res.PAR2Parts, tc.recovery)
			}

			// Now the read side — only through the token, like a foreign client.
			l, err := zipaes.NewLayout(tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
			if err != nil {
				t.Fatal(err)
			}
			r := zipaes.NewReader(l, tok.BlockLen(), func(i int) ([]byte, error) {
				body, err := sp.body(tok.SegmentID(uint64(i), 0))
				if err != nil {
					return nil, err
				}
				data, _, err := yenc.Decode(body)
				return data, err
			})

			got := make([]byte, len(plain))
			if _, err := io.ReadFull(io.NewSectionReader(r, 0, int64(len(plain))), got); err != nil {
				t.Fatalf("streaming: %v", err)
			}
			if !bytes.Equal(got, plain) {
				t.Fatal("streamed content differs from the original")
			}
			t.Logf("%d bytes → %d segments + %d PAR2 articles, read back in full",
				len(plain), res.Segments, res.PAR2Parts)
		})
	}
}

// Random access on the freshly uploaded stream: only the segments the range
// actually touches may be fetched.
func TestRandomAccessAfterUpload(t *testing.T) {
	plain := deterministic(2_000_000, 6)
	tok, err := token.New(uint64(len(plain)), 128, "mp4", 0)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	if _, err := Run(context.Background(), bytes.NewReader(plain), Options{
		Token: tok, Group: "alt.test", From: "t <t@example.invalid>",
		Workers: 4, Poster: sp.conn,
	}); err != nil {
		t.Fatal(err)
	}

	l, _ := zipaes.NewLayout(tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
	var fetched int
	r := zipaes.NewReader(l, tok.BlockLen(), func(i int) ([]byte, error) {
		fetched++
		body, err := sp.body(tok.SegmentID(uint64(i), 0))
		if err != nil {
			return nil, err
		}
		data, _, err := yenc.Decode(body)
		return data, err
	})

	buf := make([]byte, 1)
	if _, err := r.ReadAt(buf, int64(len(plain)-1)); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if buf[0] != plain[len(plain)-1] {
		t.Error("last byte is wrong")
	}
	if fetched != 1 {
		t.Errorf("%d segments fetched for one byte, expected 1 (of %d)", fetched, tok.NSeg())
	}
	t.Logf("last byte from %d of %d segments", fetched, tok.NSeg())
}

// The PAR2 stream has to match the geometry the reader computes from the
// token — otherwise it wouldn't find the articles.
func TestPAR2StreamMatchesGeometry(t *testing.T) {
	plain := deterministic(1_200_000, 7)
	tok, err := token.New(uint64(len(plain)), 128, "mkv", 25)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	res, err := Run(context.Background(), bytes.NewReader(plain), Options{
		Token: tok, Group: "alt.test", From: "t <t@example.invalid>",
		Workers: 2, Poster: sp.conn,
	})
	if err != nil {
		t.Fatal(err)
	}

	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery), par2.DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	want := geo.PostedParts(ArticleName(tok), tok.BlockLen())
	if res.PAR2Parts != want {
		t.Errorf("%d PAR2 articles sent, %d computed from the token", res.PAR2Parts, want)
	}

	// Every computed PAR2 article must actually be there.
	var total int
	for j := 0; j < want; j++ {
		body, err := sp.body(tok.PAR2ID(uint64(j), 0))
		if err != nil {
			t.Fatalf("PAR2 article %d missing: %v", j, err)
		}
		data, _, err := yenc.Decode(body)
		if err != nil {
			t.Fatalf("PAR2 article %d: %v", j, err)
		}
		total += len(data)
	}
	var expect int64
	for _, f := range geo.PostedLayout(ArticleName(tok), tok.BlockLen()) {
		expect += f.Size
	}
	if int64(total) != expect {
		t.Errorf("PAR2 files total %d bytes, precomputed %d", total, expect)
	}
	t.Logf("%d PAR2 articles in %d files, %d bytes total — matches the precomputed value",
		want, len(geo.PostedLayout(ArticleName(tok), tok.BlockLen())), total)
}

// A second run with the same token must no longer fail as of Task 4: every ID
// is already taken, the server reports 441, and that counts as success
// (docs/daemon-analysis.md §2) — the whole crash-resume path rests on exactly
// this. This test used to be called TestSecondRunCollides and checked the
// opposite; that was never a spec requirement (Spec §6 governs generations
// during repair, not an identical re-run), just a side effect of the
// unhandled duplicate error.
func TestSecondRunIsIdempotent(t *testing.T) {
	plain := deterministic(200_000, 8)
	tok, err := token.New(uint64(len(plain)), 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	opts := Options{Token: tok, Group: "alt.test", From: "t <t@example.invalid>",
		Workers: 2, Poster: sp.conn}
	if _, err := Run(context.Background(), bytes.NewReader(plain), opts); err != nil {
		t.Fatal(err)
	}
	before := sp.count()
	if _, err := Run(context.Background(), bytes.NewReader(plain), opts); err != nil {
		t.Errorf("second run failed: %v", err)
	}
	if n := sp.count(); n != before {
		t.Errorf("spool now has %d articles, had %d before — something was posted twice",
			n, before)
	}
}

func deterministic(n int, seed int64) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// A downloader assembles the parts from what the yEnc header says, not from
// the order of the message IDs. That's exactly what the first real upload
// failed on: begin was 1 everywhere, so every part landed at offset 0.
//
// This test builds the file solely from =ypart begin/end — the message IDs
// are deliberately fetched in random order.
func TestAssembleByYencPosition(t *testing.T) {
	plain := deterministic(1_500_000, 21)
	tok, err := token.New(uint64(len(plain)), 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	if _, err := Run(context.Background(), bytes.NewReader(plain), Options{
		Token: tok, Group: "alt.test", From: "t <t@example.invalid>",
		Workers: 4, Poster: sp.conn,
	}); err != nil {
		t.Fatal(err)
	}

	order := rand.New(rand.NewSource(3)).Perm(int(tok.NSeg()))
	file := make([]byte, tok.StreamSize())
	var written int64
	for _, i := range order {
		body, err := sp.body(tok.SegmentID(uint64(i), 0))
		if err != nil {
			t.Fatal(err)
		}
		data, p, err := yenc.Decode(body)
		if err != nil {
			t.Fatal(err)
		}
		if p.TotalSize != tok.StreamSize() {
			t.Errorf("part %d claims size=%d, the stream is %d bytes long",
				i, p.TotalSize, tok.StreamSize())
		}
		if want := int64(i)*int64(tok.BlockLen()) + 1; p.Begin != want {
			t.Errorf("part %d claims begin=%d, expected %d", i, p.Begin, want)
		}
		if want := p.Begin + int64(len(data)) - 1; p.End != want {
			t.Errorf("part %d claims end=%d, expected %d", i, p.End, want)
		}
		copy(file[p.Begin-1:], data) // exactly what a downloader does
		written += int64(len(data))
	}
	if written != tok.StreamSize() {
		t.Fatalf("%d bytes assembled, expected %d", written, tok.StreamSize())
	}

	// The ZIP stream built this way must yield the plaintext back.
	l, err := zipaes.NewLayout(tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(plain))
	copy(got, file[zipaes.DataStart:int64(zipaes.DataStart)+int64(len(plain))])
	if err := zipaes.XORKeyStreamAt(l.AESKey(), 0, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatal("the file built from yEnc positions doesn't match the plaintext")
	}
	t.Logf("%d parts in random order, placed solely by begin/end — content matches",
		len(order))
}

// lose removes an article from the store, as if it had vanished from Usenet.
func (s *spool) lose(id string) {
	s.mu.Lock()
	delete(s.arts, id)
	s.mu.Unlock()
}

func (s *spool) has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.arts[id]
	return ok
}

// count says how many articles have arrived. Locked, because the test counts
// while workers may still be posting.
func (s *spool) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.arts)
}

// The normal repair case: the source file still exists. Then PAR2 isn't
// needed — the ZIP stream is bit-identical from source and token alone, and
// exactly what's missing gets reposted.
func TestRepostFromSource(t *testing.T) {
	plain := deterministic(1_500_000, 41)
	tok, err := token.New(uint64(len(plain)), 128, "mkv", 20)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	base := Options{Token: tok, Group: "alt.test", From: "t <t@example.invalid>",
		Workers: 4, Poster: sp.conn}
	if _, err := Run(context.Background(), bytes.NewReader(plain), base); err != nil {
		t.Fatal(err)
	}

	// Three segments go missing.
	lost := []int{0, 5, int(tok.NSeg()) - 1}
	for _, i := range lost {
		sp.lose(tok.SegmentID(uint64(i), 0))
	}

	// Repost under the next generation.
	only := map[int]uint8{}
	for _, i := range lost {
		only[i] = 1
	}
	opts := base
	opts.OnlySegments = only
	res, err := Run(context.Background(), bytes.NewReader(plain), opts)
	if err != nil {
		t.Fatalf("repost: %v", err)
	}
	if res.Segments != len(lost) {
		t.Errorf("%d segments posted, expected %d", res.Segments, len(lost))
	}
	if res.PAR2Parts != 0 {
		t.Errorf("PAR2 was recomputed (%d articles), although only segments were missing",
			res.PAR2Parts)
	}
	for _, i := range lost {
		if !sp.has(tok.SegmentID(uint64(i), 1)) {
			t.Errorf("segment %d is missing in generation 1 too", i)
		}
		if sp.has(tok.SegmentID(uint64(i), 0)) {
			t.Errorf("segment %d reappeared under generation 0", i)
		}
	}

	// And the whole thing must be readable again — across generations.
	l, err := zipaes.NewLayout(tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
	if err != nil {
		t.Fatal(err)
	}
	r := zipaes.NewReader(l, tok.BlockLen(), func(i int) ([]byte, error) {
		for gen := uint8(0); gen <= 8; gen++ {
			body, err := sp.body(tok.SegmentID(uint64(i), gen))
			if err != nil {
				continue
			}
			data, _, err := yenc.Decode(body)
			return data, err
		}
		return nil, fmt.Errorf("segment %d in no generation", i)
	})
	got := make([]byte, len(plain))
	if _, err := io.ReadFull(io.NewSectionReader(r, 0, int64(len(plain))), got); err != nil {
		t.Fatalf("reading after repair: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatal("content differs after repair")
	}
	t.Logf("%d segments replaced under gen 1, file fully readable again", len(lost))
}

// A repaired segment must be byte-identical to the original (Spec §6/§9.1) —
// otherwise the ciphertext no longer fits the rest of the stream.
func TestRepostIsByteIdentical(t *testing.T) {
	plain := deterministic(800_000, 42)
	tok, err := token.New(uint64(len(plain)), 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	base := Options{Token: tok, Group: "alt.test", From: "t <t@example.invalid>",
		Workers: 2, Poster: sp.conn}
	if _, err := Run(context.Background(), bytes.NewReader(plain), base); err != nil {
		t.Fatal(err)
	}

	const idx = 3
	orig, err := sp.body(tok.SegmentID(idx, 0))
	if err != nil {
		t.Fatal(err)
	}
	origData, _, err := yenc.Decode(orig)
	if err != nil {
		t.Fatal(err)
	}

	opts := base
	opts.OnlySegments = map[int]uint8{idx: 1}
	if _, err := Run(context.Background(), bytes.NewReader(plain), opts); err != nil {
		t.Fatal(err)
	}
	repost, err := sp.body(tok.SegmentID(idx, 1))
	if err != nil {
		t.Fatal(err)
	}
	newData, _, err := yenc.Decode(repost)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(origData, newData) {
		t.Fatal("the reposted segment differs from the original")
	}
	t.Logf("segment %d under gen 1 is byte-identical (%d bytes)", idx, len(newData))
}

// If PAR2 articles go missing, the stream must be recomputed — and yield the
// same bytes.
func TestRepostOfPAR2(t *testing.T) {
	plain := deterministic(900_000, 43)
	tok, err := token.New(uint64(len(plain)), 128, "mkv", 30)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	base := Options{Token: tok, Group: "alt.test", From: "t <t@example.invalid>",
		Workers: 2, Poster: sp.conn}
	first, err := Run(context.Background(), bytes.NewReader(plain), base)
	if err != nil {
		t.Fatal(err)
	}

	orig, err := sp.body(tok.PAR2ID(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	sp.lose(tok.PAR2ID(1, 0))

	opts := base
	opts.OnlySegments = map[int]uint8{} // no data segments
	opts.OnlyPAR2 = map[int]uint8{1: 1}
	res, err := Run(context.Background(), bytes.NewReader(plain), opts)
	if err != nil {
		t.Fatalf("PAR2 repost: %v", err)
	}
	if res.Segments != 0 || res.PAR2Parts != 1 {
		t.Errorf("%d segments and %d PAR2 articles posted, expected 0 and 1",
			res.Segments, res.PAR2Parts)
	}
	repost, err := sp.body(tok.PAR2ID(1, 1))
	if err != nil {
		t.Fatal(err)
	}
	a, _, err := yenc.Decode(orig)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := yenc.Decode(repost)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("the recomputed PAR2 article differs")
	}
	t.Logf("PAR2 article 1 recomputed and byte-identical (of %d total)", first.PAR2Parts)
}

// A cancelled context must end the run instead of posting it to completion.
// Without that, a daemon would have no way to stop a running job.
func TestCancelViaContext(t *testing.T) {
	tok, err := token.New(4_000_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	ctx, cancel := context.WithCancel(context.Background())

	// Cancel after the third article.
	var n atomic.Int32
	src := bytes.NewReader(make([]byte, 4_000_000))
	_, err = Run(ctx, src, Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 2, Poster: sp.conn,
		Progress: func(done, total int, phase string) {
			if n.Add(1) == 3 {
				cancel()
			}
		},
	})
	cancel()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error is %v, expected context.Canceled", err)
	}
	if got, n := int(tok.NSeg()), sp.count(); n >= got {
		t.Errorf("%d of %d articles posted — cancellation stopped nothing", n, got)
	}
}

// flakyConn fails the first `fail` attempts with a connection error and then
// passes through to the spool. This is what an uploader sees on a connection
// that drops out from time to time.
type flakyConn struct {
	s    *spool
	fail *atomic.Int32
}

func (c *flakyConn) Close() error { return nil }

func (c *flakyConn) Post(article string) (string, error) {
	if c.fail.Add(-1) >= 0 {
		return "", fmt.Errorf("connection reset")
	}
	return (&spoolConn{s: c.s}).Post(article)
}

// A few dropped connections must not cost an upload — otherwise a big film
// would lose an hour of work to every hiccup.
func TestUploadSurvivesNetworkErrors(t *testing.T) {
	tok, err := token.New(1_000_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	var fail atomic.Int32
	fail.Store(5) // the first five POSTs fail

	res, err := Run(context.Background(), bytes.NewReader(make([]byte, 1_000_000)), Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 2, Retries: 4, RetryPause: time.Millisecond,
		Poster: func() (Articles, error) { return &flakyConn{s: sp, fail: &fail}, nil },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Segments != int(tok.NSeg()) {
		t.Errorf("%d segments, expected %d", res.Segments, tok.NSeg())
	}
	if n := sp.count(); n != int(tok.NSeg()) {
		t.Errorf("%d articles in the spool, expected %d", n, tok.NSeg())
	}
}

// If an article is already in Usenet because the process died between the
// POST and writing back its state, the server reports 441. For resuming,
// that's a success (docs/daemon-analysis.md §2).
func TestDuplicateCountsAsSuccess(t *testing.T) {
	tok, err := token.New(500_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	opts := func() Options {
		return Options{
			Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
			Workers: 2, Retries: 2, RetryPause: time.Millisecond, Poster: sp.conn,
		}
	}
	src := make([]byte, 500_000)
	if _, err := Run(context.Background(), bytes.NewReader(src), opts()); err != nil {
		t.Fatalf("first run: %v", err)
	}
	before := sp.count()

	// The same run again — every article is already there.
	res, err := Run(context.Background(), bytes.NewReader(src), opts())
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if res.Segments != int(tok.NSeg()) {
		t.Errorf("%d segments reported, expected %d", res.Segments, tok.NSeg())
	}
	if n := sp.count(); n != before {
		t.Errorf("spool now has %d articles, had %d before — something was posted twice",
			n, before)
	}
}

// A cancel that lands in the last attempt's reconnect is a cancel, not a
// failed attempt: the daemon would otherwise read "after 2 attempts:
// reconnect: context canceled". Few segments and a long pause let the source
// run through, so the error comes from the pool's wait, not from its reason.
func TestACancelDuringTheReconnectIsACancel(t *testing.T) {
	tok, err := token.New(200_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var fail atomic.Int32
	fail.Store(1 << 30)
	var dials atomic.Int32
	_, err = Run(ctx, bytes.NewReader(make([]byte, 200_000)), Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 1, Retries: 1, RetryPause: 100 * time.Millisecond,
		Poster: func() (Articles, error) {
			if dials.Add(1) == 1 {
				return &flakyConn{s: newSpool(), fail: &fail}, nil
			}
			cancel()
			return nil, fmt.Errorf("dial: %w", ctx.Err())
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error is %v, expected context.Canceled", err)
	}
	if strings.Contains(err.Error(), "attempts") {
		t.Errorf("error is %q — a cancel is not a failed attempt", err)
	}
}

// Something that fails permanently must give up instead of retrying forever.
func TestPermanentFailureGivesUp(t *testing.T) {
	tok, err := token.New(500_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	var fail atomic.Int32
	fail.Store(1 << 30) // always fails
	_, err = Run(context.Background(), bytes.NewReader(make([]byte, 500_000)), Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 2, Retries: 2, RetryPause: time.Millisecond,
		Poster: func() (Articles, error) { return &flakyConn{s: newSpool(), fail: &fail}, nil },
	})
	if err == nil {
		t.Fatal("Run should have failed")
	}
}

// An error from the upload must not surface as a source read error. The path
// there is subtle: submit returns ctx.Err() or a worker's own error, which
// propagates up through seg.Write → zipaes.Writer → io.CopyBuffer and gets
// labeled as a read error there. For a command-line tool that would just be
// annoying; a daemon writes the message into its state and displays it —
// "read source" would send the operator to check the disk while the network
// was the actual problem.
func TestErrorsNameTheirRealCause(t *testing.T) {
	t.Run("cancellation", func(t *testing.T) {
		tok, err := token.New(4_000_000, 128, "mkv", 0)
		if err != nil {
			t.Fatal(err)
		}
		sp := newSpool()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var n atomic.Int32
		_, err = Run(ctx, bytes.NewReader(make([]byte, 4_000_000)), Options{
			Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
			Workers: 2, Poster: sp.conn,
			Progress: func(done, total int, phase string) {
				if n.Add(1) == 3 {
					cancel()
				}
			},
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error is %v, expected context.Canceled", err)
		}
		if strings.Contains(err.Error(), "read source") {
			t.Errorf("error is %q — a cancellation is not a source read error", err)
		}
	})

	t.Run("network error", func(t *testing.T) {
		tok, err := token.New(8_000_000, 128, "mkv", 0)
		if err != nil {
			t.Fatal(err)
		}
		var fail atomic.Int32
		fail.Store(1 << 30) // every POST fails
		_, err = Run(context.Background(), bytes.NewReader(make([]byte, 8_000_000)), Options{
			Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
			Workers: 2, Retries: -1, RetryPause: time.Millisecond,
			Poster: func() (Articles, error) { return &flakyConn{s: newSpool(), fail: &fail}, nil },
		})
		if err == nil {
			t.Fatal("Run should have failed")
		}
		if strings.Contains(err.Error(), "read source") {
			t.Errorf("error is %q — the source was fine, the network wasn't", err)
		}
		if !strings.Contains(err.Error(), "connection reset") {
			t.Errorf("error is %q, expected the network error in the text", err)
		}
	})
}

// failingReader delivers `rest` bytes and then reports an error — like a disk
// that gives out mid-run.
type failingReader struct{ rest int }

func (r *failingReader) Read(p []byte) (int, error) {
	if r.rest <= 0 {
		return 0, fmt.Errorf("read error on the source")
	}
	n := min(len(p), r.rest)
	clear(p[:n])
	r.rest -= n
	return n, nil
}

// If the source dies mid-run, the workers must not get stuck in the job
// channel. In a daemon, every failed upload otherwise leaked a whole pool of
// goroutines and connections.
//
// recovery > 0 here isn't an extra, it's the point: only with PAR2 does the
// asyncWriter's goroutine run alongside, and it holds the encoder and its
// recovery blocks — gigabytes for a 4K film (docs/daemon-analysis.md §1).
func TestNoLeakOnSourceReadError(t *testing.T) {
	before := runtime.NumGoroutine()
	tok, err := token.New(4_000_000, 128, "mkv", 20)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(context.Background(), &failingReader{rest: 500_000}, Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 4, Retries: -1, RetryPause: time.Millisecond, Poster: newSpool().conn,
	})
	if err == nil {
		t.Fatal("a read error on the source must end the run")
	}
	// A real read error — and only that — carries the "read source" prefix.
	if !strings.Contains(err.Error(), "read source") {
		t.Errorf("error is %q, expected the prefix \"read source\"", err)
	}

	// Goroutines don't end synchronously with Run — poll briefly instead of
	// guessing.
	waitForGoroutines(t, before)
}

// waitForGoroutines polls until the goroutine count is back at before. No
// slack: Run only returns once the worker pool has been waited on and the
// asyncWriter closed — not a single one should be left.
func waitForGoroutines(t *testing.T, before int) {
	t.Helper()
	for i := 0; i < 50; i++ {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("%d goroutines open, had %d before — something was left behind",
		runtime.NumGoroutine(), before)
}

// If every worker gives up while the producer is still feeding segments in,
// Run must not block. The test deliberately sets up many segments so the
// channel buffer is sure to fill up.
func TestNoBlockWhenAllWorkersGiveUp(t *testing.T) {
	tok, err := token.New(8_000_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	var fail atomic.Int32
	fail.Store(1 << 30) // every POST fails
	done := make(chan error, 1)
	go func() {
		_, err := Run(context.Background(), bytes.NewReader(make([]byte, 8_000_000)), Options{
			Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
			Workers: 2, Retries: -1, RetryPause: time.Millisecond,
			Poster: func() (Articles, error) { return &flakyConn{s: newSpool(), fail: &fail}, nil },
		})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Run should have failed")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Run is blocked — the workers are gone, the producer keeps feeding")
	}
}

// If the run is cancelled while workers are waiting for jobs, no goroutines
// may be left behind. In a daemon, every failed job otherwise leaked a whole
// pool.
func TestWorkersDontLeakOnCancel(t *testing.T) {
	before := runtime.NumGoroutine()
	tok, err := token.New(2_000_000, 128, "mkv", 20)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancelled right away: Run barely gets out of the gate
	_, _ = Run(ctx, bytes.NewReader(make([]byte, 2_000_000)), Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 4, Retries: -1, RetryPause: time.Millisecond, Poster: newSpool().conn,
	})

	waitForGoroutines(t, before)
}

// countingConn counts how often the connection was closed.
type countingConn struct {
	s      *spool
	closed atomic.Int32
}

func (c *countingConn) Close() error { c.closed.Add(1); return nil }

func (c *countingConn) Post(a string) (string, error) { return (&spoolConn{s: c.s}).Post(a) }

// If connecting fails partway through the startup loop, the workers already
// running must still end cleanly — and every connection must be returned
// **exactly once**. With *nntp.Conn a second Close would be harmless, but
// Articles is a public interface: a future connection pool's Poster would
// get the same line back twice.
func TestPoolReturnsEachConnectionExactlyOnce(t *testing.T) {
	before := runtime.NumGoroutine()
	tok, err := token.New(500_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	var mu sync.Mutex
	var built []*countingConn
	var n int
	_, err = Run(context.Background(), bytes.NewReader(make([]byte, 500_000)), Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 4, Retries: -1, RetryPause: time.Millisecond,
		Poster: func() (Articles, error) {
			mu.Lock()
			defer mu.Unlock()
			n++
			if n == 3 { // the third connection never comes through
				return nil, fmt.Errorf("no connection")
			}
			c := &countingConn{s: sp}
			built = append(built, c)
			return c, nil
		},
	})
	if err == nil {
		t.Fatal("Run should have failed")
	}

	waitForGoroutines(t, before)
	mu.Lock()
	defer mu.Unlock()
	if len(built) != 2 {
		t.Fatalf("%d connections built, expected 2", len(built))
	}
	for i, c := range built {
		if got := c.closed.Load(); got != 1 {
			t.Errorf("connection %d was closed %d times, expected exactly once", i+1, got)
		}
	}
}

// The state store rebuilds its progress from this callback. A missing or
// duplicated index would leave it, after a crash, either treating a posted
// segment as missing (harmless, costs time) or a missing one as posted
// (bad: the upload would be incomplete and nobody would notice).
func TestOnPostedReportsEachArticleExactlyOnce(t *testing.T) {
	tok, err := token.New(2_000_000, 128, "mkv", 20)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	var mu sync.Mutex
	segments := map[int]int{}
	par2s := map[int]int{}

	res, err := Run(context.Background(), bytes.NewReader(make([]byte, 2_000_000)), Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 3, Poster: sp.conn,
		OnPosted: func(kind source.Kind, index int, gen uint8) {
			mu.Lock()
			defer mu.Unlock()
			if gen != 0 {
				t.Errorf("gen %d on the initial upload, expected 0", gen)
			}
			switch kind {
			case source.Segment:
				segments[index]++
			case source.PAR2:
				par2s[index]++
			default:
				t.Errorf("unknown kind %v", kind)
			}
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(segments) != int(tok.NSeg()) {
		t.Errorf("%d distinct segments reported, expected %d", len(segments), tok.NSeg())
	}
	for i := 0; i < int(tok.NSeg()); i++ {
		if segments[i] != 1 {
			t.Errorf("segment %d was reported %d times, expected exactly once", i, segments[i])
		}
	}
	if len(par2s) != res.PAR2Parts {
		t.Errorf("%d PAR2 articles reported, Result names %d", len(par2s), res.PAR2Parts)
	}
	for j := 0; j < res.PAR2Parts; j++ {
		if par2s[j] != 1 {
			t.Errorf("PAR2 article %d was reported %d times, expected exactly once", j, par2s[j])
		}
	}
}

// On a selective repost, the reported generation must be right — the state
// store remembers under which ID the article sits.
func TestOnPostedReportsGeneration(t *testing.T) {
	tok, err := token.New(500_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	var mu sync.Mutex
	seen := map[int]uint8{}

	_, err = Run(context.Background(), bytes.NewReader(make([]byte, 500_000)), Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 1, Poster: sp.conn,
		OnlySegments: map[int]uint8{1: 1, 2: 3},
		OnPosted: func(kind source.Kind, index int, gen uint8) {
			mu.Lock()
			defer mu.Unlock()
			seen[index] = gen
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(seen) != 2 {
		t.Fatalf("%d articles reported, expected 2", len(seen))
	}
	if seen[1] != 1 || seen[2] != 3 {
		t.Errorf("generations %v, expected map[1:1 2:3]", seen)
	}
}

// The three ways the branch's core promise — "exactly once per article that
// arrives" — could break all run through a server that doesn't cooperate.
// Without these tests, what's assured here never actually got exercised.

// If the connection drops, the worker reposts the same article. It must still
// be reported only once: the state store would otherwise count progress that
// doesn't exist.
func TestOnPostedReportsOnceDespiteRetry(t *testing.T) {
	tok, err := token.New(1_000_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	var fail atomic.Int32
	fail.Store(5) // the first five POSTs fail
	var mu sync.Mutex
	reported := map[int]int{}

	if _, err := Run(context.Background(), bytes.NewReader(make([]byte, 1_000_000)), Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 2, Retries: 4, RetryPause: time.Millisecond,
		Poster: func() (Articles, error) { return &flakyConn{s: sp, fail: &fail}, nil },
		OnPosted: func(kind source.Kind, index int, gen uint8) {
			mu.Lock()
			defer mu.Unlock()
			reported[index]++
		},
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reported) != int(tok.NSeg()) {
		t.Fatalf("%d distinct segments reported, expected %d", len(reported), tok.NSeg())
	}
	for i := 0; i < int(tok.NSeg()); i++ {
		if reported[i] != 1 {
			t.Errorf("segment %d was reported %d times, expected exactly once — "+
				"the retry counted along", i, reported[i])
		}
	}
}

// A 441 duplicate counts as arrived (the article is already there), and it
// must be reported for exactly that reason — otherwise a restart after the
// duplicate window would keep treating the article as missing and repost it
// forever. Even so, it's still reported only once.
func TestOnPostedReportsTheDuplicate(t *testing.T) {
	tok, err := token.New(500_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	sp := newSpool()
	base := Options{Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 2, Retries: 2, RetryPause: time.Millisecond, Poster: sp.conn}
	src := make([]byte, 500_000)
	if _, err := Run(context.Background(), bytes.NewReader(src), base); err != nil {
		t.Fatalf("first run: %v", err)
	}
	before := sp.count()

	// Second run: every article is already there, the spool reports 441.
	var mu sync.Mutex
	reported := map[int]int{}
	opts := base
	opts.OnPosted = func(kind source.Kind, index int, gen uint8) {
		mu.Lock()
		defer mu.Unlock()
		reported[index]++
	}
	if _, err := Run(context.Background(), bytes.NewReader(src), opts); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if n := sp.count(); n != before {
		t.Fatalf("spool now has %d articles, had %d before", n, before)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reported) != int(tok.NSeg()) {
		t.Fatalf("%d segments reported, expected %d — a duplicate sits on the server "+
			"and must count as arrived", len(reported), tok.NSeg())
	}
	for i := 0; i < int(tok.NSeg()); i++ {
		if reported[i] != 1 {
			t.Errorf("segment %d was reported %d times, expected exactly once", i, reported[i])
		}
	}
}

// If a worker gives up for good, nothing may have been reported that isn't
// actually on the server. This is the bad case from the OnPosted comment: the
// upload would be incomplete and nobody would notice.
func TestOnPostedStaysSilentOnPermanentFailure(t *testing.T) {
	tok, err := token.New(500_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	var fail atomic.Int32
	fail.Store(1 << 30) // always fails
	var reported atomic.Int32

	_, err = Run(context.Background(), bytes.NewReader(make([]byte, 500_000)), Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 2, Retries: 2, RetryPause: time.Millisecond,
		Poster:   func() (Articles, error) { return &flakyConn{s: newSpool(), fail: &fail}, nil },
		OnPosted: func(kind source.Kind, index int, gen uint8) { reported.Add(1) },
	})
	if err == nil {
		t.Fatal("Run should have failed")
	}
	if n := reported.Load(); n != 0 {
		t.Errorf("%d articles reported although not a single POST got through", n)
	}
}

// blockedConn holds every POST until release is closed, then fails. That
// makes the window deterministic: when the read error arrives, both workers
// are still inside Post, so they can only fail on their way out — exactly
// the moment in which they could displace the real cause.
type blockedConn struct {
	release <-chan struct{}
	err     error
}

func (c *blockedConn) Close() error { return nil }

func (c *blockedConn) Post(string) (string, error) {
	<-c.release
	return "", c.err
}

// failAfter delivers n bytes, then lets the workers go and reports a disk
// error — a source that dies mid-stream while articles are in flight.
type failAfter struct {
	left    int
	err     error
	release chan struct{}
	once    sync.Once
}

func (r *failAfter) Read(p []byte) (int, error) {
	if r.left <= 0 {
		r.once.Do(func() { close(r.release) })
		return 0, r.err
	}
	n := min(min(len(p), 64<<10), r.left)
	r.left -= n
	return n, nil
}

// A source that fails must be reported as a source failure. abort() waits
// for the workers, and fail() keeps the first error it is given — so a
// worker dying during the shutdown would name the network as the cause and
// send the operator looking in the wrong place.
func TestSourceErrorIsNotReportedAsANetworkError(t *testing.T) {
	errDisk := errors.New("input/output error")
	errNetwork := errors.New("connection reset by peer")

	tok, err := token.New(400_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	src := &failAfter{left: 400_000, err: errDisk, release: release}

	_, runErr := Run(context.Background(), src, Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 2, Retries: 0, RetryPause: time.Millisecond,
		Poster: func() (Articles, error) {
			return &blockedConn{release: release, err: errNetwork}, nil
		},
	})

	if runErr == nil {
		t.Fatal("Run reported success although the source failed")
	}
	if errors.Is(runErr, errNetwork) {
		t.Errorf("the source error arrives as a network error: %v", runErr)
	}
	if !errors.Is(runErr, errDisk) {
		t.Errorf("Run = %v, expected the source error", runErr)
	}
}

// payload builds a deterministic byte stream, so a difference between two
// runs can only come from the encoding.
func payload(n int) []byte {
	b := make([]byte, n)
	r := rand.New(rand.NewSource(7))
	r.Read(b)
	return b
}

// articles copies the spool's inventory so two runs can be compared.
func (s *spool) articles() map[string][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]byte, len(s.arts))
	for id, body := range s.arts {
		out[id] = body
	}
	return out
}

// An upload whose recovery set doesn't fit in memory computes it in several
// passes over the source (docs/daemon-analysis.md §9). The result has to be
// indistinguishable from a single-pass run: same message IDs, same bodies.
// Anything else and a repair would pull down articles that don't match the
// set the token describes.
func TestPassesPostTheSameArticlesAsOnePass(t *testing.T) {
	data := payload(2 << 20)
	tok, err := token.New(uint64(len(data)), 128, "mkv", 25)
	if err != nil {
		t.Fatal(err)
	}
	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery),
		par2.DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	if geo.ParityBlocks < 3 {
		t.Fatalf("%d recovery blocks — too few to split meaningfully", geo.ParityBlocks)
	}

	base := Options{Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 2, Retries: -1, RetryPause: time.Millisecond}

	single := newSpool()
	one := base
	one.Poster = single.conn
	if _, err := Run(context.Background(), bytes.NewReader(data), one); err != nil {
		t.Fatalf("single pass: %v", err)
	}

	// A budget for one recovery block at a time, so the run has to make
	// ParityBlocks passes.
	split := newSpool()
	many := base
	many.Poster = split.conn
	var reopens atomic.Int32
	many.PAR2Budget = int64(geo.Par2BlockLen)
	many.Reopen = func() (io.ReadCloser, error) {
		reopens.Add(1)
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	if _, err := Run(context.Background(), bytes.NewReader(data), many); err != nil {
		t.Fatalf("split into passes: %v", err)
	}

	// Without this the test would pass on a run that never split at all —
	// two identical single-pass runs trivially post identical articles.
	if want := int32(geo.ParityBlocks - 1); reopens.Load() != want {
		t.Fatalf("source reopened %d times, expected %d — the run did not split "+
			"into one pass per recovery block", reopens.Load(), want)
	}

	want, got := single.articles(), split.articles()
	if len(want) != len(got) {
		t.Fatalf("%d articles in passes, %d in one pass", len(got), len(want))
	}
	for id, body := range want {
		other, ok := got[id]
		if !ok {
			t.Errorf("article %s missing from the split run", id)
			continue
		}
		if !bytes.Equal(body, other) {
			t.Errorf("article %s differs between the two runs", id)
		}
	}
}

// Without a way to reopen the source there can be no second pass. Refusing
// is the only honest answer — posting a set whose later recovery blocks
// were never computed would leave an upload that looks complete and
// repairs to nothing.
func TestSplitPassesNeedAReopen(t *testing.T) {
	data := payload(2 << 20)
	tok, err := token.New(uint64(len(data)), 128, "mkv", 25)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(context.Background(), bytes.NewReader(data), Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 2, Retries: -1, RetryPause: time.Millisecond,
		Poster:     newSpool().conn,
		PAR2Budget: 1024, // far too small for one block, and no Reopen
	})
	if err == nil {
		t.Fatal("Run went ahead without a way to reopen the source")
	}
}
