package daemon

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/health"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
)

// widened records NoEscalate for every check the service runs, in order.
type widened struct {
	mu  sync.Mutex
	got []bool
}

func (w *widened) wrap(d *Service) {
	d.check = func(ctx context.Context, o health.Options) (health.Report, error) {
		w.mu.Lock()
		w.got = append(w.got, o.NoEscalate)
		w.mu.Unlock()
		return health.Check(ctx, o)
	}
}

func (w *widened) take() []bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	got := w.got
	w.got = nil
	return got
}

// A known loss without a repost to follow would make every scheduled check
// download the whole upload; a check someone asked for still widens, and the
// second provider's never does, its finding reposting nothing.
func TestOnlyACheckThatMayRepostWidensTheSample(t *testing.T) {
	sc := aftercareScene(t, state.SecondOK)
	w := &widened{}
	w.wrap(sc.d)

	sc.d.aftercareRound(context.Background())
	if got := w.take(); !slices.Equal(got, []bool{true, true}) {
		t.Errorf("scheduled round with AutoRepost off: NoEscalate %v, want first and second set", got)
	}

	if err := sc.d.CheckNow(sc.job.ID); err != nil {
		t.Fatal(err)
	}
	settled(t, sc.d, sc.job.ID)
	if got := w.take(); !slices.Equal(got, []bool{false, true}) {
		t.Errorf("check by hand: NoEscalate %v, want the first widening, the second not", got)
	}

	changed := sc.d.Config()
	changed.Aftercare.AutoRepost = true
	sc.d.Apply(changed)
	sc.check(t)
	if got := w.take(); !slices.Equal(got, []bool{false, true}) {
		t.Errorf("AutoRepost on: NoEscalate %v, want the first widening, the second not", got)
	}
}

// With body checks a loss is often an article whose ID HEAD still knows,
// frequently one reposted under generation 1 already. Posting it under 1
// again is a duplicate the server rejects and the upload counts as sent, so
// the job would loop to MaxReposts (Spec §6).
func TestARepostGoesAboveTheGenerationTheLossWasSeenUnder(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	const size = 400_000
	a, tok := doneJob(t, store, dir, size)
	a.Group, a.From = "alt.binaries.test", "job@example.invalid"
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	poster := func(config.ServerConfig) (upload.Articles, error) { return postInto{srv}, nil }
	if _, err := upload.Run(context.Background(), bytes.NewReader(make([]byte, size)), upload.Options{
		Token: tok, Group: a.Group, From: a.From, Workers: 2, Retries: -1, RetryPause: time.Millisecond,
		Poster: func() (upload.Articles, error) { return poster(config.ServerConfig{}) },
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	srv.Remove(tok.SegmentID(0, 0))
	srv.Add(tok.SegmentID(0, 1)) // an earlier repost, its body gone since

	d.SetReader(readFrom(srv))
	d.poster = poster
	d.bodySample = 1
	changed := d.Config()
	changed.Aftercare.AutoRepost = true
	d.Apply(changed)

	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if a.Reposts != 1 {
		t.Fatalf("Reposts = %d, want 1", a.Reposts)
	}
	if !srv.Has(tok.SegmentID(0, 2)) {
		t.Error("segment 0 was not reposted under generation 2")
	}
	rep, err := health.Check(context.Background(), health.Options{Token: tok, Dial: srv.Dial, Sample: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Complete() {
		t.Errorf("after the repost lost %v, expected nothing", rep.SegmentsLost)
	}
}

// An article already seen under the last generation has none left above it;
// wrapping round to generation 0 would post a duplicate.
func TestARepostReportsALossWithNoGenerationLeft(t *testing.T) {
	d, _, _, a, _ := repostScene(t)
	tok, err := token.ParseToken(a.Token)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	for i := int64(0); i < tok.NSeg(); i++ {
		srv.Add(tok.SegmentID(uint64(i), source.MaxGen)) // every body gone
	}
	d.SetReader(readFrom(srv))
	d.bodySample = 1
	posted := 0
	d.poster = func(config.ServerConfig) (upload.Articles, error) {
		posted++
		return postInto{srv}, nil
	}

	if err := d.CheckJob(context.Background(), a); err == nil {
		t.Fatal("CheckJob reported no error although nothing could be reposted")
	}
	if posted != 0 || a.Reposts != 0 || a.RepostError == "" {
		t.Errorf("%d posters dialled, Reposts %d, RepostError %q; want none, 0 and a reason",
			posted, a.Reposts, a.RepostError)
	}
}

// sampled makes every check return an Incomplete report that lost only the
// given segments; each call takes the next list, the last one repeating.
func sampled(d *Service, tok token.Token, hits ...[]uint64) {
	var mu sync.Mutex
	n := 0
	d.check = func(context.Context, health.Options) (health.Report, error) {
		mu.Lock()
		defer mu.Unlock()
		h := hits[min(n, len(hits)-1)]
		n++
		return health.Report{Segments: int(tok.NSeg()), SegmentsLost: h, Incomplete: len(h) > 0}, nil
	}
}

// knownLoss acknowledges a repost_off finding of the given segments, 1 and 3
// without any.
func knownLoss(t *testing.T, sc *redScene, segs ...uint64) {
	t.Helper()
	if len(segs) == 0 {
		segs = []uint64{1, 3}
	}
	sc.write(t, func(a *state.Job) {
		a.LastCheck = time.Now().Add(-time.Hour)
		a.SegmentsMissing, a.Repairable, a.FindingsKnown = len(segs), "source", true
		a.LostSegments = state.RangesOf(segs)
		a.AckAt = time.Now().Add(-time.Hour)
		a.AckOf = Fingerprint(a)
	})
}

// Samples that hit different parts of a known loss must not read as a new
// finding each round, or every acknowledgement would be void by the next.
func TestASampleWithinAKnownLossKeepsTheAcknowledgement(t *testing.T) {
	sc := newRedScene(t)
	tok, err := token.ParseToken(sc.job.Token)
	if err != nil {
		t.Fatal(err)
	}
	knownLoss(t, sc)
	sampled(sc.d, tok, []uint64{1}, []uint64{3})
	for round := 1; round <= 2; round++ {
		got := sc.check(t)
		if c, r := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Grey {
			t.Errorf("round %d: colour %s/%s, want grey", round, c, r.Kind)
		}
		if got.SegmentsMissing != 2 || !slices.Equal(got.LostSegments.Indexes(), []uint64{1, 3}) {
			t.Errorf("round %d: %d missing at %v, want the known 2 at [1 3]",
				round, got.SegmentsMissing, got.LostSegments.Indexes())
		}
	}
	if n := len(sc.hook.all()); n != 0 {
		t.Errorf("%d red notices, want none", n)
	}
}

func TestASampleThatFindsANewLossCounts(t *testing.T) {
	sc := newRedScene(t)
	tok, err := token.ParseToken(sc.job.Token)
	if err != nil {
		t.Fatal(err)
	}
	knownLoss(t, sc)
	sampled(sc.d, tok, []uint64{5})
	got := sc.check(t)
	if c, r := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Red || r.Kind != "repost_off" {
		t.Errorf("colour %s/%s, want red repost_off", c, r.Kind)
	}
	if got.SegmentsMissing != 3 || !slices.Equal(got.LostSegments.Indexes(), []uint64{1, 3, 5}) {
		t.Errorf("%d missing at %v, want 3 at [1 3 5]", got.SegmentsMissing, got.LostSegments.Indexes())
	}
	if n := len(sc.hook.all()); n != 1 {
		t.Errorf("%d red notices, want 1", n)
	}
}

func TestASecondSampleWithinAKnownLossKeepsTheAcknowledgement(t *testing.T) {
	sc := aftercareScene(t, state.SecondProblem)
	tok, err := token.ParseToken(sc.job.Token)
	if err != nil {
		t.Fatal(err)
	}
	sc.job.SecondMissing = 2
	sc.job.SecondLostSegments = state.RangesOf([]uint64{1, 3})
	sc.job.SecondFindingsKnown = true
	sc.job.LastCheck, sc.job.Repairable, sc.job.FindingsKnown = t0, "source", true
	sc.job.AckOf = Fingerprint(sc.job)
	if err := sc.store.Write(sc.job); err != nil {
		t.Fatal(err)
	}
	// Calls alternate: the first provider holds everything, the second's
	// sample hits one of the known two.
	sampled(sc.d, tok, nil, []uint64{1}, nil, []uint64{3})
	for round := 1; round <= 2; round++ {
		got := sc.check(t)
		if c, r := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Grey {
			t.Errorf("round %d: colour %s/%s, want grey", round, c, r.Kind)
		}
		if got.SecondMissing != 2 {
			t.Errorf("round %d: SecondMissing %d, want the known 2", round, got.SecondMissing)
		}
	}
	if ns := sc.d.takeRed(); len(ns) != 0 {
		t.Errorf("%d red notices settled, want none", len(ns))
	}
}

// One lost body is missed by nearly every sample. A scheduled round that may
// not widen must not take that miss for a recovery, or the upload flaps
// between green and red and every return to red notifies again.
func TestASampleThatMissesAKnownLossKeepsIt(t *testing.T) {
	sc := newRedScene(t)
	tok, err := token.ParseToken(sc.job.Token)
	if err != nil {
		t.Fatal(err)
	}
	knownLoss(t, sc, 1)
	sampled(sc.d, tok, nil, nil, []uint64{1})
	for round := 1; round <= 3; round++ {
		got := sc.check(t)
		if c, r := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Grey {
			t.Errorf("round %d: colour %s/%s, want grey", round, c, r.Kind)
		}
		if got.SegmentsMissing != 1 || !slices.Equal(got.LostSegments.Indexes(), []uint64{1}) {
			t.Errorf("round %d: %d missing at %v, want the known 1 at [1]",
				round, got.SegmentsMissing, got.LostSegments.Indexes())
		}
	}
	if n := len(sc.hook.all()); n != 0 {
		t.Errorf("%d red notices, want none", n)
	}
}

// A check someone asked for widens, so finding nothing there is a finding.
func TestAWidenedCheckClearsAKnownLoss(t *testing.T) {
	sc := newRedScene(t)
	tok, err := token.ParseToken(sc.job.Token)
	if err != nil {
		t.Fatal(err)
	}
	knownLoss(t, sc, 1)
	sampled(sc.d, tok, nil)
	if err := sc.d.CheckNow(sc.job.ID); err != nil {
		t.Fatal(err)
	}
	got := settled(t, sc.d, sc.job.ID)
	if got.SegmentsMissing != 0 || got.LostSegments != nil {
		t.Errorf("%d missing at %v, want the loss cleared", got.SegmentsMissing, got.LostSegments)
	}
	if c, r := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Green {
		t.Errorf("colour %s/%s, want green", c, r.Kind)
	}
}

func TestASecondSampleThatMissesAKnownLossKeepsIt(t *testing.T) {
	sc := aftercareScene(t, state.SecondProblem)
	tok, err := token.ParseToken(sc.job.Token)
	if err != nil {
		t.Fatal(err)
	}
	sc.job.SecondMissing = 1
	sc.job.SecondLostSegments = state.RangesOf([]uint64{1})
	sc.job.SecondFindingsKnown = true
	sc.job.LastCheck, sc.job.Repairable, sc.job.FindingsKnown = t0, "source", true
	sc.job.AckOf = Fingerprint(sc.job)
	if err := sc.store.Write(sc.job); err != nil {
		t.Fatal(err)
	}
	// Calls alternate between the first provider, which holds everything,
	// and the second, whose sample misses the loss twice and then hits it.
	sampled(sc.d, tok, nil, nil, nil, nil, nil, []uint64{1})
	for round := 1; round <= 3; round++ {
		got := sc.check(t)
		if c, r := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Grey {
			t.Errorf("round %d: colour %s/%s, want grey", round, c, r.Kind)
		}
		if got.SecondMissing != 1 {
			t.Errorf("round %d: SecondMissing %d, want the known 1", round, got.SecondMissing)
		}
	}
	if ns := sc.d.takeRed(); len(ns) != 0 {
		t.Errorf("%d red notices settled, want none", len(ns))
	}
}
