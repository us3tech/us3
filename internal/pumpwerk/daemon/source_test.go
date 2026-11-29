package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/state"
)

// sourceSetup is setup with a source directory, watched but not uploaded
// from: Run is not started, so jobs stay in the queue.
func sourceSetup(t *testing.T, mode string, settle int) (*Service, string) {
	t.Helper()
	d, _, dir := setup(t, newFakeServer())
	d.cfg.InDir = filepath.Join(dir, "in")
	d.cfg.DoneDir = filepath.Join(dir, "done")
	d.cfg.Watch.Mode = mode
	d.cfg.Watch.SettleSeconds = settle
	if err := os.MkdirAll(d.cfg.InDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Watch(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return d, d.cfg.InDir
}

func drop(t *testing.T, dir, name string, size int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
}

// stateOf waits until name shows want, and fails with what it shows.
func stateOf(t *testing.T, d *Service, name string, want FileState) SourceFile {
	t.Helper()
	var last SourceFile
	for i := 0; i < 300; i++ {
		for _, f := range d.Sources() {
			if f.Name == name {
				if last = f; f.State == want {
					return f
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s is %+v, want %s", name, last, want)
	return last
}

func TestManualModeEnqueuesNothingAndRecordsNoRejection(t *testing.T) {
	d, in := sourceSetup(t, config.ModeManual, 0)
	drop(t, in, "film.mkv", 1000)
	drop(t, in, "film.ts", 1000)
	stateOf(t, d, "film.mkv", FileNew)
	if f := stateOf(t, d, "film.ts", FileRefused); f.Reason == "" {
		t.Error("a refused file without its reason")
	}
	if all, _ := d.store.All(); len(all) != 0 {
		t.Errorf("manual mode made %d jobs", len(all))
	}
}

func TestAFileStillBeingWrittenIsNotNew(t *testing.T) {
	d, in := sourceSetup(t, config.ModeManual, 3600)
	drop(t, in, "film.mkv", 1000)
	stateOf(t, d, "film.mkv", FileGrowing)
	if _, err := d.Add("film.mkv"); err == nil {
		t.Error("a file still being written was added")
	}
}

func TestAddEnqueuesANewFileOnce(t *testing.T) {
	d, in := sourceSetup(t, config.ModeManual, 0)
	drop(t, in, "film.mkv", 1000)
	stateOf(t, d, "film.mkv", FileNew)
	a, err := d.Add("film.mkv")
	if err != nil {
		t.Fatal(err)
	}
	if f := stateOf(t, d, "film.mkv", FileQueued); f.Position != 1 || f.JobID != a.ID {
		t.Errorf("%+v, want position 1 of job %s", f, a.ID)
	}
	_, err = d.Add("film.mkv")
	var ae *AddError
	if !errors.As(err, &ae) || ae.State != FileQueued {
		t.Errorf("adding it again: %v, want an AddError for a queued file", err)
	}
	if all, _ := d.store.All(); len(all) != 1 {
		t.Errorf("%d jobs", len(all))
	}
}

func TestAddRefusesNamesOutsideTheDirectory(t *testing.T) {
	d, in := sourceSetup(t, config.ModeManual, 0)
	drop(t, filepath.Dir(in), "outside.mkv", 1000)
	drop(t, in, "film.mkv", 1000)
	stateOf(t, d, "film.mkv", FileNew)
	for _, name := range []string{"../outside.mkv", "", ".", "..", "sub/film.mkv", `..\outside.mkv`, "absent.mkv"} {
		_, err := d.Add(name)
		var ae *AddError
		if !errors.As(err, &ae) || ae.State != "" {
			t.Errorf("Add(%q): %v, want 'not a file of the source directory'", name, err)
		}
	}
	if all, _ := d.store.All(); len(all) != 0 {
		t.Errorf("%d jobs", len(all))
	}
}

// The page said "n new files will be enqueued then": they are, at once,
// and the restarted watcher does not enqueue them a second time.
func TestSwitchingToAutomaticEnqueuesTheNewFilesAtOnce(t *testing.T) {
	d, in := sourceSetup(t, config.ModeManual, 0)
	drop(t, in, "a.mkv", 1000)
	drop(t, in, "b.mkv", 1000)
	stateOf(t, d, "a.mkv", FileNew)
	stateOf(t, d, "b.mkv", FileNew)
	next := d.Config()
	next.Watch.Mode = config.ModeAuto
	d.Apply(next)
	if q := d.Queue(); len(q) != 2 {
		t.Fatalf("queue %v right after the switch, want both files", q)
	}
	time.Sleep(500 * time.Millisecond) // several rounds of the new watcher
	if all, _ := d.store.All(); len(all) != 2 {
		t.Errorf("%d jobs, want 2 — a file was enqueued twice", len(all))
	}
}

func TestANewSourceDirectoryRestartsTheWatcher(t *testing.T) {
	d, in := sourceSetup(t, config.ModeManual, 0)
	drop(t, in, "a.mkv", 1000)
	stateOf(t, d, "a.mkv", FileNew)
	other := filepath.Join(filepath.Dir(in), "other")
	os.MkdirAll(other, 0o700)
	drop(t, other, "b.mkv", 1000)
	next := d.Config()
	next.InDir = other
	d.Apply(next)
	stateOf(t, d, "b.mkv", FileNew)
	for _, f := range d.Sources() {
		if f.Name == "a.mkv" {
			t.Error("the old directory is still listed")
		}
	}
}

// A link inside the source directory that leads out of it must not be read
// (docs/pumpwerk-ui-design.md §4).
func TestASymlinkLeadingOutIsRefused(t *testing.T) {
	d, in := sourceSetup(t, config.ModeManual, 0)
	outside := filepath.Join(filepath.Dir(in), "secret.mkv")
	if err := os.WriteFile(outside, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(in, "link.mkv")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	drop(t, in, "film.mkv", 1000)
	stateOf(t, d, "film.mkv", FileNew)
	if f := stateOf(t, d, "link.mkv", FileRefused); f.Reason == "" {
		t.Error("a refused link without its reason")
	}
	if _, err := d.Add("link.mkv"); err == nil {
		t.Error("a link leading out of the directory was added")
	}
	if all, _ := d.store.All(); len(all) != 0 {
		t.Errorf("%d jobs", len(all))
	}
}

func TestAddIsRefusedInAutomaticMode(t *testing.T) {
	d, in := sourceSetup(t, config.ModeAuto, 1)
	drop(t, in, "film.mkv", 1000)
	_, err := d.Add("film.mkv")
	var ae *AddError
	if !errors.As(err, &ae) || !ae.Auto {
		t.Fatalf("Add in automatic mode: %v, want an AddError for the mode", err)
	}
	// The watcher reports the file once it has settled; under -race and a
	// loaded machine that can take longer than a fixed sleep allowed.
	var all []*state.Job
	for deadline := time.Now().Add(10 * time.Second); len(all) == 0 && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
		all, _ = d.store.All()
	}
	if len(all) != 1 {
		t.Errorf("%d jobs, want the watcher's one", len(all))
	}
}

func TestTheWatcherSkipsAFileWithALiveJob(t *testing.T) {
	d, in := sourceSetup(t, config.ModeAuto, 1)
	drop(t, in, "film.mkv", 1000)
	// A job made by another way in (the CLI) before the watcher reports.
	if _, err := d.Enqueue(filepath.Join(in, "film.mkv")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1800 * time.Millisecond)
	if all, _ := d.store.All(); len(all) != 1 {
		t.Errorf("%d jobs, want 1", len(all))
	}
}

func TestApplyAndAddMakeOneJobOfAFile(t *testing.T) {
	for i := 0; i < 10; i++ {
		d, in := sourceSetup(t, config.ModeManual, 0)
		drop(t, in, "film.mkv", 1000)
		stateOf(t, d, "film.mkv", FileNew)
		next := d.Config()
		next.Watch.Mode = config.ModeAuto
		done := make(chan struct{})
		go func() { d.Add("film.mkv"); close(done) }()
		d.Apply(next)
		<-done
		time.Sleep(100 * time.Millisecond)
		if all, _ := d.store.All(); len(all) != 1 {
			t.Fatalf("round %d: %d jobs, want 1", i, len(all))
		}
	}
}

func TestAJobWhoseFileBecameALinkOutFailsWithoutReading(t *testing.T) {
	d, in := sourceSetup(t, config.ModeManual, 0)
	drop(t, in, "film.mkv", 1000)
	stateOf(t, d, "film.mkv", FileNew)
	a, err := d.Add("film.mkv")
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(in), "secret.mkv")
	if err := os.WriteFile(outside, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(in, "film.mkv")
	os.Remove(p)
	if err := os.Symlink(outside, p); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	err = d.runJob(context.Background(), a, d.Config())
	if err == nil || !strings.Contains(err.Error(), "leads out") {
		t.Errorf("runJob: %v, want a refusal for leading out of the source directory", err)
	}
}
