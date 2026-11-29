package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/state"
)

func TestAPausedServiceStartsNoJob(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	if err := d.Pause(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	a, err := d.Enqueue(sourceFile(t, dir, 200_000))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if st := d.Status(); st.Current != nil || h.count() != 0 || !st.Paused {
		t.Fatalf("paused, yet %+v with %d articles", st, h.count())
	}
	if err := d.Continue(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, d, state.Done, a.ID)
}

func TestPauseAndContinueAreIdempotent(t *testing.T) {
	d, _, _ := setup(t, newFakeServer())
	d.Pause()
	_, since := d.Paused()
	time.Sleep(10 * time.Millisecond)
	d.Pause()
	if _, again := d.Paused(); !again.Equal(since) {
		t.Errorf("a second pause moved since from %v to %v", since, again)
	}
	if err := d.Continue(); err != nil {
		t.Fatal(err)
	}
	if err := d.Continue(); err != nil {
		t.Errorf("a second continue: %v", err)
	}
	if p, _ := d.Paused(); p {
		t.Error("still paused")
	}
}

func TestThePauseSurvivesARestart(t *testing.T) {
	d, _, _ := setup(t, newFakeServer())
	d.Pause()
	_, since := d.Paused()
	d = restart(t, d)
	if p, again := d.Paused(); !p || !again.Equal(since) {
		t.Errorf("after the restart paused %v since %v, want true since %v", p, again, since)
	}
	d.Continue()
	if _, err := os.Stat(filepath.Join(d.store.Dir(), "pause.json")); !os.IsNotExist(err) {
		t.Errorf("pause.json still there after continue: %v", err)
	}
	d = restart(t, d)
	if p, _ := d.Paused(); p {
		t.Error("paused again after a restart that followed continue")
	}
}

func TestAnUnreadablePauseFileStartsPaused(t *testing.T) {
	d, _, _ := setup(t, newFakeServer())
	os.WriteFile(filepath.Join(d.store.Dir(), "pause.json"), []byte("{"), 0o600)
	d = restart(t, d)
	if p, _ := d.Paused(); !p {
		t.Error("an unreadable pause.json must mean paused: posted articles cannot be taken back")
	}
}

func TestAFailedPauseWriteStillPauses(t *testing.T) {
	d, _, _ := setup(t, newFakeServer())
	// A directory where the file should go makes the atomic write fail.
	os.Mkdir(filepath.Join(d.store.Dir(), "pause.json"), 0o700)
	if err := d.Pause(); err == nil {
		t.Error("the failed write was not reported")
	}
	if p, _ := d.Paused(); !p {
		t.Error("a failed write must not undo the pause")
	}
}

func TestPauseAndContinueSignal(t *testing.T) {
	d, _, _ := setup(t, newFakeServer())
	for _, step := range []func() error{d.Pause, d.Continue} {
		ch := d.Changed()
		step()
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatal("no change signalled")
		}
	}
}

func TestAShutdownDuringAPauseKeepsTheJobFirstAndHeld(t *testing.T) {
	h := newFakeServer()
	h.holdAfter = 2
	h.release = make(chan struct{})
	d, _, dir := setup(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	start(t, d, ctx, false)
	a, _ := d.Enqueue(sourceFile(t, dir, 800_000))
	for i := 0; i < 300 && h.count() < 2; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	d.Pause()
	close(h.release) // the held articles arrive; the next ones wait at the gate
	cancel()         // the graceful stop
	waitFor(t, d, state.Pending, a.ID)
	d = restart(t, d)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	start(t, d, ctx2, false)
	time.Sleep(300 * time.Millisecond)
	if q := d.Queue(); len(q) == 0 || q[0] != a.ID || d.Status().Current != nil {
		t.Fatalf("queue %v, current %+v — the job must wait first, paused", q, d.Status().Current)
	}
	d.Continue()
	waitFor(t, d, state.Done, a.ID)
}
