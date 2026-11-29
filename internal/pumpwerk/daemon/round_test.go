package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
)

// roundScene is n done jobs, none checked yet, at an upload server that
// holds every article of each.
type roundScene struct {
	d     *Service
	store *state.Store
	jobs  []*state.Job
	ids   [][]string
	srv   *nntptest.Server
}

func newRoundScene(t *testing.T, n int) *roundScene {
	t.Helper()
	d, store, _ := setup(t, newFakeServer())
	sc := &roundScene{d: d, store: store}
	var all []string
	for i := 0; i < n; i++ {
		a, tok := doneJob(t, store, t.TempDir(), 100_000+i*1000) // a source each
		ids := segmentIDs(tok)
		sc.jobs = append(sc.jobs, a)
		sc.ids = append(sc.ids, ids)
		all = append(all, ids...)
	}
	sc.srv = startServer(t, all...)
	d.SetReader(readFrom(sc.srv))
	return sc
}

func (sc *roundScene) checked(t *testing.T) int {
	t.Helper()
	n := 0
	for _, a := range sc.jobs {
		got, err := sc.store.Read(a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !got.LastCheck.IsZero() {
			n++
		}
	}
	return n
}

func TestARoundChecksEveryDueUpload(t *testing.T) {
	sc := newRoundScene(t, 5)
	sc.d.aftercareRound(context.Background())
	if n := sc.checked(t); n != 5 {
		t.Fatalf("%d of 5 due uploads checked in one round", n)
	}
}

// docs/pumpwerk-aftercare-design.md §5: never beside an upload; the round an
// upload interrupts goes on at the next tick.
func TestARoundStopsForAnUpload(t *testing.T) {
	sc := newRoundScene(t, 5)
	calls := 0
	sc.d.beforeCheckLock = func() {
		calls++
		if calls == 2 { // the upload starts while the second check is under way
			sc.d.mu.Lock()
			sc.d.current = &state.Job{ID: "20261025-120000-aaaaaa"}
			sc.d.mu.Unlock()
		}
	}
	sc.d.aftercareRound(context.Background())
	if n := sc.checked(t); n != 2 {
		t.Fatalf("%d checked, want 2: the round must stop once an upload runs", n)
	}
	sc.d.aftercareRound(context.Background())
	if n := sc.checked(t); n != 2 {
		t.Fatalf("%d checked beside a running upload", n)
	}
	sc.d.mu.Lock()
	sc.d.current = nil
	sc.d.mu.Unlock()
	sc.d.aftercareRound(context.Background())
	if n := sc.checked(t); n != 5 {
		t.Fatalf("%d checked after the upload, want the rest at the next tick", n)
	}
}

// docs/pumpwerk-aftercare-design.md §1, waiting for the 24 hours: a repost
// is checked again once the 24 hours are over, not after the weekly interval.
func TestARepostIsCheckedAgainAfter24Hours(t *testing.T) {
	d, _, _ := setup(t, newFakeServer())
	now := t0
	week := 168 * time.Hour
	cfg := d.Config()
	cfg.Aftercare.AutoRepost, cfg.Aftercare.MaxReposts = true, 3
	reposted := func(ago, checkedAgo time.Duration, mut func(*state.Job)) *state.Job {
		j := &state.Job{Status: state.Done, SegmentsMissing: 2, Repairable: "source",
			Reposts: 1, LastRepost: now.Add(-ago), LastCheck: now.Add(-checkedAgo)}
		if mut != nil {
			mut(j)
		}
		return j
	}
	cases := []struct {
		name string
		job  *state.Job
		cfg  func(*config.Config)
		due  bool
	}{
		{"24 hours over", reposted(25*time.Hour, 24*time.Hour+30*time.Minute, nil), nil, true},
		{"exactly 24 hours", reposted(24*time.Hour, 23*time.Hour, nil), nil, true},
		{"24 hours not over", reposted(23*time.Hour, 22*time.Hour, nil), nil, false},
		{"checked since", reposted(26*time.Hour, time.Hour, nil), nil, false},
		{"nothing missing", reposted(25*time.Hour, 24*time.Hour+30*time.Minute,
			func(j *state.Job) { j.SegmentsMissing = 0 }), nil, false},
		{"source gone", reposted(25*time.Hour, 24*time.Hour+30*time.Minute,
			func(j *state.Job) { j.Repairable = "par2" }), nil, false},
		{"cap reached", reposted(25*time.Hour, 24*time.Hour+30*time.Minute,
			func(j *state.Job) { j.Reposts = 3 }), nil, false},
		{"repost off", reposted(25*time.Hour, 24*time.Hour+30*time.Minute, nil),
			func(c *config.Config) { c.Aftercare.AutoRepost = false }, false},
		{"par2 parts only", reposted(25*time.Hour, 24*time.Hour+30*time.Minute,
			func(j *state.Job) { j.SegmentsMissing, j.PAR2Missing = 0, 1 }), nil, true},
	}
	for _, c := range cases {
		cc := cfg
		if c.cfg != nil {
			c.cfg(&cc)
		}
		if got := d.dueForAftercare(c.job, now, week, cc); got != c.due {
			t.Errorf("%s: due %v, want %v", c.name, got, c.due)
		}
	}

	// And the round acts on it.
	sc := newRoundScene(t, 1)
	on := sc.d.Config()
	on.Aftercare.AutoRepost = true
	sc.d.Apply(on)
	checkedBefore := time.Now().UTC().Add(-24*time.Hour - 30*time.Minute)
	a, err := sc.store.Read(sc.jobs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	a.SegmentsMissing, a.Repairable, a.Reposts = 1, "source", 1
	a.LastRepost, a.LastCheck = time.Now().UTC().Add(-25*time.Hour), checkedBefore
	if err := sc.store.Write(a); err != nil {
		t.Fatal(err)
	}
	sc.d.aftercareRound(context.Background())
	got, err := sc.store.Read(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.LastCheck.After(checkedBefore) || got.SegmentsMissing != 0 {
		t.Errorf("LastCheck %v, missing %d: the round did not check the reposted upload", got.LastCheck, got.SegmentsMissing)
	}
}

func TestRoundNoticesArriveTogether(t *testing.T) {
	sc := newRoundScene(t, 3)
	hook := &hookRec{}
	sc.d.SetOnRed(hook.f)
	sc.srv.Remove(sc.ids[0][0])
	sc.srv.Remove(sc.ids[2][0]) // automatic repost is off: both turn red
	sc.d.aftercareRound(context.Background())
	calls := hook.all()
	if len(calls) != 1 || len(calls[0]) != 2 {
		t.Fatalf("hook calls %v, want one with both uploads", calls)
	}
	for _, n := range calls[0] {
		if n.Reason.Kind != "repost_off" {
			t.Errorf("notice %+v", n)
		}
	}
}

// A round over many uploads takes hours; its notices go out at least every
// 15 minutes, not only at its end (docs/pumpwerk-aftercare-design.md §9).
func TestALongRoundFlushesItsNoticesEvery15Minutes(t *testing.T) {
	sc := newRoundScene(t, 3)
	hook := &hookRec{}
	sc.d.SetOnRed(hook.f)
	sc.srv.Remove(sc.ids[0][0])
	sc.srv.Remove(sc.ids[2][0])
	now := time.Now()
	sc.d.clock = func() time.Time { return now }
	calls := 0
	var before3 int
	sc.d.beforeCheckLock = func() {
		switch calls++; calls {
		case 2:
			now = now.Add(16 * time.Minute)
		case 3:
			before3 = len(hook.all())
		}
	}
	sc.d.aftercareRound(context.Background())
	if before3 != 1 {
		t.Errorf("%d hook calls before the third check, want 1: the first red waited past 15 minutes", before3)
	}
	got := hook.all()
	if len(got) != 2 || len(got[0]) != 1 || len(got[1]) != 1 {
		t.Errorf("hook calls %v, want two with one notice each", got)
	}
}
