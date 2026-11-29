package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/state"
)

func enqueueN(t *testing.T, d *Service, dir string, names ...string) []string {
	t.Helper()
	var ids []string
	for _, n := range names {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, make([]byte, 1000), 0o600); err != nil {
			t.Fatal(err)
		}
		a, err := d.Enqueue(p)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	return ids
}

func restart(t *testing.T, d *Service) *Service {
	t.Helper()
	again := New(d.Config(), d.store, d.poster, d.log)
	if err := again.Resume(); err != nil {
		t.Fatal(err)
	}
	return again
}

func writeQueue(t *testing.T, d *Service, ids ...string) {
	t.Helper()
	b, _ := json.Marshal(ids)
	if err := os.WriteFile(filepath.Join(d.store.Dir(), "queue.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTheQueueSurvivesARestart(t *testing.T) {
	d, _, dir := setup(t, newFakeServer())
	ids := enqueueN(t, d, dir, "a.mkv", "b.mkv", "c.mkv")
	if err := d.Move(ids[2], 0); err != nil {
		t.Fatal(err)
	}
	if got, want := restart(t, d).Queue(), []string{ids[2], ids[0], ids[1]}; !slices.Equal(got, want) {
		t.Errorf("after a restart %v, want %v", got, want)
	}
}

func TestWithoutAQueueFileTheOrderIsByCreation(t *testing.T) {
	d, _, dir := setup(t, newFakeServer())
	ids := enqueueN(t, d, dir, "a.mkv", "b.mkv", "c.mkv")
	d.Move(ids[2], 0)
	os.Remove(filepath.Join(d.store.Dir(), "queue.json"))
	if got := restart(t, d).Queue(); !slices.Equal(got, ids) {
		t.Errorf("%v, want %v", got, ids)
	}
}

// A crash between creating a job and writing the queue leaves a pending
// job the file does not name; it follows, by creation time.
func TestAJobMissingFromTheQueueFileIsAppended(t *testing.T) {
	d, _, dir := setup(t, newFakeServer())
	ids := enqueueN(t, d, dir, "a.mkv", "b.mkv", "c.mkv")
	writeQueue(t, d, ids[1])
	if got, want := restart(t, d).Queue(), []string{ids[1], ids[0], ids[2]}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

func TestIdsWithoutAPendingJobAreDropped(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	ids := enqueueN(t, d, dir, "a.mkv", "b.mkv")
	done, _ := store.Read(ids[1])
	done.Status = state.Done
	store.Write(done)
	writeQueue(t, d, "20990101-000000-gone00", ids[1], ids[0], ids[0])
	again := restart(t, d)
	if got := again.Queue(); !slices.Equal(got, []string{ids[0]}) {
		t.Errorf("%v, want only %s", got, ids[0])
	}
	var onDisk []string
	b, _ := os.ReadFile(filepath.Join(store.Dir(), "queue.json"))
	json.Unmarshal(b, &onDisk)
	if !slices.Equal(onDisk, []string{ids[0]}) {
		t.Errorf("queue.json %s still names what is not waiting", b)
	}
}

func TestARunningJobComesFirstAfterACrash(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	ids := enqueueN(t, d, dir, "a.mkv", "b.mkv", "c.mkv")
	running, _ := store.Read(ids[2])
	running.Status = state.Running
	store.Write(running)
	writeQueue(t, d, ids[0], ids[1]) // next() had taken it out already
	if got, want := restart(t, d).Queue(), []string{ids[2], ids[0], ids[1]}; !slices.Equal(got, want) {
		t.Errorf("%v, want the interrupted job first: %v", got, want)
	}
}

func TestACorruptQueueFileDoesNotStopTheStart(t *testing.T) {
	d, _, dir := setup(t, newFakeServer())
	ids := enqueueN(t, d, dir, "a.mkv", "b.mkv")
	os.WriteFile(filepath.Join(d.store.Dir(), "queue.json"), []byte("{"), 0o600)
	if got := restart(t, d).Queue(); !slices.Equal(got, ids) {
		t.Errorf("%v, want the order by creation", got)
	}
}

func TestMoveTakesOnlyPendingJobsAndClampsThePosition(t *testing.T) {
	d, _, dir := setup(t, newFakeServer())
	ids := enqueueN(t, d, dir, "a.mkv", "b.mkv", "c.mkv")
	if err := d.Move("20990101-000000-gone00", 0); err == nil {
		t.Error("an unknown job was moved")
	}
	d.Move(ids[0], 99)
	d.Move(ids[2], -5)
	if got, want := d.Queue(), []string{ids[2], ids[1], ids[0]}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

func TestEveryQueueChangeSignals(t *testing.T) {
	d, _, dir := setup(t, newFakeServer())
	ids := enqueueN(t, d, dir, "a.mkv", "b.mkv")
	ch := d.Changed()
	d.Move(ids[1], 0)
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("moving a job did not signal a change")
	}
}

// A graceful stop — SIGTERM, Quit, a reboot — sets the interrupted job back
// to pending; it still comes first at the next start
// (docs/pumpwerk-ui-design.md §4), even when the queue changed after the
// run had ended.
func TestAJobPausedByAShutdownComesFirst(t *testing.T) {
	h := newFakeServer()
	h.holdAfter = 1
	h.release = make(chan struct{})
	d, store, dir := setup(t, h)
	first, err := d.Enqueue(sourceFile(t, dir, 800_000))
	if err != nil {
		t.Fatal(err)
	}
	rest := enqueueN(t, d, dir, "b.mkv", "c.mkv")

	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() { defer close(ran); d.Run(ctx) }()
	for i := 0; i < 300 && h.count() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	close(h.release)
	<-ran
	if a, _ := store.Read(first.ID); a.Status != state.Pending {
		t.Fatalf("status %q after the shutdown, want %q", a.Status, state.Pending)
	}
	late := enqueueN(t, d, dir, "d.mkv")

	want := append([]string{first.ID}, append(rest, late...)...)
	if got := restart(t, d).Queue(); !slices.Equal(got, want) {
		t.Errorf("%v, want the interrupted job first: %v", got, want)
	}
}

// A job leaves queue.json only once its Stopped is on disk: a crash in
// between must not leave a pending job the file has forgotten, which
// Resume would take for a fresh one (docs/pumpwerk-ui-design.md §4).
func TestRemovingKeepsTheJobInTheFileUntilItIsStopped(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	ids := enqueueN(t, d, dir, "a.mkv", "b.mkv")
	var named, queued bool
	d.beforeStopSave = func() {
		var onDisk []string
		b, _ := os.ReadFile(filepath.Join(store.Dir(), "queue.json"))
		json.Unmarshal(b, &onDisk)
		named = slices.Contains(onDisk, ids[0])
		queued = slices.Contains(d.Queue(), ids[0])
	}
	if err := d.Cancel(ids[0]); err != nil {
		t.Fatal(err)
	}
	if !named {
		t.Error("queue.json forgot the job before it was saved as stopped")
	}
	if queued {
		t.Error("the job could still be taken while it was being removed")
	}
	var onDisk []string
	b, _ := os.ReadFile(filepath.Join(store.Dir(), "queue.json"))
	json.Unmarshal(b, &onDisk)
	if !slices.Equal(onDisk, ids[1:]) {
		t.Errorf("queue.json %s after the removal, want only %s", b, ids[1])
	}
}
