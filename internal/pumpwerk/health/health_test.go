package health

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
)

// fakeNNTP plays a read server that holds no articles at all: every HEAD
// gets "430 no such article". A full check against it therefore reports
// everything as lost — exactly what a cancellation must not turn into "all
// there".
func fakeNNTP(t *testing.T) func() (*nntp.Conn, error) {
	t.Helper()
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return srv.Dial
}

// empty reports whether the report is the zero value — nothing checked,
// nothing claimed.
func empty(r Report) bool {
	return r.Segments == 0 && len(r.SegmentsLost) == 0 &&
		r.PAR2Parts == 0 && len(r.PAR2Lost) == 0 && len(r.Repaired) == 0 &&
		r.DataBlocks == 0 && r.RecoveryBlocks == 0 &&
		r.LostBlocks == 0 && r.LostRecovery == 0 && r.LostRecoveryBlocks == 0
}

// If Check is cancelled, the partial finding must really be discarded — as
// the comment promises. If Check used to return rep with its counters set
// and empty loss lists, the report would look like "fully checked, nothing
// lost". Today the callers check err and bail out; but the daemon from the
// next plan builds its follow-up on the report, and there a cancelled check
// would swallow a real loss.
func TestCheckDiscardsThePartialFindingOnCancel(t *testing.T) {
	dial := fakeNNTP(t)
	tok, err := token.New(500_000, 128, "mkv", 20)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("cancelled before output", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		rep, err := Check(ctx, Options{Token: tok, Workers: 2, Dial: dial})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error is %v, expected context.Canceled", err)
		}
		if !empty(rep) {
			t.Errorf("report is %+v, expected the zero value — a partial finding "+
				"with counters set and empty loss lists reads like \"all there\"", rep)
		}
	})

	t.Run("cancelled after the last article", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var n atomic.Int32
		rep, err := Check(ctx, Options{Token: tok, Workers: 2, Dial: dial,
			Progress: func(done, total int) {
				// Only once every task has been handed out — this hits the
				// second cancellation point, past wg.Wait.
				if int(n.Add(1)) == total {
					cancel()
				}
			}})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error is %v, expected context.Canceled", err)
		}
		if !empty(rep) {
			t.Errorf("report is %+v, expected the zero value", rep)
		}
	})
}

// The same promise on the other failure path: if even the first connection
// doesn't come through, nothing at all has been checked — and the report
// says so too.
func TestCheckDiscardsTheReportOnConnectionError(t *testing.T) {
	tok, err := token.New(500_000, 128, "mkv", 20)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Check(context.Background(), Options{Token: tok, Workers: 2,
		Dial: func() (*nntp.Conn, error) { return nil, fmt.Errorf("no connection") }})
	if err == nil {
		t.Fatal("Check should have failed")
	}
	if !empty(rep) {
		t.Errorf("report is %+v, expected the zero value", rep)
	}
}

// uploaded posts a real upload of size bytes into a fresh nntptest server,
// so every article carries a body that decodes. only limits it to the named
// segments under the given generation, as upload.Options.OnlySegments does.
func uploaded(t *testing.T, size int, recovery uint8, only map[int]uint8) (*nntptest.Server, token.Token) {
	t.Helper()
	tok, err := token.New(uint64(size), 128, "mkv", recovery)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	post(t, srv, tok, size, only)
	return srv, tok
}

func post(t *testing.T, srv *nntptest.Server, tok token.Token, size int, only map[int]uint8) {
	t.Helper()
	plain := make([]byte, size)
	mrand.NewChaCha8([32]byte{}).Read(plain)
	_, err := upload.Run(context.Background(), bytes.NewReader(plain), upload.Options{
		Token: tok, Group: "alt.binaries.test", From: "t <t@example.invalid>",
		Workers: 4, Poster: func() (upload.Articles, error) { return srv.Dial() },
		OnlySegments: only,
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
}

// allIDs lists the generation-0 message IDs of every article of tok.
func allIDs(t *testing.T, tok token.Token) []string {
	t.Helper()
	var ids []string
	for i := uint64(0); i < uint64(tok.NSeg()); i++ {
		ids = append(ids, tok.SegmentID(i, 0))
	}
	if tok.Recovery > 0 {
		geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery), par2.DefaultTargetBlocks)
		if err != nil {
			t.Fatal(err)
		}
		for j := uint64(0); j < uint64(geo.PostedParts(tok.ArticleName(), tok.BlockLen())); j++ {
			ids = append(ids, tok.PAR2ID(j, 0))
		}
	}
	return ids
}

func TestCheckFindsARealUploadComplete(t *testing.T) {
	srv, tok := uploaded(t, 900_000, 20, nil)
	rep, err := Check(context.Background(), Options{Token: tok, Workers: 3, Dial: srv.Dial, Sample: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Complete() || rep.Escalated || len(rep.Repaired) != 0 {
		t.Errorf("report %+v, expected complete without escalation", rep)
	}
	if want := rep.Segments + rep.PAR2Parts; rep.BodiesChecked != want || rep.PAR2Parts == 0 {
		t.Errorf("BodiesChecked = %d with %d PAR2 articles, expected %d", rep.BodiesChecked, rep.PAR2Parts, want)
	}
}

// STAT still answers 223 for a ghost; HEAD does not (Spec §7.7).
func TestCheckCatchesAGhostByHead(t *testing.T) {
	srv, tok := uploaded(t, 900_000, 0, nil)
	id := tok.SegmentID(3, 0)
	srv.Remove(id)
	srv.Ghost(id)
	rep, err := Check(context.Background(), Options{Token: tok, Workers: 2, Dial: srv.Dial})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.SegmentsLost) != 1 || rep.SegmentsLost[0] != 3 {
		t.Errorf("SegmentsLost = %v, expected [3]", rep.SegmentsLost)
	}
	if rep.Escalated {
		t.Error("escalated although every sampled body was there")
	}
}

// Even HEAD lies for an article whose body is gone; only fetching the body
// tells (Spec §7.7).
func TestSampleEscalatesWhenABodyIsMissing(t *testing.T) {
	const size = 50*131072 - 1000
	t.Run("every body", func(t *testing.T) {
		srv, tok := uploaded(t, size, 0, nil)
		if tok.NSeg() != 50 {
			t.Fatalf("%d segments, the test needs 50", tok.NSeg())
		}
		id := tok.SegmentID(7, 0)
		srv.Remove(id)
		srv.Add(id)
		rep, err := Check(context.Background(), Options{Token: tok, Workers: 4, Dial: srv.Dial, Sample: 1})
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.SegmentsLost) != 1 || rep.SegmentsLost[0] != 7 {
			t.Errorf("SegmentsLost = %v, expected [7]", rep.SegmentsLost)
		}
	})

	// At the default rate a single body-less article is only caught if the
	// draw hits it, so here every article is body-less: whatever is drawn
	// misses, and the escalation must then find all of them.
	t.Run("default sample escalates", func(t *testing.T) {
		tok, err := token.New(size, 128, "mkv", 20)
		if err != nil {
			t.Fatal(err)
		}
		srv, err := nntptest.Start(allIDs(t, tok)...)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { srv.Close() })
		rep, err := Check(context.Background(), Options{Token: tok, Workers: 4, Dial: srv.Dial})
		if err != nil {
			t.Fatal(err)
		}
		if !rep.Escalated {
			t.Error("not escalated although the sample missed")
		}
		if len(rep.SegmentsLost) != rep.Segments || len(rep.PAR2Lost) != rep.PAR2Parts || rep.PAR2Parts == 0 {
			t.Errorf("lost %d of %d segments and %d of %d PAR2 articles, expected all",
				len(rep.SegmentsLost), rep.Segments, len(rep.PAR2Lost), rep.PAR2Parts)
		}
		if want := rep.Segments + rep.PAR2Parts; rep.BodiesChecked != want {
			t.Errorf("BodiesChecked = %d, expected %d", rep.BodiesChecked, want)
		}
	})
}

func TestSampleSizeBounds(t *testing.T) {
	for _, c := range []struct {
		found int
		rate  float64
		max   int
		want  int
	}{
		{0, DefaultSample, DefaultSampleMax, 0},
		{1, DefaultSample, DefaultSampleMax, 1},
		{50, DefaultSample, DefaultSampleMax, 1},
		{51, DefaultSample, DefaultSampleMax, 2},
		{100, DefaultSample, DefaultSampleMax, 2},
		{1000, DefaultSample, DefaultSampleMax, 20},
		{100_000, DefaultSample, DefaultSampleMax, 500},
		{100_000, 1, DefaultSampleMax, 100_000},
		{100, -1, DefaultSampleMax, 0},
	} {
		if got := sampleSize(c.found, c.rate, c.max); got != c.want {
			t.Errorf("sampleSize(%d, %v, %d) = %d, expected %d", c.found, c.rate, c.max, got, c.want)
		}
	}
}

func TestCancelDuringSampleReturnsZero(t *testing.T) {
	srv, tok := uploaded(t, 900_000, 20, nil)
	articles := len(allIDs(t, tok))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rep, err := Check(ctx, Options{Token: tok, Workers: 2, Dial: srv.Dial, Sample: 1,
		Progress: func(done, total int) {
			if done > articles { // the first body is in
				cancel()
			}
		}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error is %v, expected context.Canceled", err)
	}
	if !empty(rep) {
		t.Errorf("report is %+v, expected the zero value", rep)
	}
}

// A server fault while fetching a body is neither a hit nor a miss (Spec §8.1).
func TestSampleFaultIsAnError(t *testing.T) {
	srv, tok := uploaded(t, 900_000, 0, nil)
	var once sync.Once
	rep, err := Check(context.Background(), Options{Token: tok, Workers: 2, Dial: srv.Dial,
		Progress: func(done, total int) {
			if done == total { // the end of the HEAD pass
				once.Do(func() { srv.FailAll(true) })
			}
		}})
	if err == nil {
		t.Fatal("Check should have failed")
	}
	if !empty(rep) {
		t.Errorf("report is %+v, expected the zero value", rep)
	}
	if len(srv.Fetched()) == 0 {
		t.Error("no body was fetched; the fault did not hit the sample")
	}
}

func TestBodyInHigherGenerationIsNotALoss(t *testing.T) {
	const size, k = 900_000, 2
	only := map[int]uint8{}
	for i := 0; i < 7; i++ {
		if i != k {
			only[i] = 0
		}
	}
	srv, tok := uploaded(t, size, 0, only)
	if tok.NSeg() != 7 {
		t.Fatalf("%d segments, the test needs 7", tok.NSeg())
	}
	post(t, srv, tok, size, map[int]uint8{k: 1})
	srv.Add(tok.SegmentID(k, 0))

	rep, err := Check(context.Background(), Options{Token: tok, Workers: 2, Dial: srv.Dial, Sample: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Complete() || rep.Escalated {
		t.Errorf("report %+v, expected complete without escalation", rep)
	}
	if len(rep.Repaired) != 1 || rep.Repaired[0].Index != k || rep.Repaired[0].Gen != 1 {
		t.Errorf("Repaired = %+v, expected segment %d in generation 1", rep.Repaired, k)
	}
}

// A body that is there but decodes in no generation is as good as gone.
func TestACorruptBodyCountsAsLost(t *testing.T) {
	srv, tok := uploaded(t, 900_000, 0, nil)
	for gen := uint8(0); gen <= source.MaxGen; gen++ {
		id := tok.SegmentID(1, gen)
		srv.Put(id, "Message-ID: "+id+"\r\n\r\nnot yEnc at all")
	}
	rep, err := Check(context.Background(), Options{Token: tok, Workers: 2, Dial: srv.Dial, Sample: 1})
	if err != nil {
		t.Fatalf("a corrupt body is a loss, not an error: %v", err)
	}
	if len(rep.SegmentsLost) != 1 || rep.SegmentsLost[0] != 1 {
		t.Errorf("SegmentsLost = %v, expected [1]", rep.SegmentsLost)
	}
}

// A fault during the escalation discards everything, and the remaining
// workers stop instead of fetching the rest from an ailing server.
func TestEscalationFaultIsAnErrorAndStops(t *testing.T) {
	const workers = 2
	tok, err := token.New(50*131072-1000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := nntptest.Start(allIDs(t, tok)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	var phases atomic.Int32
	var atFlip atomic.Int64
	rep, err := Check(context.Background(), Options{Token: tok, Workers: workers, Dial: srv.Dial,
		Progress: func(done, total int) {
			// The second done == total ends the sample; the escalation follows.
			if done == total && phases.Add(1) == 2 {
				atFlip.Store(int64(len(srv.Fetched())))
				srv.FailAll(true)
			}
		}})
	if err == nil || source.IsMissing(err) {
		t.Fatalf("error is %v, expected a fault", err)
	}
	if !empty(rep) {
		t.Errorf("report is %+v, expected the zero value", rep)
	}
	// Each faulted body walks every generation; only those already in
	// flight may finish.
	if after := len(srv.Fetched()) - int(atFlip.Load()); after > 2*workers*(source.MaxGen+1) {
		t.Errorf("%d ARTICLE requests after the fault; the workers did not stop", after)
	}
}

// A body-less article HEAD still knows was often reposted already; the next
// repost must go one generation above the highest one seen, or the server
// rejects it as a duplicate and the loss stays (Spec §6).
func TestALostBodyKeepsTheGenerationItWasSeenUnder(t *testing.T) {
	only := map[int]uint8{3: 0, 4: 0, 5: 0, 6: 0}
	srv, tok := uploaded(t, 900_000, 0, only)
	if tok.NSeg() != 7 {
		t.Fatalf("%d segments, the test needs 7", tok.NSeg())
	}
	srv.Add(tok.SegmentID(0, 1))                      // reposted once, body gone
	srv.Add(tok.SegmentID(1, 0), tok.SegmentID(1, 2)) // HEAD stops at 0, yet 2 exists
	srv.Add(tok.SegmentID(2, source.MaxGen))          // no generation left

	rep, err := Check(context.Background(), Options{Token: tok, Workers: 2, Dial: srv.Dial, Sample: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.SegmentsLost) != 3 {
		t.Fatalf("SegmentsLost = %v, expected [0 1 2]", rep.SegmentsLost)
	}
	for i, want := range map[uint64]uint8{0: 1, 1: 2, 2: source.MaxGen} {
		if got, ok := rep.SegmentsLostGen[i]; !ok || got != want {
			t.Errorf("segment %d seen under %d/%v, expected generation %d", i, got, ok, want)
		}
	}
	plan := rep.Repost()
	if len(plan.Segments) != 2 || plan.Segments[0] != 2 || plan.Segments[1] != 3 {
		t.Errorf("repost plan %v, expected segment 0 under 2 and 1 under 3", plan.Segments)
	}
	if len(plan.Stuck) != 1 || plan.Stuck[0].Index != 2 || plan.Stuck[0].Gen != source.MaxGen {
		t.Errorf("Stuck = %+v, expected segment 2 in generation %d", plan.Stuck, source.MaxGen)
	}
	if plan.PAR2 != nil {
		t.Errorf("PAR2 plan %v, expected nil without a lost PAR2 article", plan.PAR2)
	}
}

// An article no generation answers for was never seen and goes out under
// generation 1, as before.
func TestAnArticleSeenNowhereIsRepostedUnderGenerationOne(t *testing.T) {
	srv, tok := uploaded(t, 900_000, 0, nil)
	srv.Remove(tok.SegmentID(4, 0))
	rep, err := Check(context.Background(), Options{Token: tok, Workers: 2, Dial: srv.Dial})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rep.SegmentsLostGen[4]; ok {
		t.Errorf("segment 4 has a seen generation, expected none")
	}
	if plan := rep.Repost(); len(plan.Segments) != 1 || plan.Segments[4] != 1 {
		t.Errorf("repost plan %v, expected segment 4 under generation 1", plan.Segments)
	}
}

// NoEscalate keeps a known loss from turning every scheduled check into a
// download of the whole upload.
func TestNoEscalateStopsAtTheSample(t *testing.T) {
	tok, err := token.New(50*131072-1000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := nntptest.Start(allIDs(t, tok)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	rep, err := Check(context.Background(), Options{Token: tok, Workers: 2, Dial: srv.Dial, NoEscalate: true})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Incomplete || rep.Escalated {
		t.Errorf("Incomplete = %v, Escalated = %v; expected true, false", rep.Incomplete, rep.Escalated)
	}
	if len(rep.SegmentsLost) != 1 || rep.BodiesChecked != 1 {
		t.Errorf("lost %v after %d bodies, expected the one sampled", rep.SegmentsLost, rep.BodiesChecked)
	}
	if got, want := len(srv.Fetched()), int(source.MaxGen)+1; got != want {
		t.Errorf("%d ARTICLE requests, expected %d for the one sampled body", got, want)
	}
}

// A sample that did not widen only knows what it hit; With folds in the
// losses a caller already knows, and the cushion follows the union.
func TestWithFoldsKnownLossesIn(t *testing.T) {
	srv, tok := uploaded(t, 900_000, 20, nil)
	srv.Remove(tok.SegmentID(1, 0), tok.SegmentID(3, 0), tok.PAR2ID(0, 0))
	full, err := Check(context.Background(), Options{Token: tok, Workers: 2, Dial: srv.Dial, Sample: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(full.SegmentsLost) != 2 || len(full.PAR2Lost) != 1 {
		t.Fatalf("setup: lost %v and %v", full.SegmentsLost, full.PAR2Lost)
	}
	sampled := full
	sampled.SegmentsLost, sampled.PAR2Lost = []uint64{3}, nil
	sampled.LostBlocks, sampled.LostRecovery, sampled.LostRecoveryBlocks = 0, 0, 0

	got, err := sampled.With(tok, []uint64{1, 3}, []uint64{0})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.SegmentsLost, full.SegmentsLost) || !slices.Equal(got.PAR2Lost, full.PAR2Lost) {
		t.Errorf("lost %v and %v, expected %v and %v", got.SegmentsLost, got.PAR2Lost, full.SegmentsLost, full.PAR2Lost)
	}
	if got.LostBlocks != full.LostBlocks || got.LostRecovery != full.LostRecovery ||
		got.LostRecoveryBlocks != full.LostRecoveryBlocks || full.LostBlocks == 0 {
		t.Errorf("cushion %d/%d/%d, expected %d/%d/%d", got.LostBlocks, got.LostRecovery,
			got.LostRecoveryBlocks, full.LostBlocks, full.LostRecovery, full.LostRecoveryBlocks)
	}
	if len(sampled.SegmentsLost) != 1 {
		t.Error("With changed the report it was called on")
	}
}
