package daemon

import (
	"context"
	"crypto/sha256"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/token"
)

// fakeServer accepts articles like a server. failAfter makes every further
// POST fail — that's how a crash mid-run is simulated.
type fakeServer struct {
	mu        sync.Mutex
	articles  map[string]bool
	failAfter int           // abort after this many articles; 0 = never
	holdAfter int           // make everything past this article wait for release
	release   chan struct{} // closed by the test
	failOnce  bool          // fail the next POST, then go on as before
	seen      int
	bodies    map[string][32]byte // id → hash of the body as it arrived first
}

func newFakeServer() *fakeServer { return &fakeServer{articles: map[string]bool{}} }

func (h *fakeServer) conn(config.ServerConfig) (upload.Articles, error) {
	return &fakeServerConn{h: h}, nil
}

func (h *fakeServer) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.articles)
}

// keep records the article's body; the caller holds h.mu.
func (h *fakeServer) keep(id, article string) {
	if h.bodies == nil {
		h.bodies = map[string][32]byte{}
	}
	_, b, _ := strings.Cut(article, "\r\n\r\n")
	h.bodies[id] = sha256.Sum256([]byte(b))
}

type fakeServerConn struct{ h *fakeServer }

func (c *fakeServerConn) Close() error { return nil }

func (c *fakeServerConn) Post(article string) (string, error) {
	h := c.h
	h.mu.Lock()
	var id string
	for _, l := range strings.Split(article, "\r\n") {
		if v, ok := strings.CutPrefix(l, "Message-ID: "); ok {
			id = v
		}
	}
	h.seen++
	fail := h.failAfter > 0 && h.seen > h.failAfter || h.failOnce
	h.failOnce = false
	hold := h.holdAfter > 0 && h.seen > h.holdAfter
	release, known := h.release, h.articles[id]
	if !fail && !hold && !known {
		h.articles[id] = true
		h.keep(id, article)
	}
	h.mu.Unlock()

	if fail {
		return "", io.ErrUnexpectedEOF // the line is gone
	}
	if hold {
		<-release // the test decides when this goes on
		// Then it arrives like any other: a held article is in flight, not
		// lost.
		h.mu.Lock()
		known = h.articles[id]
		h.articles[id] = true
		if !known {
			h.keep(id, article)
		}
		h.mu.Unlock()
		if known {
			return "", &nntp.Error{Op: "POST", Code: 441, Line: "Message-ID is not unique"}
		}
		return "", nil
	}
	if known {
		return "", &nntp.Error{Op: "POST", Code: 441, Line: "Message-ID is not unique"}
	}
	return "", nil
}

func setup(t *testing.T, h *fakeServer) (*Service, *state.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Upload.Recovery = 0 // PAR2 only costs time in the test
	cfg.Upload.BlockSize = 128
	cfg.Upload.Retries = -1 // no retries, so an abort actually aborts
	cfg.Server.Connections = 2
	d := New(*cfg, store, h.conn, slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.bodySample = -1 // the fake server holds no bodies
	return d, store, dir
}

// start runs the service (and, with watch, the incoming directory) and makes
// the test wait for both to end. Without that wait, a goroutine still writing
// into the state directory races t.TempDir's cleanup — which shows up as a
// flaky "directory not empty" long after the actual test passed.
func start(t *testing.T, d *Service, ctx context.Context, watch bool) {
	t.Helper()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); d.Run(ctx) }()
	if watch {
		wg.Add(1)
		go func() { defer wg.Done(); d.Watch(ctx) }()
	}
	t.Cleanup(wg.Wait)
}

func sourceFile(t *testing.T, dir string, size int) string {
	t.Helper()
	p := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func waitFor(t *testing.T, d *Service, want state.Status, id string) *state.Job {
	t.Helper()
	for i := 0; i < 300; i++ {
		a, err := d.store.Read(id)
		if err == nil && a.Status == want {
			return a
		}
		time.Sleep(20 * time.Millisecond)
	}
	a, _ := d.store.Read(id)
	t.Fatalf("job %s is at %q, expected %q (error: %q)", id, a.Status, want, a.Error)
	return nil
}

func TestAJobRunsToCompletion(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	source := sourceFile(t, dir, 800_000)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)

	a, err := d.Enqueue(source)
	if err != nil {
		t.Fatal(err)
	}
	done := waitFor(t, d, state.Done, a.ID)

	if done.Token == "" {
		t.Error("finished job without a token")
	}
	if _, err := token.ParseToken(done.Token); err != nil {
		t.Errorf("token can't be read: %v", err)
	}
	if h.count() != done.NSeg {
		t.Errorf("%d articles arrived, job names %d segments", h.count(), done.NSeg)
	}
}

// The actual point of the state store: after an abort, only what's missing
// gets caught up — and if something does arrive twice, the server answers
// with 441, which counts as success.
func TestResumeAfterAbort(t *testing.T) {
	h := newFakeServer()
	h.failAfter = 3 // the line drops after three articles
	d, store, dir := setup(t, h)
	source := sourceFile(t, dir, 800_000)

	ctx, cancel := context.WithCancel(context.Background())
	start(t, d, ctx, false)
	a, err := d.Enqueue(source)
	if err != nil {
		t.Fatal(err)
	}
	failed := waitFor(t, d, state.Failed, a.ID)
	cancel()

	if failed.Token == "" {
		t.Fatal("the token must still be there even after a failure — otherwise the " +
			"already-posted articles would be unfindable")
	}
	partial := h.count()
	if partial == 0 || partial >= failed.NSeg {
		t.Fatalf("%d of %d articles arrived — the abort didn't take effect as expected",
			partial, failed.NSeg)
	}

	// Second attempt, this time without an abort, with the same state directory.
	h2 := &fakeServer{articles: h.articles} // the same articles are already there
	d2 := New(d.cfg, store, h2.conn, d.log)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	start(t, d2, ctx2, false)
	if err := d2.Retry(a.ID); err != nil {
		t.Fatal(err)
	}
	done := waitFor(t, d2, state.Done, a.ID)

	if done.Token != failed.Token {
		t.Errorf("the token changed: %q → %q — the second run started a new upload "+
			"instead of continuing the old one",
			failed.Token, done.Token)
	}
	if h2.count() != done.NSeg {
		t.Errorf("%d articles total, expected %d", h2.count(), done.NSeg)
	}
}

// Two jobs must not overlap: PAR2's memory need and the connection count are
// computed for exactly one (analysis §8).
func TestOnlyOneJobAtATime(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)

	var concurrent, max int
	var mu sync.Mutex
	d.beforeRun = func() {
		mu.Lock()
		concurrent++
		if concurrent > max {
			max = concurrent
		}
		mu.Unlock()
	}
	d.afterRun = func() {
		mu.Lock()
		concurrent--
		mu.Unlock()
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)

	var ids []string
	for i, name := range []string{"a.mkv", "b.mkv", "c.mkv"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, make([]byte, 400_000+i), 0o600); err != nil {
			t.Fatal(err)
		}
		a, err := d.Enqueue(p)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	for _, id := range ids {
		waitFor(t, d, state.Done, id)
	}
	mu.Lock()
	defer mu.Unlock()
	if max != 1 {
		t.Errorf("up to %d jobs at once, only 1 is allowed", max)
	}
}

// A source whose size has changed since it was created yields a different
// ZIP stream — the resume would be worthless (Spec §6).
func TestChangedSourceIsRejected(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	source := sourceFile(t, dir, 400_000)

	a, err := d.Enqueue(source)
	if err != nil {
		t.Fatal(err)
	}
	// The file grows after being enqueued — the job still names the old size.
	if err := os.WriteFile(source, make([]byte, 400_001), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	got := waitFor(t, d, state.Failed, a.ID)
	if !strings.Contains(got.Error, "400001") || !strings.Contains(got.Error, "400000") {
		t.Errorf("error names neither size: %q", got.Error)
	}
}

func TestMissingSourceIsRejected(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	if _, err := d.Enqueue(filepath.Join(dir, "does-not-exist.mkv")); err == nil {
		t.Fatal("enqueueing a missing file must fail")
	}
}

// US3 v1 only allows three-character extensions. In the service, one without
// a three-character equivalent must not end the process but become a
// rejected job — at intake, not only once the job starts.
func TestWrongExtensionIsRejected(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	for _, name := range []string{"film.ts", "film.m-v", "film.äb"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, make([]byte, 1000), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Enqueue(p); err == nil {
			t.Errorf("%s was enqueued", name)
		}
	}
}

func TestMappedExtensionReachesTheToken(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	p := filepath.Join(dir, "film.webm")
	if err := os.WriteFile(p, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := d.Enqueue(p)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := d.tokenFor(a, d.Config(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if tok.Extension != "mkv" {
		t.Errorf("film.webm got extension %q, want mkv", tok.Extension)
	}
}

// What a kill -9 leaves behind: the job stays at "running" because nobody got
// to write anything else. That's the case Resume is for.
func TestResumePicksUpAJobLeftRunning(t *testing.T) {
	h := newFakeServer()
	d, store, dir := setup(t, h)
	source := sourceFile(t, dir, 800_000)

	a, err := d.Enqueue(source)
	if err != nil {
		t.Fatal(err)
	}
	a.Status = state.Running // as after a hard kill, without Run having started
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}

	d2 := New(d.cfg, store, h.conn, d.log)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d2, ctx, false)
	if err := d2.Resume(); err != nil {
		t.Fatal(err)
	}
	done := waitFor(t, d2, state.Done, a.ID)
	if h.count() != done.NSeg {
		t.Errorf("%d articles arrived, job names %d segments", h.count(), done.NSeg)
	}
}

// A job that fails for good must not come back by itself at every restart.
func TestResumeLeavesFailedJobsAlone(t *testing.T) {
	h := newFakeServer()
	d, store, dir := setup(t, h)
	source := sourceFile(t, dir, 400_000)

	a, err := d.Enqueue(source)
	if err != nil {
		t.Fatal(err)
	}
	a.Status = state.Failed
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}

	d2 := New(d.cfg, store, h.conn, d.log)
	if err := d2.Resume(); err != nil {
		t.Fatal(err)
	}
	if n := d2.Status().Pending; n != 0 {
		t.Errorf("%d jobs queued, a failed one should stay put", n)
	}
}

// A shutdown must not look like a failure: a job interrupted by SIGTERM stays
// Pending, because only then does Resume pick it up at the next start.
func TestShutdownLeavesTheJobResumable(t *testing.T) {
	h := newFakeServer()
	h.holdAfter = 1 // the run waits after the first article
	h.release = make(chan struct{})
	d, store, dir := setup(t, h)
	source := sourceFile(t, dir, 800_000)

	ctx, cancel := context.WithCancel(context.Background())
	start(t, d, ctx, false)
	a, err := d.Enqueue(source)
	if err != nil {
		t.Fatal(err)
	}
	// Shut down only once the run is stuck at the hold point — otherwise it
	// could be finished before the signal arrives.
	for i := 0; i < 300 && h.count() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	close(h.release) // the held workers run on and find the ended context

	var got *state.Job
	for i := 0; i < 300; i++ {
		got, err = store.Read(a.ID)
		if err == nil && got.Status != state.Running {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got.Status != state.Pending {
		t.Fatalf("status = %q after the shutdown, expected %q — Resume only sees "+
			"running and pending, a failed job would stay put forever",
			got.Status, state.Pending)
	}

	// And the next start really does pick it up.
	h2 := &fakeServer{articles: h.articles}
	d2 := New(d.cfg, store, h2.conn, d.log)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	start(t, d2, ctx2, false)
	if err := d2.Resume(); err != nil {
		t.Fatal(err)
	}
	done := waitFor(t, d2, state.Done, a.ID)
	if done.Token == "" {
		t.Error("finished job without a token")
	}
}

// Cancel on the running job is a deliberate stop by a person, not a failure.
// Cancel on the running job is a deliberate stop by a person, not a failure — and not a refusal either.
func TestCancelMarksTheJobStopped(t *testing.T) {
	h := newFakeServer()
	h.holdAfter = 1
	h.release = make(chan struct{})
	d, _, dir := setup(t, h)
	source := sourceFile(t, dir, 800_000)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	a, err := d.Enqueue(source)
	if err != nil {
		t.Fatal(err)
	}
	// Cancel only once the run is stuck at the hold point — otherwise it could
	// be finished or failed before the cancel even arrives.
	for i := 0; i < 300 && h.count() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if err := d.Cancel(a.ID); err != nil {
		t.Fatal(err)
	}
	close(h.release) // the held workers run on and find the ended context
	got := waitFor(t, d, state.Stopped, a.ID)
	if got.Token == "" {
		t.Error("even a stopped job must keep its token — its articles are out there")
	}
	if got.Error != "" || got.Finished.IsZero() {
		t.Errorf("error %q, finished %v; a stop explains nothing and has an end", got.Error, got.Finished)
	}
}

// What sits in the incoming directory should be uploaded on its own and
// cleared away afterward.
func TestIncomingDirectoryIsProcessed(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	d.cfg.InDir = filepath.Join(dir, "in")
	d.cfg.DoneDir = filepath.Join(dir, "done")
	d.cfg.Watch.SettleSeconds = 0 // immediate in the test
	if err := os.MkdirAll(d.cfg.InDir, 0o700); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, true)

	source := filepath.Join(d.cfg.InDir, "film.mkv")
	if err := os.WriteFile(source, make([]byte, 500_000), 0o600); err != nil {
		t.Fatal(err)
	}

	// Wait for the job that appears on its own.
	var id string
	for i := 0; i < 300 && id == ""; i++ {
		all, _ := d.store.All()
		if len(all) > 0 {
			id = all[0].ID
		}
		time.Sleep(20 * time.Millisecond)
	}
	if id == "" {
		t.Fatal("the incoming directory was not processed")
	}
	waitFor(t, d, state.Done, id)

	// Afterward it's under done/ and no longer under in/.
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(source); os.IsNotExist(err) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Error("the source is still in the incoming directory")
	}
	if _, err := os.Stat(filepath.Join(d.cfg.DoneDir, "film.mkv")); err != nil {
		t.Errorf("the source didn't land under done: %v", err)
	}
}

// The pre-script's veto power.
func TestPreScriptCanPreventTheUpload(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	s := filepath.Join(dir, "no.sh")
	if err := os.WriteFile(s, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	d.cfg.Script.Pre = s

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)

	a, err := d.Enqueue(sourceFile(t, dir, 400_000))
	if err != nil {
		t.Fatal(err)
	}
	got := waitFor(t, d, state.Failed, a.ID)
	// The path, not the word "script": the message is translated.
	if !strings.Contains(got.Error, s) {
		t.Errorf("error doesn't name the script: %q", got.Error)
	}
	if h.count() != 0 {
		t.Errorf("%d articles posted even though the pre-script said no", h.count())
	}
}

// The post-script gets the token — automation depends on that.
func TestPostScriptGetsTheToken(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	out := filepath.Join(dir, "token.txt")
	s := filepath.Join(dir, "remember.sh")
	if err := os.WriteFile(s,
		[]byte("#!/bin/sh\nprintf '%s %s' \"$US3_STATUS\" \"$US3_TOKEN\" > \""+out+".tmp\"\n"+
			"mv \""+out+".tmp\" \""+out+"\"\n"),
		0o755); err != nil {
		t.Fatal(err)
	}
	d.cfg.Script.Post = s

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)

	a, err := d.Enqueue(sourceFile(t, dir, 400_000))
	if err != nil {
		t.Fatal(err)
	}
	done := waitFor(t, d, state.Done, a.ID)

	// The post-script runs after the job is written as done, so the test
	// may look before it has started; under load that takes seconds. It
	// writes through a rename, so a file that exists is a whole one.
	var b []byte
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if b, err = os.ReadFile(out); err == nil || time.Now().After(deadline) {
			break
		}
	}
	parts := strings.Fields(string(b))
	if len(parts) != 2 {
		t.Fatalf("the post-script wrote %q", b)
	}
	if parts[0] != "done" {
		t.Errorf("US3_STATUS = %q", parts[0])
	}
	if parts[1] != done.Token {
		t.Errorf("US3_TOKEN = %q, expected %q", parts[1], done.Token)
	}
}

// A post-script that fails doesn't invalidate a successful upload — the
// articles are already in Usenet.
func TestErrorInPostScriptDoesNotSinkTheUpload(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	s := filepath.Join(dir, "broken.sh")
	if err := os.WriteFile(s, []byte("#!/bin/sh\nexit 7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	d.cfg.Script.Post = s

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	a, err := d.Enqueue(sourceFile(t, dir, 400_000))
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, d, state.Done, a.ID) // done, not failed
}

// A file the incoming directory offers but Enqueue turns down has to become a
// visible rejected job. Whoever dropped it looks at the queue, not at the
// service's log (docs/daemon-analysis.md §5).
func TestRejectedFileBecomesAVisibleJob(t *testing.T) {
	h := newFakeServer()
	d, store, dir := setup(t, h)
	d.cfg.InDir = filepath.Join(dir, "in")
	d.cfg.Watch.SettleSeconds = 0
	if err := os.MkdirAll(d.cfg.InDir, 0o700); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, true)

	// US3 v1 only allows three-character extensions, and "ts" has no mapping.
	bad := filepath.Join(d.cfg.InDir, "film.ts")
	if err := os.WriteFile(bad, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}

	// Create writes the job as pending first, so wait for the final state.
	var got *state.Job
	for i := 0; i < 300; i++ {
		all, _ := store.All()
		if len(all) > 0 {
			got = all[0]
			if got.Status != state.Pending {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got == nil {
		t.Fatal("the rejected file produced no job at all — it's only in the log")
	}
	if got.Status != state.Rejected {
		t.Errorf("status = %q, expected %q", got.Status, state.Rejected)
	}
	if got.Error == "" {
		t.Error("the rejection names no reason")
	}
	if h.count() != 0 {
		t.Errorf("%d articles posted for a rejected file", h.count())
	}
}

// After a restart the incoming directory still holds what failed or was
// turned down. A second job for the same file would pile up — one more at
// every restart.
func TestKnownFilesAreNotEnqueuedTwice(t *testing.T) {
	h := newFakeServer()
	d, store, dir := setup(t, h)
	d.cfg.InDir = filepath.Join(dir, "in")
	d.cfg.Watch.SettleSeconds = 0
	if err := os.MkdirAll(d.cfg.InDir, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(d.cfg.InDir, "film.ts") // rejected, stays put
	if err := os.WriteFile(bad, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}

	first := func() int {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		start(t, d, ctx, true)
		for i := 0; i < 300; i++ {
			all, _ := store.All()
			if len(all) > 0 && all[0].Status != state.Pending {
				return len(all)
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("the file wasn't picked up at all")
		return 0
	}()
	if first != 1 {
		t.Fatalf("%d jobs after the first pass, expected 1", first)
	}

	// A restart: same directory, same file, fresh service.
	d2 := New(d.cfg, store, h.conn, d.log)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	start(t, d2, ctx2, true)
	time.Sleep(500 * time.Millisecond)

	all, err := store.All()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Errorf("%d jobs after the restart, expected still 1 — the same file "+
			"was enqueued again", len(all))
	}
}

// A running job keeps the server it started with, even when it has to
// dial again; the next job takes what was applied meanwhile.
func TestARunningJobKeepsItsServer(t *testing.T) {
	h := newFakeServer()
	h.holdAfter = 1
	h.release = make(chan struct{})
	d, _, dir := setup(t, h)
	// One retry, so the POST that fails after Apply makes its worker dial
	// again — the pool's first connections are all made before Apply.
	d.cfg.Upload.Retries = 1
	var mu sync.Mutex
	var hosts []string
	d.poster = func(s config.ServerConfig) (upload.Articles, error) {
		mu.Lock()
		hosts = append(hosts, s.PostHost)
		mu.Unlock()
		return h.conn(s)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	first, err := d.Enqueue(sourceFile(t, dir, 800_000))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300 && h.count() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	next := d.Config()
	next.Server.PostHost = "elsewhere.example.invalid"
	d.Apply(next)
	mu.Lock()
	beforeApply := len(hosts)
	mu.Unlock()
	h.mu.Lock()
	h.failOnce = true
	h.mu.Unlock()
	close(h.release)
	waitFor(t, d, state.Done, first.ID)
	mu.Lock()
	if len(hosts) <= beforeApply {
		t.Fatalf("the running job never dialled again after Apply (%d dials)", len(hosts))
	}
	for _, host := range hosts {
		if host != config.Defaults().Server.PostHost {
			t.Errorf("the running job dialled %q", host)
		}
	}
	hosts = nil
	mu.Unlock()

	h.mu.Lock()
	h.holdAfter = 0
	h.mu.Unlock()
	p := filepath.Join(dir, "second.mkv")
	if err := os.WriteFile(p, make([]byte, 300_000), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := d.Enqueue(p)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, d, state.Done, second.ID)
	mu.Lock()
	defer mu.Unlock()
	if len(hosts) == 0 || hosts[0] != "elsewhere.example.invalid" {
		t.Errorf("the next job dialled %q, want the applied host", hosts)
	}
}

func TestChangedFiresWhenAJobIsWritten(t *testing.T) {
	d, _, dir := setup(t, newFakeServer())
	ch := d.Changed()
	if _, err := d.Enqueue(sourceFile(t, dir, 1000)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("enqueueing a job did not signal a change")
	}
	ch = d.Changed()
	d.Apply(d.Config())
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("applying settings did not signal a change")
	}
}

// A resumed job's bar starts at what the bitmap holds, and its total is
// known — it was "0 of 0" before.
func TestProgressAfterRetryCountsWhatIsPosted(t *testing.T) {
	h := newFakeServer()
	h.failAfter = 3
	d, _, dir := setup(t, h)
	d.cfg.Server.Connections = 1
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	a, err := d.Enqueue(sourceFile(t, dir, 800_000))
	if err != nil {
		t.Fatal(err)
	}
	failed := waitFor(t, d, state.Failed, a.ID)
	posted := h.count()

	h.mu.Lock()
	h.failAfter = 0
	h.holdAfter = h.seen + 1
	h.release = make(chan struct{})
	h.mu.Unlock()
	defer close(h.release)
	if err := d.Retry(a.ID); err != nil {
		t.Fatal(err)
	}
	var st Status
	for i := 0; i < 300; i++ {
		if st = d.Status(); st.Current != nil && st.Posted > posted {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.Total != failed.NSeg+failed.NPar2 {
		t.Errorf("total %d, want %d", st.Total, failed.NSeg+failed.NPar2)
	}
	if st.Posted <= posted {
		t.Errorf("posted %d after %d were already out", st.Posted, posted)
	}
}

// Status is read by the pages while the job runs; under -race, a status
// that shared the job the run writes to would show here.
func TestStatusCanBeReadWhileAJobRuns(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	a, err := d.Enqueue(sourceFile(t, dir, 800_000))
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for i := 0; i < 20_000; i++ {
		st := d.Status()
		if st.Current != nil {
			seen = true
			_ = st.Current.Status + state.Status(st.Current.Token)
		} else if seen {
			break
		}
		time.Sleep(100 * time.Microsecond)
	}
	if !seen {
		t.Error("the running job never showed in the status")
	}
	waitFor(t, d, state.Done, a.ID)
}

func TestRemovingAPendingJobStopsIt(t *testing.T) {
	h := newFakeServer()
	h.holdAfter = 1
	h.release = make(chan struct{})
	d, store, dir := setup(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	defer close(h.release)
	if _, err := d.Enqueue(sourceFile(t, dir, 800_000)); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "second.mkv")
	os.WriteFile(p, make([]byte, 1000), 0o600)
	second, err := d.Enqueue(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Cancel(second.ID); err != nil {
		t.Fatal(err)
	}
	got, err := store.Read(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != state.Stopped || got.Finished.IsZero() {
		t.Errorf("status %q, finished %v", got.Status, got.Finished)
	}
	if st := d.Status(); st.Pending != 0 {
		t.Errorf("%d still pending", st.Pending)
	}
}

func TestRetryTakesOnlyFailedAndStopped(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	for status, ok := range map[state.Status]bool{
		state.Failed: true, state.Stopped: true, state.Done: false, state.Rejected: false,
	} {
		a, err := store.Create(sourceFile(t, dir, 1000), 1000)
		if err != nil {
			t.Fatal(err)
		}
		a.Status = status
		store.Write(a)
		if err := d.Retry(a.ID); (err == nil) != ok {
			t.Errorf("retry of a %s job: %v", status, err)
		}
	}
}

func TestTheJobKeepsTheSenderItWasEnqueuedWith(t *testing.T) {
	d, _, dir := setup(t, newFakeServer())
	a, err := d.Enqueue(sourceFile(t, dir, 1000))
	if err != nil {
		t.Fatal(err)
	}
	if a.From != d.Config().Upload.From || a.Group != d.Config().Upload.Group {
		t.Errorf("from %q, group %q", a.From, a.Group)
	}
}

// A job taken from the queue is the current one at once: a page reading in
// between must not lose it (docs/pumpwerk-ui-design.md §4). beforeRun slows
// the start of each run, so a gap before it would be wide.
func TestATakenJobIsNeverOutOfSight(t *testing.T) {
	h := newFakeServer()
	d, store, dir := setup(t, h)
	d.beforeRun = func() { time.Sleep(30 * time.Millisecond) }
	var ids []string
	for i, name := range []string{"a.mkv", "b.mkv", "c.mkv"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, make([]byte, 50_000+i), 0o600); err != nil {
			t.Fatal(err)
		}
		a, err := d.Enqueue(p)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		// Queue before Status: a job moves from the queue to the current
		// slot and then to its end, so read in that order nothing is missed
		// by the reading itself.
		q := d.Queue()
		st := d.Status()
		finished := 0
		for _, id := range ids {
			if slices.Contains(q, id) || st.Current != nil && st.Current.ID == id {
				continue
			}
			a, err := store.Read(id)
			if err != nil {
				t.Fatal(err)
			}
			if a.Status == state.Pending || a.Status == state.Running {
				t.Fatalf("job %s is %s, but neither queued nor current", id, a.Status)
			}
			finished++
		}
		if finished == len(ids) {
			return
		}
		time.Sleep(200 * time.Microsecond)
	}
	t.Fatal("the jobs did not finish")
}

// Cancel on a job that was just taken, before its run began, stops it
// without a single article posted.
func TestCancellingAJustTakenJobStopsIt(t *testing.T) {
	h := newFakeServer()
	d, store, dir := setup(t, h)
	entered, gate := make(chan struct{}), make(chan struct{})
	d.beforeRun = func() { close(entered); <-gate }
	a, err := d.Enqueue(sourceFile(t, dir, 400_000))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	var once sync.Once
	open := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(open) // before start's wait, should the test end early
	<-entered
	if err := d.Cancel(a.ID); err != nil {
		t.Fatal(err)
	}
	open()
	got := waitFor(t, d, state.Stopped, a.ID)
	if h.count() != 0 {
		t.Errorf("%d articles posted after the cancel", h.count())
	}
	if got.Finished.IsZero() || got.Error != "" {
		t.Errorf("finished %v, error %q", got.Finished, got.Error)
	}
	if n, _ := store.Read(a.ID); n.Attempts != 0 {
		t.Errorf("%d attempts counted for a run that never began", n.Attempts)
	}
}

// Two clicks on retry, or the page and the API at once, queue the job once
// — a second entry would post it again after a cancel.
func TestConcurrentRetriesQueueTheJobOnce(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	a, err := store.Create(sourceFile(t, dir, 1000), 1000)
	if err != nil {
		t.Fatal(err)
	}
	a.Status = state.Stopped
	store.Write(a)
	const n = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	gate := make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			if d.Retry(a.ID) == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	close(gate)
	wg.Wait()
	if ok != 1 {
		t.Errorf("%d of %d retries went through, want 1", ok, n)
	}
	if got := d.Queue(); !slices.Equal(got, []string{a.ID}) {
		t.Errorf("queue %v, want the job once", got)
	}
}

// Cancelled after a double retry, the job stays stopped and posts nothing.
func TestACancelAfterADoubleRetrySticks(t *testing.T) {
	h := newFakeServer()
	d, store, dir := setup(t, h)
	a, err := store.Create(sourceFile(t, dir, 50_000), 50_000)
	if err != nil {
		t.Fatal(err)
	}
	a.Group, a.From = d.Config().Upload.Group, d.Config().Upload.From
	a.Status = state.Stopped
	store.Write(a)
	var wg sync.WaitGroup
	gate := make(chan struct{})
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); <-gate; d.Retry(a.ID) }()
	}
	close(gate)
	wg.Wait()
	if err := d.Cancel(a.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	waitIdle(t, d)
	if h.count() != 0 {
		t.Errorf("%d articles posted after the cancel", h.count())
	}
	if got, _ := store.Read(a.ID); got.Status != state.Stopped {
		t.Errorf("status %q (%s), want %q", got.Status, got.Error, state.Stopped)
	}
}

// A queued job whose stored status is no longer pending is not run.
func TestAQueuedJobNoLongerPendingIsSkipped(t *testing.T) {
	h := newFakeServer()
	d, store, dir := setup(t, h)
	a, err := d.Enqueue(sourceFile(t, dir, 50_000))
	if err != nil {
		t.Fatal(err)
	}
	a.Status = state.Stopped
	store.Write(a)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	waitIdle(t, d)
	if h.count() != 0 {
		t.Errorf("%d articles posted for a stopped job", h.count())
	}
	if got, _ := store.Read(a.ID); got.Status != state.Stopped || got.Attempts != 0 {
		t.Errorf("status %q after %d attempts, want it untouched", got.Status, got.Attempts)
	}
}

// waitIdle waits until the queue is empty and nothing runs, then a little
// longer, so a run that would start late still shows.
func waitIdle(t *testing.T, d *Service) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if st := d.Status(); st.Current == nil && st.Pending == 0 {
			time.Sleep(200 * time.Millisecond)
			if st := d.Status(); st.Current == nil && st.Pending == 0 {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the service did not become idle")
}
