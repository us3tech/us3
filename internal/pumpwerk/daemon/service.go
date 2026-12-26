// Package daemon works through upload jobs: one after another, with a state
// that survives a crash.
//
// Why exactly one: PAR2 holds recovery% of the file size in memory, and the
// connection count is capped by the provider. Two concurrent runs would
// double both (docs/daemon-analysis.md §8).
package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/health"
	"github.com/us3tech/us3/internal/pumpwerk/script"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/pumpwerk/watch"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/rate"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
)

// Poster establishes a connection that accepts articles, at the server it
// is handed. In tests, a fake stands in for it.
type Poster func(config.ServerConfig) (upload.Articles, error)

// Status is the snapshot for the API, the WebUI, and metrics.
type Status struct {
	Current *state.Job `json:"current"`
	Posted  int        `json:"posted"`
	Total   int        `json:"total"`
	Pending int        `json:"pending"`

	Paused      bool      `json:"paused"`
	PausedSince time.Time `json:"paused_since,omitzero"`

	// Time estimates (docs/pumpwerk-header-design.md §3); 0 = no estimate.
	// Rate is the latest wire rate in bytes per second.
	RunningSince time.Time       `json:"running_since,omitzero"`
	Rate         int64           `json:"rate"`
	FileETA      time.Duration   `json:"file_eta_ns"`
	QueueETA     time.Duration   `json:"queue_eta_ns"`
	QueueETAs    []time.Duration `json:"queue_etas_ns"`

	// Repost is the aftercare repost that is running, if any.
	Repost *Repost `json:"repost,omitempty"`
}

// Repost is an aftercare repost while it runs: the header strip shows
// it as the upload it is (docs/pumpwerk-header-design.md §4).
type Repost struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Posted int    `json:"posted"`
	Total  int    `json:"total"`
}

type Service struct {
	store  *state.Store
	poster Poster
	log    *slog.Logger

	wake chan struct{}
	// One Add or Retry at a time: two clicks, one job — and one queue
	// entry, or a cancel would leave a second one that posts it after all.
	addMu sync.Mutex

	mu         sync.Mutex
	watchReset chan struct{} // closed by Apply when the watcher must start over
	// cfg is read through Config: a job takes one copy at its start and
	// keeps it to its end, and Apply replaces it whole, so neither ever
	// sees half a configuration (docs/pumpwerk-ui-design.md §3).
	cfg     config.Config
	changed chan struct{}
	queue   []string
	// leaving are jobs Cancel took out of the queue but has not saved as
	// Stopped yet: queue.json still names them (docs/pumpwerk-ui-design.md §4).
	leaving []string
	// current is a copy of the running job, refreshed under mu whenever the
	// job is written: the run changes its own job without the lock, so
	// Status must never see that one.
	current *state.Job
	posted  int
	total   int
	cancel  context.CancelFunc
	// run is the running job's clock; lastRate the source rate of the last
	// job, kept in memory only. sizes holds the source bytes of every queued
	// job, so Status needs no disk read.
	run      *runClock
	lastRate float64
	sizes    map[string]int64

	// The pause (docs/pumpwerk-header-design.md §1). resumed is made anew at
	// each pause and closed at continue, so every waiting lane wakes.
	paused      bool
	reposting   *Repost
	pausedSince time.Time
	resumed     chan struct{}
	// pauseMu holds a pause or continue whole, the file included: a late
	// write of pause.json must not overtake a quick continue.
	pauseMu sync.Mutex
	clock   func() time.Time
	// atGate counts the lanes standing at the pause with their wait's start
	// taken, so a test can move the clock without guessing.
	atGate atomic.Int32

	// Every connection of an upload or repost, and the bytes they put on
	// the wire (docs/pumpwerk-header-design.md §2).
	lanes *lanes
	wire  *rate.Ring
	// sample is off only where a test freezes the throughput.
	sample bool
	// bodySample is health.Options.Sample for every check; tests with a
	// body-less fake server set it to -1.
	bodySample float64
	// check is health.Check; a test wraps it to see the options a check got.
	check func(context.Context, health.Options) (health.Report, error)

	watcher *watch.Watcher // set as soon as Watch is running
	reader  Reader         // read connection for aftercare; nil = no aftercare
	// checkMu is held by a whole aftercare CheckJob, by each confirmation
	// check with its save and by cleanUp's save of the moved source: each
	// reads the job fresh after locking, so none overwrites another's fields.
	checkMu sync.Mutex
	// pendingRed are the red notices settled and not yet handed over;
	// unannounced the jobs whose notice is not yet out. Both guarded by
	// checkMu.
	pendingRed  []redNotice
	unannounced map[string]bool
	// onRed hears of uploads turning red (SetOnRed); guarded by mu, called
	// under neither lock.
	onRed func([]Notice)
	// busy is the button action running per job (Busy); life is the context
	// they run under, Run's once it started; both guarded by mu. actions
	// lets a test and the shutdown wait for them (WaitActions).
	busy    map[string]string
	life    context.Context
	actions sync.WaitGroup

	// Hooks for the test, so concurrency can be checked.
	beforeRun, afterRun func()
	beforeStopSave      func() // in Cancel, just before a pending job is saved as Stopped
	beforeCheckLock     func() // in an aftercare round, between listing the jobs and taking checkMu
	beforeSourceLock    func() // in cleanUp, between the move and taking checkMu
}

func New(cfg config.Config, store *state.Store, poster Poster, log *slog.Logger) *Service {
	return &Service{cfg: cfg, store: store, poster: poster, log: log,
		wake: make(chan struct{}, 1), changed: make(chan struct{}), watchReset: make(chan struct{}), clock: time.Now,
		sizes: map[string]int64{}, lanes: &lanes{}, wire: rate.New(60, 5*time.Second), sample: true,
		check: health.Check}
}

func (d *Service) Config() config.Config {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// Apply puts changed settings in force for whatever starts from now on
// (docs/pumpwerk-ui-design.md §3): a running job keeps the ones it started
// with, and the watcher starts over when its directory, mode or settle
// time changed. Switching from manual to automatic enqueues the files the
// page showed as new at once, as it said it would — before the new watcher
// collects the files that already have a job, or it would add them again.
// StateDir and Api.Bind wait for a restart: the store and the listener are
// open already.
func (d *Service) Apply(next config.Config) {
	// Serialised with Add: both read the "new" files and enqueue them.
	d.addMu.Lock()
	defer d.addMu.Unlock()
	prev := d.Config()
	var waiting []string
	if prev.Watch.Mode == config.ModeManual && next.Watch.Mode != config.ModeManual && prev.InDir == next.InDir {
		for _, f := range d.Sources() {
			if f.State == FileNew {
				waiting = append(waiting, f.Name)
			}
		}
	}
	d.mu.Lock()
	d.cfg = next
	w := d.watcher
	d.mu.Unlock()
	for _, name := range waiting {
		if w == nil {
			break
		}
		if _, err := d.Enqueue(filepath.Join(w.Dir(), name)); err != nil {
			d.log.Warn("not enqueued on switching to automatic", "file", name, "error", err)
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if prev.InDir != next.InDir || prev.Watch != next.Watch {
		close(d.watchReset)
		d.watchReset = make(chan struct{})
	}
	d.notifyLocked()
}

// Changed is closed at the next change a page shows — a job written, the
// queue reordered, settings applied — and then replaced by a fresh one.
func (d *Service) Changed() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.changed
}

func (d *Service) notifyLocked() {
	close(d.changed)
	d.changed = make(chan struct{})
}

func (d *Service) notify() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.notifyLocked()
}

// save writes a job and tells the pages. Never under d.mu.
func (d *Service) save(a *state.Job) error {
	if err := d.store.Write(a); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.current != nil && d.current.ID == a.ID {
		c := *a
		d.current = &c
	}
	d.notifyLocked()
	return nil
}

// Resume rebuilds the queue at startup (docs/pumpwerk-ui-design.md §4): a
// job that was running when the service went down first, then the order
// queue.json names — which starts with the job being worked on, so one a
// shutdown set back to pending keeps its place too — then pending jobs it
// does not name (a crash between creating a job and writing the file) by
// creation time.
// Ids without a pending job are dropped. Progress is in each bitmap; only
// what's missing gets posted.
func (d *Service) Resume() error {
	d.loadPause()
	all, err := d.store.All()
	if err != nil {
		return err
	}
	// Not worth refusing the start over: at worst an old red is notified.
	if err := d.markOldReds(all); err != nil {
		d.log.Error("aftercare: old red uploads not marked as notified", "error", err)
	}
	if err := d.markFolders(all); err != nil {
		d.log.Error("folder jobs not marked", "error", err)
	}
	pending := map[string]*state.Job{}
	var first, rest []*state.Job
	for _, a := range all {
		switch a.Status {
		case state.Running:
			d.log.Info("job is being resumed", "id", a.ID, "source", a.Source)
			a.Status = state.Pending
			if err := d.save(a); err != nil {
				return err
			}
			first = append(first, a)
		case state.Pending:
			rest = append(rest, a)
		default:
			continue
		}
		pending[a.ID] = a
	}
	byCreation := func(x, y *state.Job) int {
		if c := x.Created.Compare(y.Created); c != 0 {
			return c
		}
		return strings.Compare(x.ID, y.ID)
	}
	slices.SortFunc(first, byCreation)
	slices.SortFunc(rest, byCreation)

	var order []string
	seen := map[string]bool{}
	add := func(id string) {
		if pending[id] != nil && !seen[id] {
			seen[id] = true
			order = append(order, id)
		}
	}
	for _, a := range first {
		add(a.ID)
	}
	for _, id := range d.readQueue() {
		add(id)
	}
	for _, a := range rest {
		add(a.ID)
	}
	d.mu.Lock()
	for _, id := range order {
		d.sizes[id] = pending[id].Size
	}
	d.queue = append(d.queue, order...)
	d.saveQueueLocked()
	d.mu.Unlock()
	d.wakeUp()
	return nil
}

// Enqueue validates the source and creates a job. Whatever fails here never
// becomes a job at all — unlike a run that fails later and stays visible as
// a failed job.
func (d *Service) Enqueue(source string) (*state.Job, error) {
	abs, err := filepath.Abs(source)
	if err != nil {
		return nil, err
	}
	cfg := d.Config()
	in, err := check(abs, cfg.Upload.Format)
	if err != nil {
		return nil, err
	}

	a, err := d.store.Create(abs, in.size)
	if err != nil {
		return nil, err
	}
	a.Group, a.From = cfg.Upload.Group, cfg.Upload.From
	if in.format == 2 {
		a.Format, a.Files, a.Skipped, a.Dir = 2, in.files, in.skipped, in.dir
	}
	if err := d.save(a); err != nil {
		return nil, err
	}

	d.mu.Lock()
	d.sizes[a.ID] = a.Size
	d.queue = append(d.queue, a.ID)
	d.saveQueueLocked()
	d.mu.Unlock()
	d.wakeUp()
	d.log.Info("job enqueued", "id", a.ID, "source", abs, "bytes", in.size, "format", a.Version())
	return a, nil
}

func (d *Service) wakeUp() {
	select {
	case d.wake <- struct{}{}:
	default: // already awake
	}
}

// Run works through the queue until ctx ends.
func (d *Service) Run(ctx context.Context) {
	d.mu.Lock()
	d.life = ctx
	d.mu.Unlock()
	if d.sample {
		go d.wire.Run(ctx.Done())
	}
	for ctx.Err() == nil {
		a, run, cancel, ok := d.next(ctx)
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-d.wake:
				continue
			case <-time.After(5 * time.Second): // safety net against a missed wakeup
				continue
			}
		}
		d.process(ctx, run, cancel, a)
	}
}

// next takes the first job off the queue and makes it the current one in
// the same step, so a reader finds it in either place at any moment
// (docs/pumpwerk-ui-design.md §4). The job is read before the lock is taken
// again; if the queue's head changed meanwhile — cancelled, moved — it
// starts over.
func (d *Service) next(ctx context.Context) (*state.Job, context.Context, context.CancelFunc, bool) {
	for {
		d.mu.Lock()
		if len(d.queue) == 0 || d.paused || d.reposting != nil {
			d.mu.Unlock()
			return nil, nil, nil, false
		}
		id := d.queue[0]
		d.mu.Unlock()

		a, err := d.store.Read(id)

		d.mu.Lock()
		if d.reposting != nil { // claimed while the job was read
			d.mu.Unlock()
			return nil, nil, nil, false
		}
		if len(d.queue) == 0 || d.queue[0] != id {
			d.mu.Unlock()
			continue
		}
		d.queue = d.queue[1:]
		if err != nil {
			d.saveQueueLocked()
			d.mu.Unlock()
			d.log.Error("job not readable", "id", id, "error", err)
			continue
		}
		if a.Status != state.Pending {
			d.saveQueueLocked()
			d.mu.Unlock()
			d.log.Warn("job skipped, no longer pending", "id", id, "status", a.Status)
			continue
		}
		// From here on Cancel reaches the job through d.cancel, even before
		// process has begun it. Current before the file is written, so the
		// file names it first.
		run, cancel := context.WithCancel(ctx)
		c := *a
		d.current, d.posted, d.total, d.cancel = &c, 0, 0, cancel
		d.saveQueueLocked()
		d.mu.Unlock()
		return a, run, cancel, true
	}
}

// process runs the job next took. It owns a; d.current is next's copy.
func (d *Service) process(ctx, run context.Context, cancel context.CancelFunc, a *state.Job) {
	id := a.ID
	defer func() {
		cancel()
		d.mu.Lock()
		if d.run != nil {
			in := estimateIn{now: d.now(), run: d.run, posted: d.posted, total: d.total}
			if d.current != nil {
				in.size = d.current.Size
			}
			if e := estimate(in); e.rate > 0 {
				d.lastRate = e.rate
			}
			d.run = nil
		}
		d.current, d.cancel = nil, nil
		if a.Status == state.Pending {
			d.sizes[id] = a.Size
			// Paused by the shutdown: it is waiting again, at the head, so
			// a queue change before the end does not drop it from the file.
			d.queue = slices.Insert(d.queue, 0, id)
			d.saveQueueLocked()
		}
		d.notifyLocked()
		d.mu.Unlock()
	}()
	if d.beforeRun != nil {
		d.beforeRun()
	}
	defer func() {
		if d.afterRun != nil {
			d.afterRun()
		}
	}()

	if run.Err() != nil {
		// Ended before the run began. A shutdown leaves the job pending
		// for Resume; a Cancel stops it as it would a queued one.
		if ctx.Err() != nil {
			return
		}
		a.Status = state.Stopped
		a.Error = ""
		a.Finished = time.Now().UTC()
		if err := d.save(a); err != nil {
			d.log.Error("job not writable", "id", id, "error", err)
		}
		d.log.Info("job stopped", "id", id)
		return
	}

	cfg := d.Config()
	a.Status = state.Running
	a.Started = time.Now().UTC()
	a.Attempts++
	err := d.save(a)
	if err != nil {
		d.log.Error("job not writable", "id", id, "error", err)
		return
	}

	// The pre-script's veto: whatever ends non-zero there doesn't get posted.
	err = script.Run(run, cfg.Script.Pre, d.env(a, "pre"),
		time.Duration(cfg.Script.Timeout)*time.Second, d.log, cfg.SecretEnv()...)
	if err == nil {
		err = d.runJob(run, a, cfg)
	}

	switch {
	case err != nil && ctx.Err() != nil:
		// The service is shutting down. The job isn't at fault, it was
		// interrupted — so it stays Pending and Resume picks it up at the
		// next start. Failed would put it out of Resume's reach, and the
		// progress in the bitmap would be waiting for nobody.
		a.Status = state.Pending
		a.Error = ""
		d.log.Info("job paused", "id", id)
	case err != nil && run.Err() != nil:
		// Cancel for this one job: a deliberate stop, not a failure.
		a.Status = state.Stopped
		a.Error = ""
		a.Finished = time.Now().UTC()
		d.log.Info("job stopped", "id", id)
	case err != nil:
		a.Status = state.Failed
		a.Error = err.Error()
		a.Finished = time.Now().UTC()
		d.log.Error("job failed", "id", id, "error", err)
	default:
		a.Status = state.Done
		a.Error = ""
		a.Finished = time.Now().UTC()
		// The live setting, not the job's copy: switching the check applies
		// at once (docs/pumpwerk-second-provider-design.md §10).
		if now := d.Config(); now.Second.On() {
			secondWait(a, now.Second.Host, a.Finished)
		}
		d.log.Info("job done", "id", id, "segments", a.NSeg, "par2", a.NPar2)
	}
	if err := d.save(a); err != nil {
		d.log.Error("completion not writable", "id", id, "error", err)
	}

	if a.Status == state.Pending {
		return // paused by the shutdown: the job isn't over, nothing to clean up
	}
	if a.Status == state.Done {
		d.cleanUp(a)
	}
	// The post-script runs after a failure too — it should learn that
	// something went wrong. Its own error doesn't sink the upload: the
	// articles are in Usenet, no script changes that any more. It gets a
	// fresh context, because the run's is already cancelled by now.
	if perr := script.Run(context.Background(), cfg.Script.Post,
		d.env(a, "post"), time.Duration(cfg.Script.Timeout)*time.Second,
		d.log, cfg.SecretEnv()...); perr != nil {
		d.log.Error("post-script", "id", id, "error", perr)
	}
}

// Watch works through the source directory until ctx ends, and starts
// over whenever Apply changes its directory, mode or settle time
// (docs/pumpwerk-ui-design.md §3). Runs alongside Run; whatever it
// enqueues goes through the same queue.
func (d *Service) Watch(ctx context.Context) {
	for ctx.Err() == nil {
		d.mu.Lock()
		cfg, reset := d.cfg, d.watchReset
		d.mu.Unlock()
		d.watchDir(ctx, cfg, reset)
	}
}

func (d *Service) setWatcher(w *watch.Watcher) {
	d.mu.Lock()
	d.watcher = w
	d.notifyLocked()
	d.mu.Unlock()
}

// watchDir is one watcher's life: until ctx ends or reset closes. In
// manual mode it only tells growing files from settled ones; the source
// page adds them (docs/pumpwerk-ui-design.md §4).
func (d *Service) watchDir(ctx context.Context, cfg config.Config, reset <-chan struct{}) {
	defer d.setWatcher(nil)
	if cfg.InDir == "" {
		d.log.Info("no source directory set — nothing is being watched")
		select {
		case <-ctx.Done():
		case <-reset:
		}
		return
	}
	dir, err := filepath.Abs(cfg.InDir)
	if err != nil {
		d.log.Error("source directory unusable", "dir", cfg.InDir, "error", err)
		select {
		case <-ctx.Done():
		case <-reset:
		}
		return
	}
	settle := time.Duration(cfg.Watch.SettleSeconds) * time.Second
	w := watch.NewWatcher(dir, settle)
	d.setWatcher(w)
	auto := cfg.Watch.Mode != config.ModeManual

	// Polling faster than the settle time buys nothing — a file is only
	// reported once it has been still that long anyway.
	interval := min(5*time.Second, settle)
	if interval < 200*time.Millisecond {
		interval = 200 * time.Millisecond
	}
	// Files that already have a job are left alone. After a restart the
	// source directory still holds everything that failed or was turned
	// down, and a second job for the same file would just pile up — every
	// restart would add another. A failed job comes back through Retry, which
	// keeps its progress, not through a fresh job that starts from zero.
	known := map[string]bool{}
	if all, err := d.store.All(); err == nil {
		for _, a := range all {
			known[a.Source] = true
		}
	} else {
		d.log.Error("jobs not readable — a file could be enqueued twice", "error", err)
	}

	tick := time.NewTicker(interval)
	defer tick.Stop()
	var seen []watch.File
	for {
		ready, err := w.Ready()
		if err != nil {
			// A missing directory must not stop the service — it might be a
			// volume that isn't mounted yet.
			d.log.Warn("source directory not readable", "dir", dir, "error", err)
		}
		for _, k := range ready {
			if !auto {
				break
			}
			if known[k.Path] {
				d.log.Info("already known, skipping", "file", k.Path)
				continue
			}
			known[k.Path] = true
			if d.hasLiveJob(k.Path) {
				d.log.Info("already has a job, skipping", "file", k.Path)
				continue
			}
			_, err := eligible(dir, k.Path, cfg.Upload.Format)
			if err == nil {
				_, err = d.Enqueue(k.Path)
			}
			if err != nil {
				// Wrong extension, empty file or folder, a link leading out. It
				// becomes a rejected job rather than just a log line: whoever
				// dropped the file looks at the queue, not at the service's log
				// (docs/daemon-analysis.md §5).
				d.reject(k, err)
			}
		}
		if files := w.Files(); !slices.Equal(files, seen) {
			seen = files
			d.notify()
		}
		select {
		case <-ctx.Done():
			return
		case <-reset:
			return
		case <-tick.C:
		}
	}
}

// hasLiveJob is true while a pending or running job names the file — the
// watcher's snapshot of known files is from its start, this is from now.
func (d *Service) hasLiveJob(path string) bool {
	all, err := d.store.All()
	if err != nil {
		return false
	}
	for _, a := range all {
		if a.Source == path && (a.Status == state.Pending || a.Status == state.Running) {
			return true
		}
	}
	return false
}

// reject records a file the incoming directory offered but Enqueue turned
// down, so the reason is visible where the jobs are.
func (d *Service) reject(k watch.Candidate, reason error) {
	d.log.Warn("skipped", "file", k.Path, "reason", reason)
	a, err := d.store.Create(k.Path, k.Size)
	if err != nil {
		d.log.Error("rejection not writable", "file", k.Path, "error", err)
		return
	}
	// Create lays it down as pending, so for the moment between the two
	// writes the job looks queued. A crash exactly there costs nothing: the
	// next start picks it up, and it fails on the same check again.
	a.Status = state.Rejected
	a.Error = reason.Error()
	a.Finished = time.Now().UTC()
	if err := d.save(a); err != nil {
		d.log.Error("rejection not writable", "file", k.Path, "error", err)
	}
}

// cleanUp moves the source to DoneDir — but only if it came from the
// incoming directory. A file submitted by hand stays where it is.
//
// The service never deletes on its own: the unchanged source is the repair
// path (Spec §6). Whoever wants to get rid of it does that in the
// post-script.
func (d *Service) cleanUp(a *state.Job) {
	cfg := d.Config()
	if cfg.InDir == "" || cfg.DoneDir == "" {
		return
	}
	in, err := filepath.Abs(cfg.InDir)
	if err != nil || filepath.Dir(a.Source) != in {
		return
	}
	newPath, err := watch.Move(a.Source, cfg.DoneDir)
	if err != nil {
		d.log.Error("move to done failed", "id", a.ID, "error", err)
		return
	}
	d.mu.Lock()
	w := d.watcher
	d.mu.Unlock()
	if w != nil {
		w.Forget(a.Source)
	}
	if d.beforeSourceLock != nil {
		d.beforeSourceLock()
	}
	// The job now points at the new location — otherwise the aftercare
	// couldn't find the source any more and could no longer repost anything.
	a.Source = newPath
	if err := d.saveSource(a.ID, newPath); err != nil {
		d.log.Error("new source path not writable", "id", a.ID, "error", err)
	}
	d.log.Info("source cleaned up", "id", a.ID, "to", newPath)
}

// saveSource writes the new Source onto the job as it is on disk, under
// checkMu: a confirmation may have saved its finding since the job finished
// (docs/pumpwerk-second-provider-design.md §10). The move itself stays
// outside the lock.
func (d *Service) saveSource(id, source string) error {
	d.checkMu.Lock()
	defer d.checkMu.Unlock()
	a, err := d.store.Read(id)
	if err != nil {
		return err
	}
	a.Source = source
	return d.save(a)
}

func (d *Service) env(a *state.Job, event string) script.Env {
	u := script.Env{
		Event: event, JobID: a.ID, Source: a.Source, Size: a.Size,
		Token: a.Token, Group: a.Group, Status: string(a.Status),
		Error: a.Error, Segments: a.NSeg, PAR2Parts: a.NPar2,
	}
	if !a.Started.IsZero() && !a.Finished.IsZero() {
		u.Duration = a.Finished.Sub(a.Started)
	}
	return u
}

// runJob is the actual upload — on the first attempt as much as on resume.
func (d *Service) runJob(ctx context.Context, a *state.Job, cfg config.Config) error {
	// A file of the source directory may have become a link out of it since
	// it was enqueued (docs/pumpwerk-ui-design.md §4).
	if in, err := filepath.Abs(cfg.InDir); err == nil && cfg.InDir != "" && filepath.Dir(a.Source) == in {
		if err := contained(in, a.Source); err != nil {
			return err
		}
	}
	var (
		src  io.ReadCloser
		tree *sevenz.Tree
	)
	if a.Version() != 2 {
		st, err := os.Stat(a.Source)
		if err != nil {
			return fmt.Errorf("%s: %w", i18n.T("source"), err)
		}
		// Only the unchanged source yields byte-identical segments (Spec §6).
		if st.Size() != a.Size {
			return errors.New(i18n.Tf("the source is now %d bytes, the job names %d — "+
				"that's no longer the same file", st.Size(), a.Size))
		}
	} else {
		var err error
		if _, tree, err = d.sourceOf(a); err != nil {
			return err
		}
		if size, _ := contentOf(tree); size != a.Size {
			return errors.New(i18n.Tf("The source %s now holds %d bytes, but the job names %d; it is no longer the same source.",
				a.Source, size, a.Size))
		}
	}

	tok, err := d.tokenFor(a, cfg, tree)
	if err != nil {
		return err
	}
	// A directory segment goes out twice (Spec §13.7) and counts as posted
	// only once both copies are: the copy seen so far is kept in memory, and
	// a resume posts both again.
	var dirs map[int]bool
	if tree != nil {
		if err := sameSource(a, tok, tree); err != nil {
			return err
		}
		if dirs, err = upload.DirSegments(tok, tree); err != nil {
			return err
		}
	}

	bits, err := d.store.Bitmap(a)
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("progress"), err)
	}
	defer bits.Close()

	// The bar starts at what the bitmap holds already, so a resumed job
	// neither starts at zero nor shows "0 of 0".
	segs, _ := bits.Count(source.Segment)
	pars, _ := bits.Count(source.PAR2)
	d.mu.Lock()
	d.posted, d.total = segs+pars, a.NSeg+a.NPar2
	d.run = &runClock{start: d.now()}
	if d.paused {
		d.run.pause(d.run.start)
	}
	d.mu.Unlock()

	// On the first attempt, everything goes out; after that, only what's
	// missing in the bitmap. The generation stays 0 — these articles were
	// never posted, this isn't a repair in the sense of Spec §6.
	var onlySeg, onlyPar map[int]uint8
	if a.Attempts > 1 {
		onlySeg = map[int]uint8{}
		for _, i := range bits.Missing(source.Segment) {
			onlySeg[i] = 0
		}
		onlyPar = map[int]uint8{}
		for _, j := range bits.Missing(source.PAR2) {
			onlyPar[j] = 0
		}
		d.log.Info("resuming", "id", a.ID,
			"segments_open", len(onlySeg), "par2_open", len(onlyPar))
		if len(onlySeg) == 0 && len(onlyPar) == 0 {
			return nil // already done, only the completion step was missing
		}
	}

	if tree == nil {
		if src, _, err = d.sourceOf(a); err != nil {
			return err
		}
		defer src.Close()
	}

	// The progress isn't pushed to disk on every article — at eight
	// connections that would be dozens of syncs a second. What's lost
	// between two syncs leads to a repeated POST on resume, and the server
	// answers that with 441, which counts as success.
	syncDone := make(chan struct{})
	defer close(syncDone)
	go func() {
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				bits.Sync()
			case <-syncDone:
				return
			}
		}
	}()

	var (
		copyMu sync.Mutex
		copies = map[int]uint8{} // directory segment → bit per generation reported
	)
	_, err = upload.Run(ctx, src, upload.Options{
		Token: tok, Group: a.Group, From: senderOf(a, cfg),
		Workers: cfg.Server.Connections, Retries: cfg.Upload.Retries,
		Poster:       d.dial(ctx, cfg),
		OnlySegments: onlySeg, OnlyPAR2: onlyPar,
		// A recovery set too large for memory is computed in several passes
		// instead of turning the job down (docs/daemon-analysis.md §9). The
		// source has to stay unchanged for that — which it must anyway, or
		// the upload would be worthless (Spec §6).
		PAR2Budget: upload.MemoryBudget(int64(cfg.Upload.MaxRecoveryMB) * 1024 * 1024),
		Reopen:     reopen(a, tree),
		Tree:       tree,
		OnPosted: func(kind source.Kind, index int, gen uint8) {
			if kind == source.Segment && dirs[index] {
				copyMu.Lock()
				copies[index] |= 1 << gen
				both := copies[index] == 0b11
				copyMu.Unlock()
				if !both {
					return
				}
			}
			if err := bits.Set(kind, index); err != nil {
				d.log.Error("progress not recorded", "id", a.ID,
					"kind", kind, "index", index, "error", err)
			}
			d.mu.Lock()
			d.posted++
			if d.run != nil {
				d.run.posted++
			}
			d.mu.Unlock()
		},
	})
	if err != nil {
		return err
	}
	return bits.Sync()
}

// reopen yields a version 1 source again for a further PAR2 pass; version 2
// reopens its files through the tree.
func reopen(a *state.Job, tree *sevenz.Tree) func() (io.ReadCloser, error) {
	if tree != nil {
		return nil
	}
	return func() (io.ReadCloser, error) { return os.Open(a.Source) }
}

// senderOf is the job's sender: it belongs to the job like its group, for
// the upload and every repost (docs/pumpwerk-ui-design.md §10.21).
func senderOf(a *state.Job, cfg config.Config) string {
	if a.From == "" { // jobs stored before the sender was kept
		return cfg.Upload.From
	}
	return a.From
}

// tokenFor returns the job's token, creating it if there isn't one yet. The
// order is what matters: write first, then post. If the process were lost
// in between, the articles would lie unfindable in Usenet. A version 2
// token carries the size of the stream tree makes (Spec §13.1).
func (d *Service) tokenFor(a *state.Job, cfg config.Config, tree *sevenz.Tree) (token.Token, error) {
	if a.Token != "" {
		return token.ParseToken(a.Token)
	}

	var tok token.Token
	if tree != nil {
		size, err := sevenz.StreamSize(tree.Entries)
		if err != nil {
			return token.Token{}, err
		}
		if tok, err = token.NewV2(uint64(size), uint16(cfg.Upload.BlockSize),
			uint8(cfg.Upload.Recovery)); err != nil {
			return token.Token{}, fmt.Errorf("%s: %w", i18n.T("token"), err)
		}
		a.Tree = sevenz.Fingerprint(tree.Entries)
		// Reported once per job: the token is made once.
		if a.Skipped = len(tree.Skipped); a.Skipped > 0 {
			d.log.Warn("source_entries_skipped", "job", a.ID, "count", a.Skipped)
		}
	} else {
		ext, err := token.ExtensionOf(a.Source)
		if err != nil {
			return token.Token{}, err
		}
		if tok, err = token.New(uint64(a.Size), uint16(cfg.Upload.BlockSize),
			ext, uint8(cfg.Upload.Recovery)); err != nil {
			return token.Token{}, fmt.Errorf("%s: %w", i18n.T("token"), err)
		}
	}

	a.Token = tok.String()
	a.NSeg = int(tok.NSeg())
	a.NPar2 = 0
	if tok.Recovery > 0 {
		geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(),
			int(tok.Recovery), par2.DefaultTargetBlocks)
		if err != nil {
			return token.Token{}, fmt.Errorf("%s: %w", i18n.T("PAR2 geometry"), err)
		}
		a.NPar2 = geo.PostedParts(tok.ArticleName(), tok.BlockLen())
	}
	if err := d.save(a); err != nil {
		return token.Token{}, fmt.Errorf("%s: %w", i18n.T("saving the token"), err)
	}
	return tok, nil
}

// Retry puts a failed or stopped job back into the queue. The progress stays in
// the bitmap, so only what's missing goes out again.
//
// Resume deliberately doesn't do this on its own: a job that fails for good —
// a source that's gone, a file too large for memory — would otherwise start
// over at every restart of the service.
func (d *Service) Retry(id string) error {
	// The check and the flip to Pending are one step.
	d.addMu.Lock()
	defer d.addMu.Unlock()
	a, err := d.store.Read(id)
	if err != nil {
		return err
	}
	d.mu.Lock()
	queued := slices.Contains(d.queue, id) || d.current != nil && d.current.ID == id && live(d.current)
	d.mu.Unlock()
	if queued || a.Status == state.Running || a.Status == state.Pending {
		return errors.New(i18n.Tf("job %s is already queued", id))
	}
	switch a.Status {
	case state.Done:
		return errors.New(i18n.Tf("Job %s is uploaded; there is nothing to retry.", id))
	case state.Rejected:
		// A wrong extension stays wrong (docs/pumpwerk-ui-design.md §4).
		return errors.New(i18n.Tf("Job %s was turned down; retrying would not change that.", id))
	}
	a.Status = state.Pending
	a.Error = ""
	if err := d.save(a); err != nil {
		return err
	}
	d.mu.Lock()
	d.sizes[id] = a.Size
	d.queue = append(d.queue, id)
	d.saveQueueLocked()
	d.mu.Unlock()
	d.wakeUp()
	d.log.Info("job re-enqueued", "id", id, "attempts", a.Attempts)
	return nil
}

func (d *Service) Status() Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	// A copy of the copy: the caller may change what it gets.
	var cur *state.Job
	if d.current != nil {
		c := *d.current
		cur = &c
	}
	st := Status{Current: cur, Posted: d.posted, Total: d.total,
		Pending: len(d.queue), Paused: d.paused, PausedSince: d.pausedSince}
	in := estimateIn{now: d.now(), run: d.run, posted: d.posted, total: d.total, lastRate: d.lastRate}
	if d.current != nil {
		in.size = d.current.Size
	}
	for _, id := range d.queue {
		in.queue = append(in.queue, d.sizes[id])
	}
	e := estimate(in)
	st.FileETA, st.QueueETA, st.QueueETAs = e.file, e.queue, e.rows
	if d.reposting != nil {
		r := *d.reposting
		st.Repost = &r
	}
	if d.run != nil {
		st.RunningSince = d.run.start
	}
	if v := d.wire.Values(); len(v) > 0 {
		st.Rate = v[len(v)-1]
	}
	return st
}

// Freeze stops the clock at at and the throughput sampling, for tests in
// other packages whose output must not depend on how long they take.
// Call it before Run.
func (d *Service) Freeze(at time.Time) {
	d.clock = func() time.Time { return at }
	d.sample = false
}

// Cancel stops the running job or removes a pending one from the queue. The
// progress is kept — a later attempt picks up right there.
func (d *Service) Cancel(id string) error {
	d.mu.Lock()
	if d.current != nil && d.current.ID == id {
		cancel := d.cancel
		d.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return nil
	}
	i := slices.Index(d.queue, id)
	if i < 0 {
		d.mu.Unlock()
		return errors.New(i18n.Tf("job %s is not running and not pending", id))
	}
	return d.removeLocked(id, i)
}

// Remove takes a pending job out of the queue and leaves a running one
// alone: a page that still shows the job as waiting must not stop it
// once it has started.
func (d *Service) Remove(id string) error {
	d.mu.Lock()
	i := slices.Index(d.queue, id)
	if i < 0 {
		d.mu.Unlock()
		return errors.New(i18n.Tf("job %s is not pending", id))
	}
	return d.removeLocked(id, i)
}

// removeLocked saves the pending job at queue position i as Stopped; it is
// called with d.mu held and releases it.
func (d *Service) removeLocked(id string, i int) error {
	// Out of the queue at once, so Run cannot take it; out of queue.json
	// only once Stopped is on disk. The other way round, a crash in between
	// leaves a pending job the file does not name, and Resume would append
	// it as a fresh one (docs/pumpwerk-ui-design.md §4).
	d.queue = slices.Delete(d.queue, i, i+1)
	d.leaving = append(d.leaving, id)
	d.notifyLocked()
	d.mu.Unlock()

	err := d.stop(id)

	d.mu.Lock()
	defer d.mu.Unlock()
	d.leaving = slices.DeleteFunc(d.leaving, func(l string) bool { return l == id })
	if err != nil {
		d.queue = slices.Insert(d.queue, min(i, len(d.queue)), id) // still pending
	}
	d.saveQueueLocked()
	return err
}

// stop saves a pending job as Stopped.
func (d *Service) stop(id string) error {
	a, err := d.store.Read(id)
	if err != nil {
		return err
	}
	if d.beforeStopSave != nil {
		d.beforeStopSave()
	}
	a.Status = state.Stopped
	a.Error = ""
	a.Finished = time.Now().UTC()
	return d.save(a)
}
