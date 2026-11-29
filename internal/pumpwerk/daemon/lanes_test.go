package daemon

import (
	"context"
	"errors"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
)

// fakeClock is a clock the test moves.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// withPAR2 turns the recovery share back on that setup turns off: the
// pause must leave the PAR2 set as it would have been.
func withPAR2(d *Service) {
	cfg := d.Config()
	cfg.Upload.Recovery = 10
	d.Apply(cfg)
}

// posted is every message id with the hash of its body: the ids come from
// the token alone, the bodies carry the data and the PAR2 set.
func (h *fakeServer) posted() map[string][32]byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return maps.Clone(h.bodies)
}

// bigSource is large enough that a pause after a few articles leaves most
// of the job open; a job that ends before the pause holds proves nothing.
const bigSource = 4_000_000

func TestPausingMidRunPostsEveryArticleOnce(t *testing.T) {
	// The reference: the same file, uploaded without a pause.
	plain := newFakeServer()
	d0, _, dir0 := setup(t, plain)
	withPAR2(d0)
	ctx0, cancel0 := context.WithCancel(context.Background())
	defer cancel0()
	start(t, d0, ctx0, false)
	ref, _ := d0.Enqueue(sourceFile(t, dir0, bigSource))
	want := waitFor(t, d0, state.Done, ref.ID)

	// The same job, token given, so every message id must come out the
	// same — paused in the middle for a while.
	h := newFakeServer()
	h.holdAfter = 5
	h.release = make(chan struct{})
	d, store, dir := setup(t, h)
	withPAR2(d)
	src := sourceFile(t, dir, bigSource)
	// NSeg and NPar2 come with the token: tokenFor derives them only when
	// it makes a new one.
	job := &state.Job{ID: "20261017-090000-aaaaaa", Source: src, Size: bigSource, Status: state.Pending,
		Group: want.Group, From: want.From, Token: want.Token, NSeg: want.NSeg, NPar2: want.NPar2,
		Created: time.Now().UTC()}
	if err := store.Write(job); err != nil {
		t.Fatal(err)
	}
	if err := d.Resume(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	for i := 0; i < 300 && h.count() < 5; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	d.Pause()
	close(h.release)
	atTheGate(t, d, 2)
	held := h.count()
	time.Sleep(300 * time.Millisecond)
	if h.count() != held {
		t.Fatalf("%d articles went out during the pause", h.count()-held)
	}
	if held >= want.NSeg+want.NPar2 {
		t.Fatalf("all %d articles were out before the pause held", held)
	}
	d.Continue()
	got := waitFor(t, d, state.Done, job.ID)
	if got.NSeg != want.NSeg || got.NPar2 != want.NPar2 || h.count() != got.NSeg+got.NPar2 {
		t.Errorf("%d articles for %d+%d; without a pause %d+%d", h.count(), got.NSeg, got.NPar2, want.NSeg, want.NPar2)
	}
	if a, b := h.posted(), plain.posted(); len(a) == 0 || !maps.Equal(a, b) {
		t.Errorf("the run with a pause posted other articles than the one without (Spec §6): %d against %d", len(a), len(b))
	}
	// count is distinct ids: a second send answers 441 and shows only here.
	if n := h.sent(); n != got.NSeg+got.NPar2 {
		t.Errorf("%d posts for %d articles", n, got.NSeg+got.NPar2)
	}
}

// atTheGate waits until n lanes stand at the pause, each with its wait's
// start taken: moving the clock before that is a race.
func atTheGate(t *testing.T, d *Service, n int) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if d.atGate.Load() == int32(n) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%d lanes at the pause, want %d", d.atGate.Load(), n)
}

// sent is every POST the server saw, a repeated one included.
func (h *fakeServer) sent() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seen
}

func TestNoArticleSlipsIntoASecondPause(t *testing.T) {
	h := newFakeServer()
	h.holdAfter = 3
	h.release = make(chan struct{})
	d, _, dir := setup(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	// Larger still: articles go out in the short runs between the pauses.
	a, _ := d.Enqueue(sourceFile(t, dir, 8*bigSource))
	for i := 0; i < 300 && h.count() < 3; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	d.Pause()
	close(h.release)
	for i := 0; i < 20; i++ {
		d.Continue()
		d.Pause()
	}
	atTheGate(t, d, 2)
	n := h.count()
	time.Sleep(300 * time.Millisecond)
	if h.count() != n {
		t.Errorf("%d articles went out while paused", h.count()-n)
	}
	if got, _ := d.store.Read(a.ID); got.Status == state.Done {
		t.Error("the job ran to its end through the pauses")
	}
}

func TestCancelDuringAPauseFreesEveryLane(t *testing.T) {
	h := newFakeServer()
	h.holdAfter = 3
	h.release = make(chan struct{})
	d, _, dir := setup(t, h) // two connections
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	a, _ := d.Enqueue(sourceFile(t, dir, bigSource))
	for i := 0; i < 300 && h.count() < 3; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	d.Pause()
	close(h.release)
	atTheGate(t, d, 2)
	d.lanes.mu.Lock()
	taken := 0
	for _, s := range d.lanes.slots {
		if s.used {
			taken++
		}
	}
	d.lanes.mu.Unlock()
	if taken != 2 {
		t.Fatalf("%d slots taken while the upload stands at the pause, want 2", taken)
	}
	d.Cancel(a.ID)
	waitFor(t, d, state.Stopped, a.ID)
	for i, l := range d.Lanes() {
		if l.Busy {
			t.Errorf("lane %d still busy", i)
		}
	}
	d.lanes.mu.Lock()
	defer d.lanes.mu.Unlock()
	for i, s := range d.lanes.slots {
		if s.used {
			t.Errorf("slot %d still taken", i)
		}
	}
}

// deadAfterPause hands out connections that fail their first post after
// the clock moved past the redial bound, as a server drops an idle line.
type deadAfterPause struct {
	*fakeServer
	clock  *fakeClock
	dials  int
	mu     sync.Mutex
	onDial func(n int) // called with the dial's number, before it returns
}

func (p *deadAfterPause) conn(c config.ServerConfig) (upload.Articles, error) {
	p.mu.Lock()
	p.dials++
	n := p.dials
	p.mu.Unlock()
	if p.onDial != nil {
		p.onDial(n)
	}
	return &staleConn{inner: &fakeServerConn{h: p.fakeServer}, clock: p.clock, born: p.clock.now()}, nil
}

type staleConn struct {
	inner upload.Articles
	clock *fakeClock
	born  time.Time
}

func (c *staleConn) Close() error { return nil }
func (c *staleConn) Post(a string) (string, error) {
	if c.clock.now().Sub(c.born) > redialAfter {
		return "", errors.New("connection reset by peer")
	}
	return c.inner.Post(a)
}

func TestALongPauseRedialsWithoutSpendingAnAttempt(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)}
	p := &deadAfterPause{fakeServer: newFakeServer(), clock: clock}
	p.holdAfter = 3
	p.release = make(chan struct{})
	d, _, dir := setup(t, p.fakeServer)
	d.poster = p.conn
	d.clock = clock.now
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false) // Upload.Retries = -1: one failed post fails the job
	a, _ := d.Enqueue(sourceFile(t, dir, bigSource))
	for i := 0; i < 300 && p.count() < 3; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	d.Pause()
	close(p.release)
	atTheGate(t, d, 2)
	clock.add(time.Minute)
	d.Continue()
	got := waitFor(t, d, state.Done, a.ID)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.dials != 4 {
		t.Errorf("%d dials, want 2 and one redial for each", p.dials)
	}
	if p.count() != got.NSeg || p.sent() != got.NSeg {
		t.Errorf("%d articles in %d posts for %d segments", p.count(), p.sent(), got.NSeg)
	}
}

// A redial can take seconds against a real server. A pause pressed during
// it must hold the article the lane was about to send.
func TestAPauseDuringTheRedialHoldsTheArticle(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)}
	p := &deadAfterPause{fakeServer: newFakeServer(), clock: clock}
	p.holdAfter = 3
	p.release = make(chan struct{})
	d, _, dir := setup(t, p.fakeServer)
	d.poster = p.conn
	d.clock = clock.now
	// Each lane's redial pauses, but only once both lanes are dialling: a
	// lane still at the gate when the other pauses would carry its long
	// hold into the second pause and redial after it, pausing once more.
	var redialling sync.WaitGroup
	redialling.Add(2)
	p.onDial = func(n int) {
		if n == 3 || n == 4 {
			redialling.Done()
			redialling.Wait()
			d.Pause() // a second pause keeps its since
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	a, _ := d.Enqueue(sourceFile(t, dir, bigSource))
	for i := 0; i < 300 && p.count() < 3; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	d.Pause()
	close(p.release)
	atTheGate(t, d, 2)
	clock.add(time.Minute)
	n := p.sent()
	d.Continue()
	for i := 0; ; i++ {
		p.mu.Lock()
		dials := p.dials
		p.mu.Unlock()
		if paused, _ := d.Paused(); paused && dials == 4 && d.atGate.Load() == 2 {
			break
		}
		if i == 500 {
			t.Fatal("the redial never happened, or a lane did not come back to the gate")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := p.sent(); got != n {
		t.Fatalf("%d articles went out after a pause pressed during the redial", got-n)
	}
	d.Continue()
	got := waitFor(t, d, state.Done, a.ID)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.dials != 4 {
		t.Errorf("%d dials, want 2 and one redial for each; the short second pause needs none", p.dials)
	}
	if p.sent() != got.NSeg {
		t.Errorf("%d posts for %d segments", p.sent(), got.NSeg)
	}
}

func TestLanesKeepTheirSlotAcrossARedial(t *testing.T) {
	d, _, _ := setup(t, newFakeServer())
	dial := d.dial(context.Background(), d.Config())
	a, _ := dial()
	b, _ := dial()
	a.Close()
	c, _ := dial()
	if c.(*lane).slot != 0 || b.(*lane).slot != 1 {
		t.Errorf("slots %d, %d — a new connection takes the lowest free one", c.(*lane).slot, b.(*lane).slot)
	}
}

func TestLanesFollowTheConnectionCount(t *testing.T) {
	d, _, _ := setup(t, newFakeServer()) // two connections
	if n := len(d.Lanes()); n != 2 {
		t.Fatalf("%d lanes, want 2", n)
	}
	cfg := d.Config()
	cfg.Server.Connections = 5
	d.Apply(cfg)
	if n := len(d.Lanes()); n != 5 {
		t.Errorf("%d lanes after raising the count, want 5", n)
	}
}

func TestALaneMeasuresItsArticle(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)}
	d, _, _ := setup(t, newFakeServer())
	d.clock = clock.now
	l := d.lanes
	i := l.take()
	l.start(i, 400_000, clock.now())
	clock.add(500 * time.Millisecond)
	l.done(i, 400_000, clock.now(), true)
	l.start(i, 400_000, clock.now())
	clock.add(100 * time.Millisecond)
	got := d.Lanes()[i]
	if !got.Busy || got.Elapsed != 100*time.Millisecond || got.Expected != 500*time.Millisecond {
		t.Errorf("%+v, want busy, 100ms in, 500ms expected", got)
	}
}
