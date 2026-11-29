package daemon

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestTheRunClockLeavesPausesOut(t *testing.T) {
	t0 := time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)
	r := runClock{start: t0}
	r.pause(t0.Add(10 * time.Second))
	r.cont(t0.Add(70 * time.Second))
	if got := r.active(t0.Add(100 * time.Second)); got != 40*time.Second {
		t.Errorf("active %v, want 40s", got)
	}
	r.pause(t0.Add(100 * time.Second))
	if got := r.active(t0.Add(160 * time.Second)); got != 40*time.Second {
		t.Errorf("active during a pause %v, want 40s", got)
	}
}

func TestEstimates(t *testing.T) {
	t0 := time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)
	in := estimateIn{
		now: t0.Add(100 * time.Second), run: &runClock{start: t0, posted: 1000},
		size: 1_000_000_000, posted: 1000, total: 4000,
		queue: []int64{2_000_000_000, 500_000_000},
	}
	got := estimate(in)
	// 1000 of 4000 articles in 100 s: 300 s left; R = 250 MB / 100 s.
	if got.file != 300*time.Second {
		t.Errorf("file %v, want 300s", got.file)
	}
	if got.rows[0] != 800*time.Second || got.rows[1] != 200*time.Second {
		t.Errorf("rows %v, want [800s 200s]", got.rows)
	}
	if got.queue != 1300*time.Second {
		t.Errorf("queue %v, want 1300s", got.queue)
	}
	if got.rate != 2_500_000 {
		t.Errorf("rate %v, want 2.5e6", got.rate)
	}
}

func TestNoEstimateBeforeThirtySecondsAndTwentyArticles(t *testing.T) {
	t0 := time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		secs   int
		posted int
	}{{29, 1000}, {300, 19}} {
		got := estimate(estimateIn{now: t0.Add(time.Duration(c.secs) * time.Second),
			run: &runClock{start: t0, posted: c.posted}, size: 1e9, posted: c.posted, total: 4000,
			queue: []int64{1e9}})
		if got.file != 0 || got.queue != 0 || got.rows[0] != 0 {
			t.Errorf("%d s, %d articles: %+v — no estimate yet", c.secs, c.posted, got)
		}
	}
}

func TestWithoutAJobTheQueueTakesTheLastRate(t *testing.T) {
	got := estimate(estimateIn{lastRate: 1_000_000, queue: []int64{60_000_000}})
	if got.rows[0] != time.Minute || got.queue != time.Minute {
		t.Errorf("%+v, want a minute", got)
	}
	none := estimate(estimateIn{queue: []int64{60_000_000}})
	if none.rows[0] != 0 || none.queue != 0 {
		t.Errorf("%+v — after a restart there is no rate", none)
	}
}

func TestEstimatesNeverGoNegativeOrInfinite(t *testing.T) {
	t0 := time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)
	for _, in := range []estimateIn{
		{now: t0, run: &runClock{start: t0}, total: 0},
		{now: t0.Add(-time.Hour), run: &runClock{start: t0, posted: 50}, size: 1e9, posted: 50, total: 100},
		{now: t0.Add(time.Hour), run: &runClock{start: t0, posted: 50}, size: 0, posted: 50, total: 100, queue: []int64{1e9}},
		{now: t0.Add(time.Hour), run: &runClock{start: t0, posted: 200}, size: 1e9, posted: 200, total: 100},
	} {
		got := estimate(in)
		for _, d := range append([]time.Duration{got.file, got.queue}, got.rows...) {
			if d < 0 || d == math.MaxInt64 {
				t.Errorf("%+v gave %v", in, d)
			}
		}
		if math.IsInf(got.rate, 0) || math.IsNaN(got.rate) {
			t.Errorf("%+v gave rate %v", in, got.rate)
		}
	}
}

func TestStatusCarriesTheEstimates(t *testing.T) {
	h := newFakeServer()
	h.holdAfter = 30
	h.release = make(chan struct{})
	d, _, dir := setup(t, h)
	clock := &fakeClock{t: time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)}
	d.Freeze(clock.now())
	d.clock = clock.now
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	d.Enqueue(sourceFile(t, dir, 6_000_000)) // articles are ~115 kB: more than the 30 held
	for i := 0; i < 300 && h.count() < 30; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if st := d.Status(); st.FileETA != 0 || !st.RunningSince.Equal(clock.now()) {
		t.Fatalf("%+v: no estimate at second 0, running since the frozen start", st)
	}
	clock.add(time.Minute)
	if st := d.Status(); st.FileETA <= 0 {
		t.Errorf("no file estimate after a minute and 30 articles: %+v", st)
	}
	close(h.release)
}
