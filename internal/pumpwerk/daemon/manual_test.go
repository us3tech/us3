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
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/token"
)

// settled waits for every action the buttons started and reads the job back.
func settled(t *testing.T, d *Service, id string) *state.Job {
	t.Helper()
	d.actions.Wait()
	got, err := d.store.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCheckNowChecksBothProviders(t *testing.T) {
	sc := aftercareScene(t, state.SecondOK)
	sc.second.Remove(sc.ids[0])
	if err := sc.d.CheckNow(sc.job.ID); err != nil {
		t.Fatal(err)
	}
	got := settled(t, sc.d, sc.job.ID)
	now := t0.Add(48 * time.Hour)
	if got.LastCheck.IsZero() || !got.SecondLastCheck.Equal(now) ||
		got.SecondState != state.SecondProblem || got.SecondMissing != 1 {
		t.Errorf("last %v, second last %v state %q missing %d",
			got.LastCheck, got.SecondLastCheck, got.SecondState, got.SecondMissing)
	}
	if len(sc.first.Heads()) < len(sc.ids) || len(sc.second.Heads()) < len(sc.ids) {
		t.Errorf("first asked %d times, second %d, want at least %d each",
			len(sc.first.Heads()), len(sc.second.Heads()), len(sc.ids))
	}
	if b := sc.d.Busy(sc.job.ID); b != "" {
		t.Errorf("Busy = %q after the check", b)
	}
}

// An hour after the upload the second provider may not have every article
// yet: a check by hand is one more confirmation attempt with its grace, not
// a finding that turns the upload red (docs/pumpwerk-aftercare-design.md §3).
func TestCheckNowWhileConfirmingIsAnAttempt(t *testing.T) {
	sc := newConfirmScene(t)
	at := t0.Add(time.Hour)
	sc.clock.set(at)
	sc.second.Remove(sc.ids[0])
	if err := sc.d.CheckNow(sc.job.ID); err != nil {
		t.Fatal(err)
	}
	got := settled(t, sc.d, sc.job.ID)
	if got.SecondState != state.SecondWaiting || !got.SecondTried.Equal(at) ||
		!got.SecondLastCheck.Equal(at) || got.SecondMissing != 1 {
		t.Errorf("state %q tried %v last %v missing %d",
			got.SecondState, got.SecondTried, got.SecondLastCheck, got.SecondMissing)
	}
	if c, r := ColourOf(got, sc.d.Config(), at); c == Red {
		t.Errorf("red (%s) an hour after the upload", r.Kind)
	}
	if got.LastCheck.IsZero() {
		t.Error("the upload server was not checked")
	}
}

// checkedRepostScene is repostScene after a check that found the missing
// segment, with aftercare settings set by mut.
func checkedRepostScene(t *testing.T, mut func(*config.Config)) (*Service, *gatedPoster, *state.Job, token.Token) {
	t.Helper()
	d, store, gate, a, _ := repostScene(t)
	cfg := d.Config()
	cfg.Aftercare.AutoRepost = false // repostScene turns it on; a test turns it on again in mut
	mut(&cfg)
	want := cfg
	cfg.Aftercare.AutoRepost = false // the scene's check posts nothing
	d.Apply(cfg)
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	d.Apply(want)
	got, err := store.Read(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SegmentsMissing != 1 || got.Repairable != "source" || gate.count() != 0 {
		t.Fatalf("scene: missing %d repairable %q posts %d", got.SegmentsMissing, got.Repairable, gate.count())
	}
	tok, err := token.ParseToken(got.Token)
	if err != nil {
		t.Fatal(err)
	}
	return d, gate, got, tok
}

func TestARepostButtonPostsWithAutoRepostOff(t *testing.T) {
	d, gate, a, _ := checkedRepostScene(t, func(*config.Config) {})
	if err := d.RepostNow(a.ID); err != nil {
		t.Fatal(err)
	}
	got := settled(t, d, a.ID)
	if got.Reposts != 1 || gate.count() == 0 || got.SegmentsMissing != 0 || got.RepostDue {
		t.Errorf("reposts %d, %d posts, missing %d, due %v", got.Reposts, gate.count(), got.SegmentsMissing, got.RepostDue)
	}
}

func TestARepostButtonIgnoresThe24Hours(t *testing.T) {
	d, gate, a, _ := checkedRepostScene(t, func(c *config.Config) { c.Aftercare.AutoRepost = true })
	a.Reposts, a.LastRepost = 1, time.Now().UTC().Add(-time.Hour)
	if err := d.store.Write(a); err != nil {
		t.Fatal(err)
	}
	d.checkLocked(context.Background(), a.ID)
	if gate.count() != 0 {
		t.Fatalf("the round reposted %d articles within 24 hours", gate.count())
	}
	if err := d.RepostNow(a.ID); err != nil {
		t.Fatal(err)
	}
	got := settled(t, d, a.ID)
	if got.Reposts != 2 || gate.count() == 0 {
		t.Errorf("reposts %d, %d posts — the button waits for no 24 hours", got.Reposts, gate.count())
	}
}

func TestARepostButtonKeepsTheCap(t *testing.T) {
	d, gate, a, _ := checkedRepostScene(t, func(c *config.Config) { c.Aftercare.MaxReposts = 2 })
	a.Reposts, a.LastRepost = 2, time.Now().UTC().Add(-48*time.Hour)
	if err := d.store.Write(a); err != nil {
		t.Fatal(err)
	}
	err := d.RepostNow(a.ID)
	if want := "The cap is reached: 2 of 2 reposts made."; err == nil || err.Error() != want {
		t.Errorf("RepostNow at the cap: %v, want %q", err, want)
	}
	got := settled(t, d, a.ID)
	if got.Reposts != 2 || gate.count() != 0 {
		t.Errorf("reposts %d, %d posts at the cap", got.Reposts, gate.count())
	}
}

// docs/pumpwerk-aftercare-design.md §3: a repost by hand is deferred while
// paused, as the automatic one is, and goes out after the continue even with
// automatic repost off — it was a person's decision.
func TestARepostButtonWaitsForThePause(t *testing.T) {
	d, gate, a, _ := checkedRepostScene(t, func(*config.Config) {})
	d.Pause()
	if d.Status().Current != nil {
		t.Fatal("scene: a pause with a current upload refuses the button instead")
	}
	d.checkMu.Lock()
	if err := d.RepostNow(a.ID); err != nil {
		d.checkMu.Unlock()
		t.Fatal(err)
	}
	if b := d.Busy(a.ID); b != "reposting" {
		t.Errorf("Busy = %q while the repost waits for its turn", b)
	}
	d.checkMu.Unlock()
	got := settled(t, d, a.ID)
	if gate.count() != 0 || got.Reposts != 0 || !got.RepostDue || got.RepostBy != state.RepostByHand {
		t.Fatalf("%d posts, reposts %d, due %v by %q — paused, nothing goes out",
			gate.count(), got.Reposts, got.RepostDue, got.RepostBy)
	}
	if b := d.Busy(a.ID); b != "" {
		t.Errorf("Busy = %q after the deferral", b)
	}
	if c, r := ColourOf(got, d.Config(), d.clock()); c != Yellow || r.Kind != "repost_due" {
		t.Errorf("colour %s %s while deferred", c, r.Kind)
	}
	d.aftercareRound(context.Background())
	if gate.count() != 0 {
		t.Fatal("a round reposted while paused")
	}
	d.Continue()
	d.aftercareRound(context.Background())
	got = settled(t, d, a.ID)
	if gate.count() == 0 || got.Reposts != 1 || got.RepostDue || got.RepostBy != "" {
		t.Errorf("%d posts, reposts %d, due %v by %q after the continue",
			gate.count(), got.Reposts, got.RepostDue, got.RepostBy)
	}
}

// rescueScene is a real upload with PAR2 whose source never existed as a
// file and whose segments 1 and 3 fell out; AutoRepost is on, AutoRescue off.
func rescueScene(t *testing.T) (*Service, *nntptest.Server, *state.Job, token.Token) {
	t.Helper()
	srv := startServer(t)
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
	cfg.Aftercare.AutoRescue = false
	cfg.Upload.Group = "alt.binaries.test"
	cfg.Upload.From = "p@example.invalid"
	poster := func(config.ServerConfig) (upload.Articles, error) { return postInto{srv}, nil }
	d := New(*cfg, store, poster, slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.SetReader(readFrom(srv))

	data := make([]byte, 600*1024)
	rand.New(rand.NewSource(22)).Read(data)
	tok, err := token.New(uint64(len(data)), 128, "mkv", 40)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upload.Run(context.Background(), bytes.NewReader(data), upload.Options{
		Token: tok, Group: cfg.Upload.Group, From: cfg.Upload.From,
		Workers: 2, Retries: -1, RetryPause: time.Millisecond,
		Poster: func() (upload.Articles, error) { return poster(cfg.Server) },
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery), par2.DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	a, err := store.Create(filepath.Join(dir, "gone.mkv"), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	a.Token = tok.String()
	a.Group, a.From = cfg.Upload.Group, cfg.Upload.From
	a.Status = state.Done
	a.NSeg = int(tok.NSeg())
	a.NPar2 = geo.PostedParts(tok.ArticleName(), tok.BlockLen())
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{1, 3} {
		srv.Remove(tok.SegmentID(uint64(i), 0))
	}
	return d, srv, a, tok
}

// A rescue fetches practically the whole upload back out of Usenet: with
// AutoRescue off only the rescue button starts one, and the repost button
// does not.
func TestTheRescueButtonIsTheOnlyRescue(t *testing.T) {
	d, srv, a, tok := rescueScene(t)
	d.checkLocked(context.Background(), a.ID)
	got, err := d.store.Read(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Repairable != "par2" || got.SegmentsMissing != 2 || got.Reposts != 0 {
		t.Fatalf("after the round: repairable %q missing %d reposts %d", got.Repairable, got.SegmentsMissing, got.Reposts)
	}
	if err := d.RepostNow(a.ID); err == nil {
		t.Error("the repost button took a job without its source")
	}
	if got = settled(t, d, a.ID); got.Reposts != 0 {
		t.Fatalf("reposts %d after the repost button", got.Reposts)
	}
	if err := d.RescueNow(a.ID); err != nil {
		t.Fatal(err)
	}
	got = settled(t, d, a.ID)
	if got.Reposts != 1 || got.SegmentsMissing != 0 {
		t.Errorf("reposts %d missing %d after the rescue button", got.Reposts, got.SegmentsMissing)
	}
	for _, i := range []int{1, 3} {
		if !srv.Has(tok.SegmentID(uint64(i), 1)) {
			t.Errorf("segment %d was not rescued under generation 1", i)
		}
	}
}

func TestARescueButtonLeavesAJobWithItsSource(t *testing.T) {
	d, gate, a, _ := checkedRepostScene(t, func(*config.Config) {})
	if err := d.RescueNow(a.ID); err == nil {
		t.Error("the rescue button took a job whose source is there")
	}
	if got := settled(t, d, a.ID); got.Reposts != 0 || gate.count() != 0 {
		t.Errorf("reposts %d, %d posts", got.Reposts, gate.count())
	}
}

func TestASecondClickIsBusy(t *testing.T) {
	d, gate, a, _ := checkedRepostScene(t, func(*config.Config) {})
	d.checkMu.Lock()
	if err := d.CheckNow(a.ID); err != nil {
		d.checkMu.Unlock()
		t.Fatal(err)
	}
	if b := d.Busy(a.ID); b != "checking" {
		t.Errorf("Busy = %q", b)
	}
	for name, click := range map[string]func(string) error{
		"check": d.CheckNow, "repost": d.RepostNow, "rescue": d.RescueNow,
	} {
		if err := click(a.ID); !errors.Is(err, ErrBusy) {
			t.Errorf("%s during a check: %v, want ErrBusy", name, err)
		}
	}
	d.checkMu.Unlock()
	settled(t, d, a.ID)
	if b := d.Busy(a.ID); b != "" {
		t.Errorf("Busy = %q after the check", b)
	}
	if err := d.RepostNow(a.ID); err != nil {
		t.Errorf("a click after the check: %v", err)
	}
	if got := settled(t, d, a.ID); got.Reposts != 1 || gate.count() == 0 {
		t.Errorf("reposts %d, %d posts", got.Reposts, gate.count())
	}
}

func TestAcknowledgeOnlyWhenRed(t *testing.T) {
	sc := newRedScene(t)
	if err := sc.d.Acknowledge(sc.job.ID); !errors.Is(err, ErrNotRed) {
		t.Errorf("Acknowledge of an unchecked upload: %v, want ErrNotRed", err)
	}
	got := sc.check(t)
	if c, _ := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Red || !got.RedNotified {
		t.Fatalf("scene: colour %s notified %v", c, got.RedNotified)
	}
	if err := sc.d.Acknowledge(sc.job.ID); err != nil {
		t.Fatal(err)
	}
	got = settled(t, sc.d, sc.job.ID)
	if c, _ := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Grey ||
		got.AckOf != Fingerprint(got) || got.AckAt.IsZero() || !got.RedNotified {
		t.Errorf("colour %s ack %q at %v notified %v", c, got.AckOf, got.AckAt, got.RedNotified)
	}
	if err := sc.d.Acknowledge(sc.job.ID); !errors.Is(err, ErrNotRed) {
		t.Errorf("Acknowledge of a grey upload: %v, want ErrNotRed", err)
	}

	pending, err := sc.store.Create(sourceFile(t, t.TempDir(), 1000), 1000)
	if err != nil {
		t.Fatal(err)
	}
	for name, click := range map[string]func(string) error{
		"ack": sc.d.Acknowledge, "check": sc.d.CheckNow, "repost": sc.d.RepostNow, "rescue": sc.d.RescueNow,
	} {
		if err := click(pending.ID); !errors.Is(err, ErrNotDone) {
			t.Errorf("%s on a pending job: %v, want ErrNotDone", name, err)
		}
	}
}

// A button's deferred repost follows the pause even with the aftercare off;
// nothing else is checked then.
func TestADeferredButtonRepostRunsWithTheAftercareOff(t *testing.T) {
	d, gate, a, _ := checkedRepostScene(t, func(c *config.Config) { c.Aftercare.IntervalHours = 0 })
	other, _ := doneJob(t, d.store, t.TempDir(), 1000)
	d.Pause()
	if err := d.RepostNow(a.ID); err != nil {
		t.Fatal(err)
	}
	settled(t, d, a.ID)
	d.Continue()
	d.aftercareRound(context.Background())
	if got := settled(t, d, a.ID); got.Reposts != 1 || gate.count() == 0 || got.RepostDue {
		t.Errorf("reposts %d, %d posts, due %v", got.Reposts, gate.count(), got.RepostDue)
	}
	if got := settled(t, d, other.ID); !got.LastCheck.IsZero() {
		t.Error("a round with the aftercare off checked another upload")
	}
}

// The button decides by a fresh check, never by the stored finding: a source
// that vanished since then gets nothing posted from it.
func TestARepostButtonGoesByTheFreshCheck(t *testing.T) {
	d, gate, a, _ := checkedRepostScene(t, func(*config.Config) {})
	log := &syncBuffer{}
	d.log = slog.New(slog.NewTextHandler(log, nil))
	if err := os.Remove(a.Source); err != nil {
		t.Fatal(err)
	}
	if err := d.RepostNow(a.ID); err != nil {
		t.Fatal(err)
	}
	got := settled(t, d, a.ID)
	if got.Reposts != 0 || gate.count() != 0 || got.Repairable == "source" {
		t.Errorf("reposts %d, %d posts, repairable %q", got.Reposts, gate.count(), got.Repairable)
	}
	if !strings.Contains(log.String(), "no repost by hand") {
		t.Errorf("log: %s", log)
	}
}

// The connection count is computed for one operation: no button reads from
// Usenet beside an upload, a paused one included; acknowledging reads nothing.
func TestButtonsRefuseWhileAnUploadRuns(t *testing.T) {
	sc := newRedScene(t)
	sc.check(t)
	d := sc.d
	d.mu.Lock()
	d.current = &state.Job{ID: "20261025-120000-aaaaaa"}
	d.mu.Unlock()
	d.Pause()
	for name, click := range map[string]func(string) error{
		"check": d.CheckNow, "repost": d.RepostNow, "rescue": d.RescueNow,
	} {
		if err := click(sc.job.ID); !errors.Is(err, ErrUploading) {
			t.Errorf("%s beside an upload: %v, want ErrUploading", name, err)
		}
		if b := d.Busy(sc.job.ID); b != "" {
			t.Errorf("Busy = %q after a refused %s", b, name)
		}
	}
	if err := d.Acknowledge(sc.job.ID); err != nil {
		t.Errorf("Acknowledge beside an upload: %v", err)
	}
	if got := settled(t, d, sc.job.ID); got.AckOf == "" {
		t.Error("not acknowledged")
	}
}

func TestADoubleAcknowledgeIsQuiet(t *testing.T) {
	sc := newRedScene(t)
	sc.check(t)
	sc.d.checkMu.Lock()
	for i := 0; i < 2; i++ {
		if err := sc.d.Acknowledge(sc.job.ID); err != nil {
			sc.d.checkMu.Unlock()
			t.Fatal(err)
		}
	}
	sc.d.checkMu.Unlock()
	got := settled(t, sc.d, sc.job.ID)
	if got.AckOf != Fingerprint(got) {
		t.Errorf("ack %q", got.AckOf)
	}
	if strings.Contains(sc.log.String(), "changed meanwhile") {
		t.Errorf("a second click logged a change: %s", sc.log)
	}
}

func TestBusyReportsAnAcknowledgementUntilItIsWritten(t *testing.T) {
	sc := newRedScene(t)
	sc.check(t)
	sc.d.checkMu.Lock()
	if err := sc.d.Acknowledge(sc.job.ID); err != nil {
		sc.d.checkMu.Unlock()
		t.Fatal(err)
	}
	if b := sc.d.Busy(sc.job.ID); b != BusyAcknowledging {
		t.Errorf("Busy = %q while the write waits, want %q", b, BusyAcknowledging)
	}
	if err := sc.d.CheckNow(sc.job.ID); !errors.Is(err, ErrBusy) {
		t.Errorf("CheckNow beside a pending acknowledgement: %v, want ErrBusy", err)
	}
	sc.d.checkMu.Unlock()
	settled(t, sc.d, sc.job.ID)
	if b := sc.d.Busy(sc.job.ID); b != "" {
		t.Errorf("Busy = %q after the write", b)
	}
}

func TestBusyIsClearedWhenTheFindingChangedMeanwhile(t *testing.T) {
	sc := newRedScene(t)
	got := sc.check(t)
	sc.d.checkMu.Lock()
	if err := sc.d.Acknowledge(sc.job.ID); err != nil {
		sc.d.checkMu.Unlock()
		t.Fatal(err)
	}
	got.SegmentsMissing++ // the finding moves on while the write waits
	if err := sc.d.store.Write(got); err != nil {
		sc.d.checkMu.Unlock()
		t.Fatal(err)
	}
	sc.d.checkMu.Unlock()
	if after := settled(t, sc.d, sc.job.ID); after.AckOf != "" {
		t.Errorf("acknowledged although the finding changed: %q", after.AckOf)
	}
	if b := sc.d.Busy(sc.job.ID); b != "" {
		t.Errorf("Busy = %q after a skipped write", b)
	}
}
