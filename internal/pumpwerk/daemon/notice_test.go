package daemon

import (
	"bytes"
	"context"
	"errors"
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
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/token"
)

// hookRec records every call of the red hook.
type hookRec struct {
	mu    sync.Mutex
	calls [][]Notice
}

func (h *hookRec) f(ns []Notice) {
	h.mu.Lock()
	h.calls = append(h.calls, append([]Notice(nil), ns...))
	h.mu.Unlock()
}

func (h *hookRec) all() [][]Notice {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([][]Notice(nil), h.calls...)
}

// syncBuffer is a log sink the test reads while the service writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// redScene is a done job whose first segment is missing at the upload
// server, the source still there, with a notice script that appends one
// line per run and a hook that records its calls. Automatic repost is off,
// so the first check makes it red.
type redScene struct {
	d     *Service
	store *state.Store
	job   *state.Job
	ids   []string
	srv   *nntptest.Server
	hook  *hookRec
	log   *syncBuffer
	out   string
}

func newRedScene(t *testing.T) *redScene {
	t.Helper()
	d, store, dir := setup(t, newFakeServer())
	a, tok := doneJob(t, store, dir, 400_000)
	ids := segmentIDs(tok)
	srv := startServer(t, ids...)
	srv.Remove(ids[0])
	d.SetReader(readFrom(srv))
	sc := &redScene{d: d, store: store, job: a, ids: ids, srv: srv, hook: &hookRec{},
		log: &syncBuffer{}, out: filepath.Join(dir, "notice.txt")}
	d.log = slog.New(slog.NewTextHandler(sc.log, nil))
	s := filepath.Join(dir, "notice.sh")
	if err := os.WriteFile(s, []byte("#!/bin/sh\nprintf '%s|%s|%s|%s\\n' \"$US3_EVENT\" \"$US3_JOB_ID\" \"$US3_STATUS\" \"$US3_REASON\" >> \""+sc.out+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := d.Config()
	cfg.Script.Notice = s
	cfg.Web.Language = "en"
	d.Apply(cfg)
	d.SetOnRed(sc.hook.f)
	return sc
}

func (sc *redScene) check(t *testing.T) *state.Job {
	t.Helper()
	sc.d.checkLocked(context.Background(), sc.job.ID)
	got, err := sc.store.Read(sc.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// scriptRuns are the lines the notice script wrote, one per run.
func (sc *redScene) scriptRuns(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(sc.out)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func (sc *redScene) set(mut func(*config.Config)) {
	cfg := sc.d.Config()
	mut(&cfg)
	sc.d.Apply(cfg)
}

func (sc *redScene) write(t *testing.T, mut func(*state.Job)) {
	t.Helper()
	a, err := sc.store.Read(sc.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	mut(a)
	if err := sc.store.Write(a); err != nil {
		t.Fatal(err)
	}
}

func TestACheckStoresWhereArticlesAreMissing(t *testing.T) {
	t.Run("upload server", func(t *testing.T) {
		d, store, dir := setup(t, newFakeServer())
		src := sourceFile(t, dir, 400_000)
		a, err := store.Create(src, 400_000)
		if err != nil {
			t.Fatal(err)
		}
		tok, err := token.New(400_000, 128, "mkv", 10)
		if err != nil {
			t.Fatal(err)
		}
		geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery), par2.DefaultTargetBlocks)
		if err != nil {
			t.Fatal(err)
		}
		parts := geo.PostedParts(tok.ArticleName(), tok.BlockLen())
		a.Token, a.Status, a.NSeg, a.NPar2 = tok.String(), state.Done, int(tok.NSeg()), parts
		if err := store.Write(a); err != nil {
			t.Fatal(err)
		}
		ids := segmentIDs(tok)
		for j := 0; j < parts; j++ {
			ids = append(ids, tok.PAR2ID(uint64(j), 0))
		}
		srv := startServer(t, ids...)
		srv.Remove(tok.SegmentID(0, 0), tok.SegmentID(2, 0), tok.SegmentID(3, 0), tok.PAR2ID(0, 0))
		d.SetReader(readFrom(srv))

		if err := d.CheckJob(context.Background(), a); err != nil {
			t.Fatal(err)
		}
		got, err := store.Read(a.ID)
		if err != nil {
			t.Fatal(err)
		}
		wantSeg := state.Ranges{{From: 0, To: 0}, {From: 2, To: 3}}
		if !equalRanges(got.LostSegments, wantSeg) || !equalRanges(got.LostPAR2, state.Ranges{{From: 0, To: 0}}) {
			t.Errorf("lost segments %v par2 %v", got.LostSegments, got.LostPAR2)
		}
		lost := geo.LostDataBlocks([]uint64{0, 2, 3})
		left := geo.ParityBlocks - geo.LostRecoveryBlocks(tok.ArticleName(), tok.BlockLen(), []uint64{0})
		if got.CushionLost != lost || got.CushionLeft != left || lost == 0 || left == 0 {
			t.Errorf("cushion lost %d left %d, want %d and %d", got.CushionLost, got.CushionLeft, lost, left)
		}
		if !got.FindingsKnown || got.SecondFindingsKnown {
			t.Errorf("FindingsKnown %v, SecondFindingsKnown %v after a check of the upload server only", got.FindingsKnown, got.SecondFindingsKnown)
		}
	})
	t.Run("second provider in the aftercare", func(t *testing.T) {
		sc := aftercareScene(t, state.SecondOK)
		sc.second.Remove(sc.ids[1], sc.ids[2])
		got := sc.check(t)
		if !equalRanges(got.SecondLostSegments, state.Ranges{{From: 1, To: 2}}) || len(got.SecondLostPAR2) != 0 {
			t.Errorf("second lost %v / %v", got.SecondLostSegments, got.SecondLostPAR2)
		}
		if !got.FindingsKnown || !got.SecondFindingsKnown {
			t.Error("the findings are not marked as known")
		}
	})
	t.Run("second provider in the confirmation", func(t *testing.T) {
		sc := newConfirmScene(t)
		sc.second.Remove(sc.ids[0])
		got := sc.round(t, 15*time.Minute)
		if !equalRanges(got.SecondLostSegments, state.Ranges{{From: 0, To: 0}}) || !got.SecondFindingsKnown {
			t.Errorf("second lost %v, known %v", got.SecondLostSegments, got.SecondFindingsKnown)
		}
		sc.second.Add(sc.ids[0])
		got = sc.round(t, time.Hour)
		if len(got.SecondLostSegments) != 0 {
			t.Errorf("after a complete confirmation still lost %v", got.SecondLostSegments)
		}
	})
}

func equalRanges(a, b state.Ranges) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestARepostRecordsItsError(t *testing.T) {
	d, store, gate, a, _ := repostScene(t)
	good := d.poster
	d.poster = func(config.ServerConfig) (upload.Articles, error) {
		return nil, errors.New("440 posting not permitted")
	}
	if err := d.CheckJob(context.Background(), a); err == nil {
		t.Fatal("a failed repost reported success")
	}
	got, _ := store.Read(a.ID)
	if !strings.Contains(got.RepostError, "440") {
		t.Fatalf("RepostError = %q", got.RepostError)
	}
	if c, r := ColourOf(got, d.Config(), d.clock()); c != Red || r.Kind != "repost_failed" {
		t.Errorf("after a failed repost: %s/%s", c, r.Kind)
	}
	d.poster = good
	if err := d.CheckJob(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	got, _ = store.Read(a.ID)
	if got.RepostError != "" || got.Reposts != 1 || gate.count() == 0 {
		t.Errorf("after a repost that worked: error %q, reposts %d", got.RepostError, got.Reposts)
	}
	if len(got.LostSegments) != 0 {
		t.Errorf("the reposted segments still count as lost: %v", got.LostSegments)
	}
}

func TestTurningRedNotifiesOnce(t *testing.T) {
	sc := newRedScene(t)
	got := sc.check(t)
	if !got.RedNotified {
		t.Error("RedNotified not stored")
	}
	calls := sc.hook.all()
	if len(calls) != 1 || len(calls[0]) != 1 {
		t.Fatalf("hook calls %v, want one with one notice", calls)
	}
	n := calls[0][0]
	want := ReasonText("en", Reason{Kind: "repost_off", N: 1, Host: sc.d.Config().Server.ReadHost})
	if n.ID != sc.job.ID || n.Name != filepath.Base(sc.job.Source) || n.Reason.Kind != "repost_off" || n.Sentence != want {
		t.Errorf("notice %+v, want sentence %q", n, want)
	}
	runs := sc.scriptRuns(t)
	if len(runs) != 1 || runs[0] != "red|"+sc.job.ID+"|done|"+want {
		t.Errorf("script runs %q", runs)
	}
	if log := sc.log.String(); !strings.Contains(log, "aftercare_red") || !strings.Contains(log, sc.job.ID) {
		t.Errorf("log: %s", log)
	}

	sc.check(t)
	if n := len(sc.hook.all()); n != 1 {
		t.Errorf("still red: %d hook calls, want 1", n)
	}
	if n := len(sc.scriptRuns(t)); n != 1 {
		t.Errorf("still red: script ran %d times, want 1", n)
	}
	if n := strings.Count(sc.log.String(), "aftercare_red"); n != 1 {
		t.Errorf("aftercare_red logged %d times", n)
	}
}

// yellowScene keeps the scene's job yellow: automatic repost on, but the last
// repost was an hour ago, so the next waits.
func yellowScene(t *testing.T) *redScene {
	t.Helper()
	sc := newRedScene(t)
	sc.set(func(c *config.Config) { c.Aftercare.AutoRepost = true })
	sc.write(t, func(a *state.Job) { a.Reposts, a.LastRepost = 1, time.Now().Add(-time.Hour) })
	return sc
}

func TestYellowNeverNotifies(t *testing.T) {
	sc := yellowScene(t)
	got := sc.check(t)
	if c, r := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Yellow {
		t.Fatalf("colour %s/%s, want yellow", c, r.Kind)
	}
	if len(sc.hook.all()) != 0 || len(sc.scriptRuns(t)) != 0 || got.RedNotified {
		t.Errorf("yellow notified: hook %v, script %q, flag %v", sc.hook.all(), sc.scriptRuns(t), got.RedNotified)
	}
	if strings.Contains(sc.log.String(), "aftercare_red") {
		t.Error("aftercare_red logged for yellow")
	}
}

func TestLeavingRedArmsTheNextNotice(t *testing.T) {
	sc := newRedScene(t)
	sc.check(t)
	sc.srv.Add(sc.ids[0])
	// Only a check that may widen clears a known loss; a scheduled one with
	// AutoRepost off could have missed it in its sample.
	sc.d.announce(sc.d.checkUnder(context.Background(), sc.job.ID, checkOpts{widen: true}))
	got, err := sc.store.Read(sc.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Green || got.RedNotified {
		t.Fatalf("colour %s, RedNotified %v after the article came back", c, got.RedNotified)
	}
	sc.srv.Remove(sc.ids[0])
	sc.check(t)
	if n := len(sc.hook.all()); n != 2 {
		t.Errorf("%d hook calls, want 2: the second red is a new one", n)
	}
	if n := len(sc.scriptRuns(t)); n != 2 {
		t.Errorf("script ran %d times, want 2", n)
	}
}

func TestAnAcknowledgedUploadDoesNotNotify(t *testing.T) {
	sc := newRedScene(t)
	sc.write(t, func(a *state.Job) {
		a.LastCheck = time.Now().Add(-time.Hour)
		a.SegmentsMissing, a.Repairable = 1, "source"
		a.AckAt = time.Now().Add(-time.Hour)
		a.AckOf = Fingerprint(a)
	})
	got := sc.check(t)
	if c, _ := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Grey {
		t.Fatalf("colour %s, want grey", c)
	}
	if len(sc.hook.all()) != 0 || len(sc.scriptRuns(t)) != 0 || strings.Contains(sc.log.String(), "aftercare_red") {
		t.Errorf("an acknowledged upload notified: %v %q", sc.hook.all(), sc.scriptRuns(t))
	}
}

func TestASettingChangeSendsNoNotice(t *testing.T) {
	sc := yellowScene(t)
	sc.check(t)
	sc.set(func(c *config.Config) { c.Aftercare.AutoRepost = false })
	got, err := sc.store.Read(sc.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Red {
		t.Fatalf("colour %s after turning automatic repost off, want red", c)
	}
	if len(sc.hook.all()) != 0 || len(sc.scriptRuns(t)) != 0 {
		t.Fatalf("the setting change notified: %v", sc.hook.all())
	}
	sc.check(t)
	if calls := sc.hook.all(); len(calls) != 1 || calls[0][0].Reason.Kind != "repost_off" {
		t.Errorf("the next check: hook calls %v, want one repost_off notice", calls)
	}
}

func TestARestartDoesNotNotifyAgain(t *testing.T) {
	sc := newRedScene(t)
	if err := sc.d.Resume(); err != nil {
		t.Fatal(err)
	}
	sc.check(t)
	if n := len(sc.hook.all()); n != 1 {
		t.Fatalf("%d hook calls before the restart", n)
	}

	d2 := New(sc.d.Config(), sc.store, sc.d.poster, sc.d.log)
	d2.SetReader(readFrom(sc.srv))
	hook2 := &hookRec{}
	d2.SetOnRed(hook2.f)
	if err := d2.Resume(); err != nil {
		t.Fatal(err)
	}
	d2.checkLocked(context.Background(), sc.job.ID)
	if n := len(hook2.all()); n != 0 {
		t.Errorf("after the restart: %d hook calls", n)
	}
	if n := len(sc.scriptRuns(t)); n != 1 {
		t.Errorf("after the restart the script ran %d times in all, want 1", n)
	}
}

func TestTheFirstStartCountsOldRedsAsNotified(t *testing.T) {
	sc := newRedScene(t)
	sc.write(t, func(a *state.Job) {
		a.LastCheck = time.Now().Add(-time.Hour)
		a.SegmentsMissing, a.Repairable = 1, "none"
	})
	marker := filepath.Join(sc.store.Dir(), "notices")
	if err := sc.d.Resume(); err != nil {
		t.Fatal(err)
	}
	got, err := sc.store.Read(sc.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.RedNotified {
		t.Error("an old red upload does not count as notified")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("no marker written: %v", err)
	}
	sc.check(t)
	if len(sc.hook.all()) != 0 || len(sc.scriptRuns(t)) != 0 {
		t.Errorf("the upgrade notified: %v %q", sc.hook.all(), sc.scriptRuns(t))
	}

	// With the marker there, a later start leaves the flags alone.
	sc.write(t, func(a *state.Job) { a.RedNotified = false })
	if err := sc.d.Resume(); err != nil {
		t.Fatal(err)
	}
	if got, _ := sc.store.Read(sc.job.ID); got.RedNotified {
		t.Error("a later start marked a red upload as notified")
	}
}

func TestScriptsNeverSeeTheSecondAccess(t *testing.T) {
	t.Setenv("SECOND_CREDS", "blockuser:blocksecret")
	t.Setenv("PMPWRK_TEST_SERVER_SECRET", "serversecret")
	h := newFakeServer()
	d, store, dir := setup(t, h)
	conf := filepath.Join(dir, "pmpwrk.conf")
	if err := os.WriteFile(conf, []byte("Server.Pass = ${PMPWRK_TEST_SERVER_SECRET}\nSecond.Access = ${SECOND_CREDS}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, _, err := config.Load(conf)
	if err != nil {
		t.Fatal(err)
	}
	cfg := d.Config()
	loaded.Upload, loaded.Server.Connections = cfg.Upload, cfg.Server.Connections
	envDir := filepath.Join(dir, "env")
	if err := os.Mkdir(envDir, 0o700); err != nil {
		t.Fatal(err)
	}
	s := filepath.Join(dir, "dump.sh")
	if err := os.WriteFile(s, []byte("#!/bin/sh\nenv > \""+envDir+"/$US3_EVENT.tmp\"\nmv \""+envDir+"/$US3_EVENT.tmp\" \""+envDir+"/$US3_EVENT\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	loaded.Script.Pre, loaded.Script.Post, loaded.Script.Notice = s, s, s
	d.Apply(*loaded)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	a, err := d.Enqueue(sourceFile(t, dir, 200_000))
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, d, state.Done, a.ID)

	red, tok := doneJob(t, store, dir, 400_000)
	ids := segmentIDs(tok)
	srv := startServer(t, ids...)
	srv.Remove(ids[0])
	d.SetReader(readFrom(srv))
	d.checkLocked(context.Background(), red.ID)

	for _, ev := range []string{"pre", "post", "red"} {
		var b []byte
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if b, err = os.ReadFile(filepath.Join(envDir, ev)); err == nil || time.Now().After(deadline) {
				break
			}
		}
		if err != nil {
			t.Fatalf("the %s script left no environment: %v", ev, err)
		}
		env := string(b)
		if !strings.Contains(env, "US3_EVENT="+ev) {
			t.Errorf("%s: not the script's environment:\n%s", ev, env)
		}
		for _, secret := range []string{"SECOND_CREDS", "blocksecret", "PMPWRK_TEST_SERVER_SECRET", "serversecret"} {
			if strings.Contains(env, secret) {
				t.Errorf("the %s script saw %s", ev, secret)
			}
		}
	}
}

func TestReasonTextPerKind(t *testing.T) {
	reasons := []Reason{
		{Kind: "unchecked"},
		{Kind: "repost_due"},
		{Kind: "lost", N: 12, Host: "news.example"},
		{Kind: "lost", N: 1, Host: "news.example"},
		{Kind: "repost_failed", Err: "440 posting not permitted"},
		{Kind: "repairing", N: 12, M: 3, Host: "news.example"},
		{Kind: "repost_off", N: 12, M: 3, Host: "news.example"},
		{Kind: "cap", N: 5, M: 5},
		{Kind: "rescuing", N: 12, Host: "news.example"},
		{Kind: "rescuing", N: 1, Host: "news.example"},
		{Kind: "rescue", N: 12, Host: "news.example"},
		{Kind: "rescue", N: 1, Host: "news.example"},
		{Kind: "par2_only", N: 4},
		{Kind: "par2_only", N: 1},
		{Kind: "second_problem", N: 9, Host: "second.example"},
		{Kind: "second_problem", N: 1, Host: "second.example"},
		{Kind: "second_unchecked", Host: "second.example", Err: "dial tcp: refused"},
		{Kind: "second_unchecked", Host: "second.example"},
		{Kind: "confirming", Host: "second.example"},
		{Kind: "complete"},
	}
	seen := map[string]Reason{}
	for _, r := range reasons {
		en, de := ReasonText("en", r), ReasonText("de", r)
		if en == "" || de == "" || en == de {
			t.Errorf("%+v: en %q de %q", r, en, de)
		}
		for _, s := range []string{en, de} {
			if strings.Contains(s, "%!") || !strings.HasSuffix(strings.TrimSpace(s), ".") && r.Err == "" {
				t.Errorf("%+v: %q is not a whole sentence", r, s)
			}
			if r.Host != "" && !strings.Contains(s, r.Host) {
				t.Errorf("%+v: %q does not name the host", r, s)
			}
			if r.Err != "" && !strings.Contains(s, r.Err) {
				t.Errorf("%+v: %q does not name the error", r, s)
			}
		}
		if prev, ok := seen[en]; ok {
			t.Errorf("%+v and %+v share the sentence %q", prev, r, en)
		}
		seen[en] = r
	}
	if got := ReasonText("en", Reason{Kind: "rescue", N: 12, Host: "post.example.net"}); got != "12 segments missing at post.example.net; the source is gone, PAR2 can still repair them." {
		t.Errorf("rescue: %q", got)
	}
	if got := ReasonText("en", Reason{Kind: "repost_failed", Err: "boom"}); got != "The repost failed: boom" {
		t.Errorf("repost_failed: %q", got)
	}
	if got := ReasonText("en", Reason{Kind: "par2_only", N: 4}); !strings.HasPrefix(got, "4 PAR2 parts missing; the film itself is complete") {
		t.Errorf("par2_only: %q", got)
	}
	r := ReasonText("en", Reason{Kind: "repost_off", N: 12, M: 3, Host: "h.example"})
	if !strings.Contains(r, "12") || !strings.Contains(r, "3") {
		t.Errorf("repost_off names both counts: %q", r)
	}
	if got := ReasonText("en", Reason{Kind: "no such kind"}); got != "" {
		t.Errorf("unknown kind: %q", got)
	}
}

// checkedAt marks a job as checked at the upload server at t0, its source
// there.
func checkedAt(t *testing.T, store *state.Store, a *state.Job, mut func(*state.Job)) {
	t.Helper()
	a.LastCheck, a.Repairable = t0, "source"
	if mut != nil {
		mut(a)
	}
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}
}

func TestAConfirmationRoundsNoticesArriveTogether(t *testing.T) {
	sc := newConfirmScene(t)
	hook := &hookRec{}
	sc.d.SetOnRed(hook.f)
	checkedAt(t, sc.store, sc.job, nil)
	other, _ := doneJob(t, sc.store, t.TempDir(), 300_000) // none of its articles at the second
	other.Finished = t0
	secondWait(other, secondHost, t0)
	checkedAt(t, sc.store, other, nil)
	sc.second.Remove(sc.ids[0])

	sc.round(t, 24*time.Hour)
	calls := hook.all()
	if len(calls) != 1 || len(calls[0]) != 2 {
		t.Fatalf("hook calls %v, want one with both uploads", calls)
	}
	for _, n := range calls[0] {
		if n.Reason.Kind != "second_problem" {
			t.Errorf("notice %+v", n)
		}
	}
}

func TestAFailedAttemptInTheGraceIsNoFinding(t *testing.T) {
	sc := newConfirmScene(t)
	hook := &hookRec{}
	sc.d.SetOnRed(hook.f)
	// Red by a setting, never notified: the next finding would tell.
	checkedAt(t, sc.store, sc.job, func(a *state.Job) { a.SegmentsMissing = 1 })
	first := sc.first
	sc.d.SetReader(func(s config.ServerConfig) (*nntp.Conn, error) {
		if s.ReadHost == secondHost {
			return nil, errors.New("connection refused")
		}
		return first.Dial()
	})
	sc.round(t, 15*time.Minute)
	if calls := hook.all(); len(calls) != 0 {
		t.Fatalf("a failed attempt inside the grace notified: %v", calls)
	}
	// The attempt at the end of the grace decides, and that is a finding.
	sc.round(t, 24*time.Hour)
	if calls := hook.all(); len(calls) != 1 || len(calls[0]) != 1 {
		t.Errorf("at the end of the grace: hook calls %v, want one notice", calls)
	}
}

// The settings page saves through config.Save, which reads the file again;
// the names the credentials came from must survive that.
func TestASettingsSaveKeepsTheSecretNames(t *testing.T) {
	t.Setenv("SECOND_CREDS", "blockuser:blocksecret")
	d, _, dir := setup(t, newFakeServer())
	conf := filepath.Join(dir, "pmpwrk.conf")
	if err := os.WriteFile(conf, []byte("Second.Access = ${SECOND_CREDS}\nScript.Timeout = 300\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, _, err := config.Load(conf)
	if err != nil {
		t.Fatal(err)
	}
	d.Apply(*loaded)
	next, err := config.Save(loaded, map[string]string{"Script.Timeout": "60"})
	if err != nil {
		t.Fatal(err)
	}
	d.Apply(*next)
	if got := d.Config(); got.Script.Timeout != 60 || !slices.Contains(got.SecretEnv(), "SECOND_CREDS") {
		t.Errorf("after the save: timeout %d, SecretEnv %v", got.Script.Timeout, got.SecretEnv())
	}
}

// A quit between the finding and the notice must not lose the notice: the
// flag is only stored once it went out (docs/pumpwerk-aftercare-design.md §9).
func TestANoticeCutShortComesAfterTheRestart(t *testing.T) {
	sc := newRedScene(t)
	if err := sc.d.Resume(); err != nil {
		t.Fatal(err)
	}
	// The check settles its red, and the process ends before announcing it.
	if ns := sc.d.checkUnder(context.Background(), sc.job.ID, checkOpts{}); len(ns) != 1 {
		t.Fatalf("%d notices settled, want 1", len(ns))
	}
	if got, _ := sc.store.Read(sc.job.ID); got.RedNotified {
		t.Fatal("RedNotified stored before the notice went out")
	}

	d2 := New(sc.d.Config(), sc.store, sc.d.poster, sc.d.log)
	d2.SetReader(readFrom(sc.srv))
	hook2 := &hookRec{}
	d2.SetOnRed(hook2.f)
	if err := d2.Resume(); err != nil {
		t.Fatal(err)
	}
	d2.checkLocked(context.Background(), sc.job.ID)
	if calls := hook2.all(); len(calls) != 1 || len(calls[0]) != 1 || calls[0][0].ID != sc.job.ID {
		t.Errorf("after the restart: hook calls %v, want the lost notice", calls)
	}
	if got, _ := sc.store.Read(sc.job.ID); !got.RedNotified {
		t.Error("RedNotified not stored after the notice")
	}
}

// A notice cut short by a kill goes out at the first round after the
// restart, not at the job's next check hours later: the round checks
// nothing here, the restarted service has no read connection.
func TestANoticeCutShortComesAtTheRestart(t *testing.T) {
	sc := newRedScene(t)
	if err := sc.d.Resume(); err != nil {
		t.Fatal(err)
	}
	if ns := sc.d.checkUnder(context.Background(), sc.job.ID, checkOpts{}); len(ns) != 1 {
		t.Fatalf("%d notices settled, want 1", len(ns))
	}

	d2 := New(sc.d.Config(), sc.store, sc.d.poster, sc.d.log)
	hook2 := &hookRec{}
	d2.SetOnRed(hook2.f)
	if err := d2.Resume(); err != nil {
		t.Fatal(err)
	}
	d2.aftercareRound(context.Background())
	if calls := hook2.all(); len(calls) != 1 || len(calls[0]) != 1 || calls[0][0].ID != sc.job.ID {
		t.Fatalf("after the restart: hook calls %v, want the lost notice", calls)
	}
	if runs := sc.scriptRuns(t); len(runs) != 1 {
		t.Errorf("script runs %q, want one", runs)
	}
	got, _ := sc.store.Read(sc.job.ID)
	if !got.RedNotified || got.NoticePending {
		t.Errorf("after the notice: RedNotified %v, NoticePending %v", got.RedNotified, got.NoticePending)
	}
	d2.aftercareRound(context.Background())
	if n := len(hook2.all()); n != 1 {
		t.Errorf("%d hook calls after a second round, want 1", n)
	}
}

// A job a setting made red, without a finding, sends nothing at the restart
// either (docs/pumpwerk-aftercare-design.md §4).
func TestARedFromASettingSendsNothingAtTheRestart(t *testing.T) {
	sc := newRedScene(t)
	if err := sc.d.Resume(); err != nil {
		t.Fatal(err)
	}
	sc.write(t, func(a *state.Job) { a.LastCheck, a.SegmentsMissing, a.Repairable = t0, 1, "" })
	a, _ := sc.store.Read(sc.job.ID)
	if c, _ := ColourOf(a, sc.d.Config(), time.Now()); c != Red {
		t.Fatalf("colour %v, want red", c)
	}

	d2 := New(sc.d.Config(), sc.store, sc.d.poster, sc.d.log)
	hook2 := &hookRec{}
	d2.SetOnRed(hook2.f)
	if err := d2.Resume(); err != nil {
		t.Fatal(err)
	}
	d2.aftercareRound(context.Background())
	if calls := hook2.all(); len(calls) != 0 {
		t.Errorf("hook calls %v, want none", calls)
	}
}

func TestTheNoticeGoesOutBeforeItIsMarked(t *testing.T) {
	sc := newRedScene(t)
	var during []bool
	sc.d.SetOnRed(func(ns []Notice) {
		a, err := sc.store.Read(ns[0].ID)
		if err != nil {
			t.Error(err)
			return
		}
		during = append(during, a.RedNotified)
	})
	got := sc.check(t)
	if len(during) != 1 || during[0] {
		t.Errorf("RedNotified while the hook ran: %v, want [false]", during)
	}
	if !got.RedNotified {
		t.Error("RedNotified not stored after the hook")
	}
}

// A job acknowledged while its notice went out is not marked: the mark is for
// a red that was told and still stands.
func TestAJobAcknowledgedMeanwhileIsNotMarked(t *testing.T) {
	sc := newRedScene(t)
	ns := sc.d.checkUnder(context.Background(), sc.job.ID, checkOpts{})
	if len(ns) != 1 {
		t.Fatalf("%d notices settled, want 1", len(ns))
	}
	sc.write(t, func(a *state.Job) { a.AckAt, a.AckOf = time.Now(), Fingerprint(a) })
	sc.d.announce(ns)
	if n := len(sc.hook.all()); n != 1 {
		t.Errorf("%d hook calls, want 1", n)
	}
	if got, _ := sc.store.Read(sc.job.ID); got.RedNotified {
		t.Error("an acknowledged job was marked as notified")
	}
}

func TestACancelledRoundStillAnnouncesWhatItFound(t *testing.T) {
	sc := newRoundScene(t, 2)
	hook := &hookRec{}
	sc.d.SetOnRed(hook.f)
	sc.srv.Remove(sc.ids[0][0], sc.ids[1][0])
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	sc.d.beforeCheckLock = func() {
		if calls++; calls == 2 {
			cancel()
		}
	}
	sc.d.aftercareRound(ctx)
	got := hook.all()
	if len(got) != 1 || len(got[0]) != 1 {
		t.Fatalf("hook calls %v, want the one red found before the cancel", got)
	}
	if a, _ := sc.store.Read(got[0][0].ID); !a.RedNotified {
		t.Error("the announced job is not marked")
	}
}

// Until its notice is out, a job that stays red is not collected again: a
// round holds its notices, and a button may check the same job meanwhile.
func TestAWaitingNoticeIsNotCollectedTwice(t *testing.T) {
	sc := newRedScene(t)
	first := sc.d.checkUnder(context.Background(), sc.job.ID, checkOpts{})
	second := sc.d.checkUnder(context.Background(), sc.job.ID, checkOpts{})
	if len(first) != 1 || len(second) != 0 {
		t.Errorf("notices %d then %d, want 1 then 0", len(first), len(second))
	}
	sc.d.announce(append(first, second...))
	sc.check(t)
	if n := len(sc.hook.all()); n != 1 {
		t.Errorf("%d hook calls, want 1", n)
	}
}

// An acknowledged upload keeps RedNotified; a new finding that turns it red
// again and is cut short by a quit still goes out after the restart.
func TestANoticeCutShortOnAnAcknowledgedUploadComesAtTheRestart(t *testing.T) {
	sc := newRedScene(t)
	if err := sc.d.Resume(); err != nil {
		t.Fatal(err)
	}
	got := sc.check(t)
	if n := len(sc.hook.all()); n != 1 || !got.RedNotified {
		t.Fatalf("first red: %d hook calls, RedNotified %v", n, got.RedNotified)
	}
	sc.d.acknowledgeUnder(sc.job.ID, Fingerprint(got))
	got, _ = sc.store.Read(sc.job.ID)
	if c, _ := ColourOf(got, sc.d.Config(), sc.d.clock()); c != Grey || !got.RedNotified {
		t.Fatalf("after the acknowledgement: colour %s, RedNotified %v", c, got.RedNotified)
	}
	sc.srv.Remove(sc.ids[1])
	if ns := sc.d.checkUnder(context.Background(), sc.job.ID, checkOpts{}); len(ns) != 1 {
		t.Fatalf("%d notices settled for the new finding, want 1", len(ns))
	}

	d2 := New(sc.d.Config(), sc.store, sc.d.poster, sc.d.log)
	hook2 := &hookRec{}
	d2.SetOnRed(hook2.f)
	if err := d2.Resume(); err != nil {
		t.Fatal(err)
	}
	d2.aftercareRound(context.Background())
	if calls := hook2.all(); len(calls) != 1 || len(calls[0]) != 1 || calls[0][0].ID != sc.job.ID {
		t.Fatalf("after the restart: hook calls %v, want the lost notice", calls)
	}
	got, _ = sc.store.Read(sc.job.ID)
	if !got.RedNotified || got.NoticePending {
		t.Errorf("after the notice: RedNotified %v, NoticePending %v", got.RedNotified, got.NoticePending)
	}
	d2.aftercareRound(context.Background())
	if n := len(hook2.all()); n != 1 {
		t.Errorf("%d hook calls after a second round, want 1", n)
	}
}
