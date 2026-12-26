package daemon

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/health"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/token"
)

// The repair state is what the human needs to see: as long as the source is
// there, any loss is healable. Without it, only PAR2 carries.
func TestRepairState(t *testing.T) {
	h := newFakeServer()
	d, store, dir := setup(t, h)
	source := sourceFile(t, dir, 400_000)

	a, err := store.Create(source, 400_000)
	if err != nil {
		t.Fatal(err)
	}
	a.NSeg, a.NPar2 = 40, 4

	// The block counts come from health.Report — a lost segment is not one
	// lost block, so the answer must not be recomputed from article counts.
	heavy := health.Report{LostBlocks: 30, RecoveryBlocks: 4, LostRecovery: 4, LostRecoveryBlocks: 4}
	light := health.Report{LostBlocks: 1, RecoveryBlocks: 4, LostRecovery: 0}

	// Source present → repairable via the source, no matter how much is missing.
	if got := d.repairState(a, heavy); got != "source" {
		t.Errorf("with the source present: %q, expected \"source\"", got)
	}

	// Source gone, little missing → PAR2 carries.
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if got := d.repairState(a, light); got != "par2" {
		t.Errorf("without the source, 1 block missing: %q, expected \"par2\"", got)
	}

	// Source gone, more missing than PAR2 can cover.
	if got := d.repairState(a, heavy); got != "none" {
		t.Errorf("without the source, 30 blocks missing: %q, expected \"none\"", got)
	}

	// Source present, but with a different size → it no longer counts (Spec §6).
	if err := os.WriteFile(source, make([]byte, 400_001), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := d.repairState(a, light); got != "par2" {
		t.Errorf("with a changed size: %q — the source must no longer count", got)
	}

	// Without any PAR2 there's nothing left once the source is gone.
	a.NPar2 = 0
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if got := d.repairState(a, health.Report{}); got != "none" {
		t.Errorf("no PAR2 and no source: %q, expected \"none\"", got)
	}
}

// Only reposted what the guardrails allow: articles are not retrievable.
func TestRepostGuardrails(t *testing.T) {
	h := newFakeServer()
	d, store, dir := setup(t, h)
	d.cfg.Aftercare.MaxReposts = 3

	source := sourceFile(t, dir, 400_000)
	a, err := store.Create(source, 400_000)
	if err != nil {
		t.Fatal(err)
	}
	a.Status = state.Done
	a.NSeg, a.NPar2 = 40, 4
	a.SegmentsMissing = 2
	a.Repairable = "source"

	if err := d.mayRepost(a, d.Config()); err != nil {
		t.Errorf("the first repost should be allowed: %v", err)
	}

	a.Reposts = 3
	if err := d.mayRepost(a, d.Config()); err == nil {
		t.Error("after the third repost it must stop")
	}

	a.Reposts = 0
	a.Repairable = "par2"
	if err := d.mayRepost(a, d.Config()); err == nil {
		t.Error("without a usable source, nothing can be reposted — " +
			"restoring from PAR2 doesn't exist yet")
	}

	a.Repairable = "source"
	a.SegmentsMissing, a.PAR2Missing = 0, 0
	if err := d.mayRepost(a, d.Config()); err == nil {
		t.Error("without a loss there's nothing to repost")
	}
}

func TestAftercareSkipsUnfinishedJobs(t *testing.T) {
	h := newFakeServer()
	d, store, dir := setup(t, h)
	a, err := store.Create(sourceFile(t, dir, 1000), 1000)
	if err != nil {
		t.Fatal(err)
	}
	a.Status = state.Pending // never ran, no token
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}
	// Must not try to check anything — there's no token.
	if err := d.CheckJob(context.Background(), a); err == nil {
		t.Error("a job without a token can't be checked")
	}
}

// doneJob places a finished upload with a token in the store, together with
// the source file the repair state depends on.
func doneJob(t *testing.T, store *state.Store, dir string, size int) (*state.Job, token.Token) {
	t.Helper()
	src := sourceFile(t, dir, size)
	a, err := store.Create(src, int64(size))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := token.New(uint64(size), 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	a.Token = tok.String()
	a.Status = state.Done
	a.NSeg = int(tok.NSeg())
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}
	return a, tok
}

// segmentIDs names every article a complete upload of tok consists of.
func segmentIDs(tok token.Token) []string {
	ids := make([]string, 0, tok.NSeg())
	for i := int64(0); i < tok.NSeg(); i++ {
		ids = append(ids, tok.SegmentID(uint64(i), 0))
	}
	return ids
}

// The aftercare against a server that has everything: nothing missing, and
// the check is recorded so the next round doesn't repeat it right away.
func TestCheckJobFindsACompleteUpload(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	a, tok := doneJob(t, store, dir, 400_000)

	srv, err := nntptest.Start(segmentIDs(tok)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	d.SetReader(readFrom(srv))

	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if a.SegmentsMissing != 0 || a.PAR2Missing != 0 {
		t.Errorf("missing %d segments and %d PAR2 parts, expected none",
			a.SegmentsMissing, a.PAR2Missing)
	}
	if a.LastCheck.IsZero() {
		t.Error("LastCheck not recorded — the next round would check again immediately")
	}
	if a.Repairable != "source" {
		t.Errorf("Repairable = %q, expected \"source\"", a.Repairable)
	}
	if got, want := len(srv.Heads()), int(tok.NSeg()); got != want {
		t.Errorf("%d articles asked about, expected %d", got, want)
	}

	// It has to be on disk, not just in the struct: the aftercare reads the
	// jobs back from the store on every round.
	stored, err := store.Read(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.LastCheck.IsZero() {
		t.Error("the check was not written to the store")
	}
}

// Two articles gone: the count lands in the job, and with the source still
// in place the loss stays healable.
func TestCheckJobCountsWhatIsMissing(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	d.cfg.Aftercare.AutoRepost = false
	a, tok := doneJob(t, store, dir, 400_000)

	ids := segmentIDs(tok)
	if len(ids) < 3 {
		t.Fatalf("%d segments, the test needs at least 3", len(ids))
	}
	srv, err := nntptest.Start(ids...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	srv.Remove(ids[0], ids[2])
	d.SetReader(readFrom(srv))

	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if a.SegmentsMissing != 2 {
		t.Errorf("SegmentsMissing = %d, expected 2", a.SegmentsMissing)
	}
	if a.Repairable != "source" {
		t.Errorf("Repairable = %q, expected \"source\" — the source is unchanged", a.Repairable)
	}
}

// A server that is unwell knows nothing about the articles either. That has
// to arrive as an error, not as a loss — and above all the job must not be
// marked checked, or the next round would skip it while nothing is known.
func TestCheckJobKeepsNothingFromAFailedCheck(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	a, tok := doneJob(t, store, dir, 400_000)

	srv, err := nntptest.Start(segmentIDs(tok)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	srv.FailAll(true)
	d.SetReader(readFrom(srv))

	if err := d.CheckJob(context.Background(), a); err == nil {
		t.Fatal("CheckJob reported success although every STAT failed")
	}
	if !a.LastCheck.IsZero() {
		t.Error("the job counts as checked although nothing was checked")
	}
	if a.SegmentsMissing != 0 {
		t.Errorf("SegmentsMissing = %d — a failed check must not report a loss",
			a.SegmentsMissing)
	}
}

// The service must not rescue unless it was asked to: a rescue fetches
// practically the whole upload back out of Usenet.
func TestRescueStaysOffUnlessAsked(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	d.cfg.Aftercare.AutoRepost = true

	a, err := store.Create(sourceFile(t, dir, 1000), 1000)
	if err != nil {
		t.Fatal(err)
	}
	a.SegmentsMissing = 2
	a.Repairable = "par2" // source gone, PAR2 would still carry it

	d.cfg.Aftercare.AutoRescue = false
	if err := d.mayRepost(a, d.Config()); err == nil {
		t.Error("a rescue was allowed although Aftercare.AutoRescue is off")
	}
	d.cfg.Aftercare.AutoRescue = true
	if err := d.mayRepost(a, d.Config()); err != nil {
		t.Errorf("a rescue was refused although it is switched on: %v", err)
	}

	// Beyond PAR2 nothing helps, switch or no switch.
	a.Repairable = "none"
	if err := d.mayRepost(a, d.Config()); err == nil {
		t.Error("a repost was allowed although nothing can carry it")
	}
}

// postInto files every posted article under the message ID its own header
// names, the way a server would.
type postInto struct{ srv *nntptest.Server }

func (p postInto) Close() error { return nil }

func (p postInto) Post(a string) (string, error) {
	head, _, ok := strings.Cut(a, "\r\n\r\n")
	if !ok {
		return "", errors.New("article without a blank line")
	}
	for _, line := range strings.Split(head, "\r\n") {
		if id, ok := strings.CutPrefix(line, "Message-ID: "); ok {
			p.srv.Put(id, a)
			return "", nil
		}
	}
	return "", errors.New("article without a Message-ID")
}

// The whole chain without a source: aftercare finds the loss, the segments
// are recomputed from the PAR2 set and posted again one generation up. Up
// to now this was the case the service could only report.
func TestAftercareRescuesWhatTheSourceCannot(t *testing.T) {
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })

	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Upload.Recovery = 40
	cfg.Upload.BlockSize = 128
	cfg.Server.Connections = 2
	cfg.Aftercare.AutoRepost = true
	cfg.Aftercare.AutoRescue = true
	cfg.Upload.Group = "alt.binaries.test"
	cfg.Upload.From = "p@example.invalid"

	senders := &sendersOf{}
	poster := func(config.ServerConfig) (upload.Articles, error) { return senders.wrap(postInto{srv}), nil }
	d := New(*cfg, store, poster, slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.SetReader(readFrom(srv))

	// A real upload into the server, then the source disappears.
	data := make([]byte, 600*1024)
	rand.New(rand.NewSource(21)).Read(data)
	tok, err := token.New(uint64(len(data)), 128, "mkv", 40)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upload.Run(context.Background(), bytes.NewReader(data), upload.Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 2, Retries: -1, RetryPause: time.Millisecond,
		Poster: func() (upload.Articles, error) { return poster(cfg.Server) },
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}

	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery),
		par2.DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	a, err := store.Create(filepath.Join(dir, "gone.mkv"), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	a.Token = tok.String()
	a.Group, a.From = cfg.Upload.Group, "p@example.invalid"
	a.Status = state.Done
	a.NSeg = int(tok.NSeg())
	a.NPar2 = geo.PostedParts(tok.ArticleName(), tok.BlockLen())
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}

	// Two segments fall out of Usenet. The source never existed as a file,
	// so only PAR2 can carry this.
	missing := []int{1, 3}
	for _, i := range missing {
		srv.Remove(tok.SegmentID(uint64(i), 0))
	}
	// The sender belongs to the job (docs/pumpwerk-ui-design.md §10.21).
	changed := d.Config()
	changed.Upload.From = "changed@example.invalid"
	d.Apply(changed)
	senders.reset()

	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	senders.expect(t, "p@example.invalid")

	if a.Repairable != "par2" {
		t.Fatalf("Repairable = %q, expected \"par2\" — the source is gone", a.Repairable)
	}
	if a.Reposts != 1 {
		t.Errorf("Reposts = %d, expected 1", a.Reposts)
	}
	if a.SegmentsMissing != 0 {
		t.Errorf("SegmentsMissing = %d after the rescue, expected 0", a.SegmentsMissing)
	}

	// The proof is on the server: the segments are back, one generation up.
	for _, i := range missing {
		if !srv.Has(tok.SegmentID(uint64(i), 1)) {
			t.Errorf("segment %d was not reposted under generation 1", i)
		}
	}
}

func readFrom(s *nntptest.Server) Reader {
	return func(config.ServerConfig) (*nntp.Conn, error) { return s.Dial() }
}

// sendersOf records the From line of every article posted through it.
type sendersOf struct {
	mu   sync.Mutex
	from []string
}

func (s *sendersOf) wrap(next upload.Articles) upload.Articles {
	return senderRecorder{next, s}
}

func (s *sendersOf) reset() {
	s.mu.Lock()
	s.from = nil
	s.mu.Unlock()
}

// expect checks that something was posted, and all of it under want.
func (s *sendersOf) expect(t *testing.T, want string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.from) == 0 {
		t.Fatal("nothing was posted")
	}
	for _, f := range s.from {
		if f != want {
			t.Fatalf("posted from %q, want the job's sender %q", f, want)
		}
	}
}

type senderRecorder struct {
	upload.Articles
	s *sendersOf
}

func (r senderRecorder) Post(a string) (string, error) {
	for _, line := range strings.Split(a, "\r\n") {
		if from, ok := strings.CutPrefix(line, "From: "); ok {
			r.s.mu.Lock()
			r.s.from = append(r.s.from, from)
			r.s.mu.Unlock()
			break
		}
	}
	return r.Articles.Post(a)
}

// gatedPoster counts posts and holds every post after the first hold ones
// until release is closed.
type gatedPoster struct {
	next    upload.Articles
	mu      sync.Mutex
	posts   int
	hold    int // posts allowed before holding; < 0 = never hold
	release chan struct{}
}

func (g *gatedPoster) Close() error { return g.next.Close() }

func (g *gatedPoster) Post(a string) (string, error) {
	g.mu.Lock()
	g.posts++
	wait := g.hold >= 0 && g.posts > g.hold
	g.mu.Unlock()
	if wait {
		<-g.release
	}
	return g.next.Post(a)
}

func (g *gatedPoster) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.posts
}

// repostScene is a done job with its first segment missing from news, the
// source still there and AutoRepost on.
func repostScene(t *testing.T) (*Service, *state.Store, *gatedPoster, *state.Job, *sendersOf) {
	t.Helper()
	d, store, dir := setup(t, newFakeServer())
	a, tok := doneJob(t, store, dir, 400_000)
	a.Group, a.From = "alt.binaries.test", "job@example.invalid"
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}
	ids := segmentIDs(tok)
	srv, err := nntptest.Start(ids...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	srv.Remove(ids[0])
	d.SetReader(readFrom(srv))
	senders := &sendersOf{}
	gate := &gatedPoster{next: postInto{srv}, hold: -1, release: make(chan struct{})}
	d.poster = func(config.ServerConfig) (upload.Articles, error) { return senders.wrap(gate), nil }

	changed := d.Config()
	changed.Upload.From = "changed@example.invalid"
	changed.Aftercare.AutoRepost = true
	d.Apply(changed)
	return d, store, gate, a, senders
}

// A repost from the source goes out under the job's sender, like its group,
// even after Upload.From changed (docs/pumpwerk-ui-design.md §10.21).
func TestARepostKeepsTheJobsSender(t *testing.T) {
	d, _, _, a, senders := repostScene(t)
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if a.Reposts != 1 {
		t.Fatalf("Reposts = %d, want 1", a.Reposts)
	}
	senders.expect(t, "job@example.invalid")
}

func TestAPausedServiceDefersARepost(t *testing.T) {
	d, store, news, a, _ := repostScene(t)
	d.Pause()
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	got, _ := store.Read(a.ID)
	if !got.RepostDue || got.Reposts != 0 || news.count() != 0 {
		t.Fatalf("due %v, reposts %d, %d posts — a paused service posts nothing", got.RepostDue, got.Reposts, news.count())
	}
	if d.dueForAftercare(got, time.Now(), 168*time.Hour, d.Config()) {
		t.Error("a deferred repost must wait while the pause lasts")
	}
	d.Continue()
	if !d.dueForAftercare(got, time.Now(), 168*time.Hour, d.Config()) {
		t.Error("a deferred repost must come up in the next round, not after the interval")
	}
	if err := d.CheckJob(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	got, _ = store.Read(a.ID)
	if got.RepostDue || got.Reposts != 1 {
		t.Errorf("due %v, reposts %d after continue", got.RepostDue, got.Reposts)
	}
}

func TestARunningRepostShowsInTheStatus(t *testing.T) {
	d, _, news, a, _ := repostScene(t)
	news.mu.Lock()
	news.hold = 0 // the first post waits, so the repost stays visible
	news.mu.Unlock()
	done := make(chan error)
	go func() { done <- d.CheckJob(context.Background(), a) }()
	var st Status
	for i := 0; i < 300; i++ {
		if st = d.Status(); st.Repost != nil && news.count() >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.Repost == nil || st.Repost.ID != a.ID || st.Repost.Total == 0 {
		t.Fatalf("status %+v during a repost", st.Repost)
	}
	close(news.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if d.Status().Repost != nil {
		t.Error("the repost is over, the status still names it")
	}
}

// docs/daemon-analysis.md §8: never beside an upload. Continue pressed
// during a long check lets the next job start before the repost would.
func TestAnUploadThatStartedDuringTheCheckDefersTheRepost(t *testing.T) {
	d, store, news, a, _ := repostScene(t)
	d.mu.Lock()
	d.current = &state.Job{ID: "20261018-090000-aaaaaa"}
	d.mu.Unlock()
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	got, _ := store.Read(a.ID)
	if !got.RepostDue || got.Reposts != 0 || news.count() != 0 {
		t.Fatalf("due %v, reposts %d, %d posts — a repost went out beside an upload", got.RepostDue, got.Reposts, news.count())
	}
}

// The other half of §8: a job enqueued while a repost posts waits for it,
// and the repost's end wakes the queue.
func TestNoJobStartsBesideARunningRepost(t *testing.T) {
	d, _, news, a, _ := repostScene(t)
	news.mu.Lock()
	news.hold = 0
	news.mu.Unlock()
	done := make(chan error)
	go func() { done <- d.CheckJob(context.Background(), a) }()
	for i := 0; i < 300 && (d.Status().Repost == nil || news.count() < 1); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if d.Status().Repost == nil {
		t.Fatal("the repost never started")
	}
	job, err := d.Enqueue(sourceFile(t, t.TempDir(), 200_000))
	if err != nil {
		t.Fatal(err)
	}
	<-d.wake // the Enqueue's
	if _, _, _, ok := d.next(context.Background()); ok {
		t.Fatal("a job started beside a running repost")
	}
	close(news.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-d.wake:
	default:
		t.Fatal("the repost's end does not wake the queue")
	}
	got, _, cancel, ok := d.next(context.Background())
	if !ok || got.ID != job.ID {
		t.Fatalf("after the repost next gave %v, %v; want the queued job", got, ok)
	}
	cancel()
}

// aftercareScene is a confirmScene whose job has left waiting with state st,
// with the clock two days past its finish.
func aftercareScene(t *testing.T, st state.Second) *confirmScene {
	t.Helper()
	sc := newConfirmScene(t)
	a := sc.job
	a.SecondState = st
	if st == state.SecondOK {
		a.SecondConfirmed, a.SecondLastCheck = t0.Add(time.Hour), t0.Add(time.Hour)
	}
	if st == "" {
		a.SecondHost, a.SecondSince = "", time.Time{}
	}
	if err := sc.store.Write(a); err != nil {
		t.Fatal(err)
	}
	sc.clock.set(t0.Add(48 * time.Hour))
	return sc
}

func (sc *confirmScene) check(t *testing.T) *state.Job {
	t.Helper()
	a, err := sc.store.Read(sc.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := sc.d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	got, err := sc.store.Read(sc.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAftercareChecksTheSecondToo(t *testing.T) {
	sc := aftercareScene(t, state.SecondOK)
	sc.second.Remove(sc.ids[0], sc.ids[1])
	got := sc.check(t)
	now := t0.Add(48 * time.Hour)
	if got.SecondState != state.SecondProblem || got.SecondMissing != 2 || !got.SecondLastCheck.Equal(now) ||
		!got.SecondConfirmed.Equal(t0.Add(time.Hour)) || got.SecondHost != secondHost {
		t.Errorf("state %q missing %d last %v confirmed %v host %q",
			got.SecondState, got.SecondMissing, got.SecondLastCheck, got.SecondConfirmed, got.SecondHost)
	}
	if got.LastCheck.IsZero() || got.SegmentsMissing != 0 || got.PAR2Missing != 0 || got.Repairable != "source" {
		t.Errorf("first provider: last %v missing %d/%d repairable %q",
			got.LastCheck, got.SegmentsMissing, got.PAR2Missing, got.Repairable)
	}
	if len(sc.first.Heads()) < len(sc.ids) || len(sc.second.Heads()) < len(sc.ids) {
		t.Errorf("first asked %d times, second %d, want at least %d each",
			len(sc.first.Heads()), len(sc.second.Heads()), len(sc.ids))
	}
	for _, ev := range []string{"second_check", "second_problem"} {
		if !strings.Contains(sc.log.String(), ev) {
			t.Errorf("no %s in the log: %s", ev, sc.log)
		}
	}
}

func TestAftercareConfirmsAnOldUpload(t *testing.T) {
	sc := aftercareScene(t, "")
	got := sc.check(t)
	now := t0.Add(48 * time.Hour)
	if got.SecondState != state.SecondOK || !got.SecondSince.Equal(got.Finished) ||
		!got.SecondConfirmed.Equal(now) || got.SecondHost != secondHost {
		t.Errorf("state %q since %v finished %v confirmed %v host %q",
			got.SecondState, got.SecondSince, got.Finished, got.SecondConfirmed, got.SecondHost)
	}
	if !strings.Contains(sc.log.String(), "second_confirmed") {
		t.Errorf("log: %s", sc.log)
	}
}

func TestAftercareLeavesAWaitingJobAlone(t *testing.T) {
	sc := aftercareScene(t, state.SecondWaiting)
	sc.second.Remove(sc.ids[0])
	got := sc.check(t)
	if n := len(sc.second.Heads()); n != 0 {
		t.Errorf("the second server was asked %d times", n)
	}
	if got.SecondState != state.SecondWaiting || !got.SecondTried.IsZero() || !got.SecondLastCheck.IsZero() ||
		got.SecondMissing != 0 {
		t.Errorf("state %q tried %v last %v missing %d", got.SecondState, got.SecondTried, got.SecondLastCheck, got.SecondMissing)
	}
	if got.LastCheck.IsZero() {
		t.Error("the first provider was not checked")
	}
}

func TestAftercareSkipsTheSecondInARoundThatReposted(t *testing.T) {
	d, store, _, a, _ := repostScene(t)
	second := startServer(t)
	first := d.reader
	d.SetReader(func(s config.ServerConfig) (*nntp.Conn, error) {
		if s.ReadHost == secondHost {
			return second.Dial()
		}
		return first(s)
	})
	withSecond(d, true, secondHost)
	a.SecondState, a.SecondHost, a.SecondConfirmed, a.SecondSince = state.SecondOK, secondHost, t0, t0
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	got, err := store.Read(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Reposts != 1 || got.SecondState != state.SecondWaiting || !got.SecondLastCheck.IsZero() {
		t.Errorf("reposts %d state %q last %v", got.Reposts, got.SecondState, got.SecondLastCheck)
	}
	if n := len(second.Heads()); n != 0 {
		t.Errorf("the second server was asked %d times in a round that reposted", n)
	}
}

func TestASecondMissIsNoReasonToRepost(t *testing.T) {
	sc := aftercareScene(t, state.SecondOK)
	sc.second.Remove(sc.ids...)
	gate := &gatedPoster{next: postInto{sc.first}, hold: -1, release: make(chan struct{})}
	sc.d.poster = func(config.ServerConfig) (upload.Articles, error) { return gate, nil }
	cfg := sc.d.Config()
	cfg.Aftercare.AutoRepost = true
	cfg.Aftercare.AutoRescue = true
	sc.d.Apply(cfg)
	got := sc.check(t)
	if gate.count() != 0 || got.Reposts != 0 || got.RepostDue {
		t.Errorf("%d posts, reposts %d, due %v — only the first provider decides a repost",
			gate.count(), got.Reposts, got.RepostDue)
	}
	if got.SecondState != state.SecondProblem || got.SecondMissing != len(sc.ids) {
		t.Errorf("state %q missing %d", got.SecondState, got.SecondMissing)
	}
}

func TestAnUnreachableSecondChangesNothingInTheAftercare(t *testing.T) {
	sc := aftercareScene(t, state.SecondProblem)
	const user, pass = "aftercareuser", "hunter2secret"
	cfg := sc.d.Config()
	cfg.Second.User, cfg.Second.Pass = user, pass
	sc.d.Apply(cfg)
	sc.d.SetReader(func(s config.ServerConfig) (*nntp.Conn, error) {
		if s.ReadHost == secondHost {
			u, p := s.Credentials()
			return nil, errors.New("481 login " + u + " with " + p + " refused")
		}
		return sc.first.Dial()
	})
	before, err := sc.store.Read(sc.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := sc.check(t)
	if got.SecondState != before.SecondState || got.SecondError != before.SecondError ||
		!got.SecondLastCheck.Equal(before.SecondLastCheck) || !got.SecondTried.Equal(before.SecondTried) ||
		got.SecondMissing != before.SecondMissing {
		t.Errorf("the job changed: %+v", got)
	}
	if got.LastCheck.IsZero() {
		t.Error("the first provider's finding was not kept")
	}
	log := sc.log.String()
	if !strings.Contains(log, "second_unreachable") || !strings.Contains(log, "********") ||
		strings.Contains(log, user) || strings.Contains(log, pass) {
		t.Errorf("log: %s", log)
	}
}

// The confirmation saves its finding after the aftercare round has listed
// the jobs and before it takes checkMu: the round must check the job as it is
// on disk then, not as it was listed.
func TestAftercareAndConfirmationKeepEachOthersFields(t *testing.T) {
	sc := newConfirmScene(t)
	sc.clock.set(t0.Add(15 * time.Minute))
	ctx := context.Background()
	confirmed := false
	sc.d.beforeCheckLock = func() {
		sc.d.confirm(ctx, sc.job.ID)
		confirmed = true
	}
	sc.d.aftercareRound(ctx)
	if !confirmed {
		t.Fatal("the round never came to the job")
	}
	got, err := sc.store.Read(sc.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastCheck.IsZero() {
		t.Error("the aftercare's LastCheck is not on disk")
	}
	if got.SecondState != state.SecondOK || !got.SecondConfirmed.Equal(t0.Add(15*time.Minute)) {
		t.Errorf("the confirmation is lost: state %q confirmed %v", got.SecondState, got.SecondConfirmed)
	}
}
