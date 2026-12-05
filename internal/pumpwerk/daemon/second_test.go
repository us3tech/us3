package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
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
)

var t0 = time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)

func TestSecondSteps(t *testing.T) {
	h, m := time.Hour, time.Minute
	for grace, want := range map[time.Duration][]time.Duration{
		24 * h: {15 * m, h, 3 * h, 6 * h, 12 * h, 24 * h},
		5 * h:  {15 * m, h, 3 * h, 5 * h},
		30 * h: {15 * m, h, 3 * h, 6 * h, 12 * h, 24 * h, 30 * h},
		72 * h: {15 * m, h, 3 * h, 6 * h, 12 * h, 24 * h, 48 * h, 72 * h},
		1 * h:  {15 * m, h},
	} {
		if got := secondSteps(grace); !slices.Equal(got, want) {
			t.Errorf("secondSteps(%v) = %v, want %v", grace, got, want)
		}
	}
}

func waitingJob() *state.Job {
	return &state.Job{SecondState: state.SecondWaiting, SecondSince: t0}
}

func TestSecondNextFollowsTheSteps(t *testing.T) {
	grace := 24 * time.Hour
	j := waitingJob()
	if got, want := SecondNext(j, grace), t0.Add(15*time.Minute); !got.Equal(want) {
		t.Errorf("fresh: %v, want %v", got, want)
	}
	j.SecondTried = t0.Add(20 * time.Minute)
	if got, want := SecondNext(j, grace), t0.Add(time.Hour); !got.Equal(want) {
		t.Errorf("after 20m: %v, want %v", got, want)
	}
	j.SecondState = state.SecondOK
	if got := SecondNext(j, grace); !got.IsZero() {
		t.Errorf("not waiting: %v, want zero", got)
	}
}

func TestAMissedStepIsDueOnceAtOnce(t *testing.T) {
	grace := 24 * time.Hour
	j := waitingJob()
	j.SecondTried = t0.Add(16 * time.Minute)
	now := t0.Add(7 * time.Hour)
	if next := SecondNext(j, grace); !next.Equal(t0.Add(time.Hour)) || next.After(now) {
		t.Fatalf("next = %v, want %v and due", next, t0.Add(time.Hour))
	}
	secondAfter(j, now, grace, "h", 3, nil)
	if got, want := SecondNext(j, grace), t0.Add(12*time.Hour); !got.Equal(want) {
		t.Errorf("after catch-up: %v, want %v", got, want)
	}
}

func TestSecondAfter(t *testing.T) {
	grace := 24 * time.Hour
	h := time.Hour
	boom := errors.New("boom")
	for _, c := range []struct {
		name     string
		lastChk  time.Duration // zero: none
		missing0 int
		off      time.Duration
		missing  int
		err      error
		state    state.Second
		wantMiss int
		checked  bool
	}{
		{"all there", 0, 0, h, 0, nil, state.SecondOK, 0, true},
		{"missing, grace open", 0, 0, h, 3, nil, state.SecondWaiting, 3, true},
		{"missing at the end", 0, 0, 24 * h, 3, nil, state.SecondProblem, 3, true},
		{"unreachable, grace open", 0, 0, h, 0, boom, state.SecondWaiting, 0, false},
		{"never reachable", 0, 0, 24 * h, 0, boom, state.SecondUnchecked, 0, false},
		{"unreachable after a finding", 12 * h, 2, 24 * h, 0, boom, state.SecondProblem, 2, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			j := waitingJob()
			j.SecondMissing = c.missing0
			if c.lastChk != 0 {
				j.SecondLastCheck = t0.Add(c.lastChk)
			}
			prevChk := j.SecondLastCheck
			now := t0.Add(c.off)
			secondAfter(j, now, grace, "host", c.missing, c.err)
			if j.SecondState != c.state || j.SecondMissing != c.wantMiss {
				t.Errorf("state %q missing %d, want %q %d", j.SecondState, j.SecondMissing, c.state, c.wantMiss)
			}
			if !j.SecondTried.Equal(now) || j.SecondHost != "host" {
				t.Errorf("tried %v host %q", j.SecondTried, j.SecondHost)
			}
			if c.err != nil {
				if j.SecondError != "boom" {
					t.Errorf("error %q", j.SecondError)
				}
				if !j.SecondLastCheck.Equal(prevChk) {
					t.Errorf("last check moved to %v", j.SecondLastCheck)
				}
				return
			}
			if j.SecondError != "" || !j.SecondLastCheck.Equal(now) {
				t.Errorf("error %q last check %v", j.SecondError, j.SecondLastCheck)
			}
			if c.state == state.SecondOK && !j.SecondConfirmed.Equal(now) {
				t.Errorf("confirmed %v", j.SecondConfirmed)
			}
		})
	}
}

func TestSecondAftercare(t *testing.T) {
	f, c0 := t0, t0.Add(time.Hour)
	now := t0.Add(48 * time.Hour)
	for _, c := range []struct {
		name      string
		job       state.Job
		missing   int
		state     state.Second
		confirmed time.Time
		since     time.Time
	}{
		{"confirmed stays", state.Job{SecondState: state.SecondOK, SecondConfirmed: c0, SecondSince: f}, 0, state.SecondOK, c0, f},
		{"confirmed to problem", state.Job{SecondState: state.SecondOK, SecondConfirmed: c0, SecondSince: f}, 2, state.SecondProblem, c0, f},
		{"problem to confirmed", state.Job{SecondState: state.SecondProblem, SecondMissing: 1, SecondSince: f}, 0, state.SecondOK, now, f},
		{"unchecked to problem", state.Job{SecondState: state.SecondUnchecked, SecondSince: f}, 2, state.SecondProblem, time.Time{}, f},
		{"never checked, all there", state.Job{Finished: f}, 0, state.SecondOK, now, f},
		{"never checked, missing", state.Job{Finished: f}, 2, state.SecondProblem, time.Time{}, f},
	} {
		t.Run(c.name, func(t *testing.T) {
			j := c.job
			secondAftercare(&j, now, "host", c.missing)
			if j.SecondState != c.state || j.SecondMissing != c.missing || j.SecondHost != "host" {
				t.Errorf("state %q missing %d host %q", j.SecondState, j.SecondMissing, j.SecondHost)
			}
			if !j.SecondLastCheck.Equal(now) || !j.SecondConfirmed.Equal(c.confirmed) || !j.SecondSince.Equal(c.since) {
				t.Errorf("last %v confirmed %v since %v", j.SecondLastCheck, j.SecondConfirmed, j.SecondSince)
			}
			if j.SecondError != "" {
				t.Errorf("error %q", j.SecondError)
			}
		})
	}
}

func TestSecondWaitStartsOver(t *testing.T) {
	for _, st := range []state.Second{state.SecondOK, state.SecondProblem} {
		j := &state.Job{SecondState: st, SecondMissing: 2, SecondError: "x",
			SecondTried: t0, SecondLastCheck: t0, SecondConfirmed: t0}
		since := t0.Add(5 * time.Hour)
		secondWait(j, "new", since)
		if j.SecondState != state.SecondWaiting || j.SecondHost != "new" || !j.SecondSince.Equal(since) ||
			!j.SecondTried.IsZero() || !j.SecondLastCheck.IsZero() || !j.SecondConfirmed.IsZero() ||
			j.SecondMissing != 0 || j.SecondError != "" {
			t.Errorf("from %q: %+v", st, j)
		}
	}
}

const secondHost = "second.example"

// readByHost answers each host with its own fake server.
func readByHost(m map[string]*nntptest.Server) Reader {
	return func(s config.ServerConfig) (*nntp.Conn, error) { return m[s.ReadHost].Dial() }
}

// testClock is a clock a test moves while other goroutines read it.
type testClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *testClock) set(at time.Time) {
	c.mu.Lock()
	c.at = at
	c.mu.Unlock()
}

func startServer(t *testing.T, ids ...string) *nntptest.Server {
	t.Helper()
	srv, err := nntptest.Start(ids...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return srv
}

func withSecond(d *Service, on bool, host string) {
	cfg := d.Config()
	cfg.Second.Check = on
	cfg.Second.Host = host
	cfg.Second.Connections = 2
	cfg.Second.GraceHours = 24
	d.Apply(cfg)
}

// confirmScene is a done job, finished at t0 and waiting for its
// confirmation, with a first server and a second one that both hold every
// article; the clock stands at t0.
type confirmScene struct {
	d             *Service
	store         *state.Store
	job           *state.Job
	ids           []string
	first, second *nntptest.Server
	clock         *testClock
	log           *bytes.Buffer
}

func newConfirmScene(t *testing.T) *confirmScene {
	t.Helper()
	d, store, dir := setup(t, newFakeServer())
	a, tok := doneJob(t, store, dir, 400_000)
	ids := segmentIDs(tok)
	sc := &confirmScene{d: d, store: store, ids: ids,
		first: startServer(t, ids...), second: startServer(t, ids...),
		clock: &testClock{at: t0}, log: &bytes.Buffer{}}
	d.log = slog.New(slog.NewTextHandler(sc.log, nil))
	d.clock = sc.clock.now
	d.SetReader(readByHost(map[string]*nntptest.Server{
		d.Config().Server.ReadHost: sc.first, secondHost: sc.second}))
	withSecond(d, true, secondHost)
	a.Finished = t0
	secondWait(a, secondHost, t0)
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}
	sc.job = a
	return sc
}

func (sc *confirmScene) round(t *testing.T, at time.Duration) *state.Job {
	t.Helper()
	sc.clock.set(t0.Add(at))
	sc.d.confirmRound(context.Background())
	got, err := sc.store.Read(sc.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestADoneJobWaitsForItsConfirmation(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprint("check ", on), func(t *testing.T) {
			d, _, dir := setup(t, newFakeServer())
			withSecond(d, on, secondHost)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			start(t, d, ctx, false)
			a, err := d.Enqueue(sourceFile(t, dir, 200_000))
			if err != nil {
				t.Fatal(err)
			}
			got := waitFor(t, d, state.Done, a.ID)
			if !on {
				if got.SecondState != "" || got.SecondHost != "" || !got.SecondSince.IsZero() {
					t.Errorf("check off: state %q host %q since %v", got.SecondState, got.SecondHost, got.SecondSince)
				}
				return
			}
			if got.SecondState != state.SecondWaiting || got.SecondHost != secondHost ||
				!got.SecondSince.Equal(got.Finished) {
				t.Errorf("state %q host %q since %v finished %v", got.SecondState, got.SecondHost, got.SecondSince, got.Finished)
			}
		})
	}
}

func TestConfirmationConfirmsWhenAllAreThere(t *testing.T) {
	sc := newConfirmScene(t)
	if got := sc.round(t, 10*time.Minute); got.SecondState != state.SecondWaiting || !got.SecondTried.IsZero() {
		t.Fatalf("checked before its step: %q tried %v", got.SecondState, got.SecondTried)
	}
	got := sc.round(t, 15*time.Minute)
	if got.SecondState != state.SecondOK || !got.SecondConfirmed.Equal(t0.Add(15*time.Minute)) || got.SecondMissing != 0 {
		t.Errorf("state %q confirmed %v missing %d", got.SecondState, got.SecondConfirmed, got.SecondMissing)
	}
	if n := len(sc.first.Heads()); n != 0 {
		t.Errorf("the first server was asked %d times", n)
	}
	if n := len(sc.second.Heads()); n < len(sc.ids) {
		t.Errorf("the second server was asked %d times, want at least %d", n, len(sc.ids))
	}
	if !strings.Contains(sc.log.String(), "second_check") || !strings.Contains(sc.log.String(), "second_confirmed") {
		t.Errorf("log: %s", sc.log)
	}
	asked := len(sc.second.Heads())
	sc.round(t, 2*time.Hour)
	if len(sc.second.Heads()) != asked {
		t.Error("a confirmed job was checked again")
	}
}

func TestConfirmationWaitsAndThenFindsAProblem(t *testing.T) {
	sc := newConfirmScene(t)
	sc.second.Remove(sc.ids[0], sc.ids[1])
	got := sc.round(t, 15*time.Minute)
	if got.SecondState != state.SecondWaiting || got.SecondMissing != 2 {
		t.Fatalf("at 15m: state %q missing %d", got.SecondState, got.SecondMissing)
	}
	got = sc.round(t, 24*time.Hour)
	if got.SecondState != state.SecondProblem || got.SecondMissing != 2 {
		t.Errorf("at 24h: state %q missing %d", got.SecondState, got.SecondMissing)
	}
	if !strings.Contains(sc.log.String(), "second_problem") {
		t.Errorf("log: %s", sc.log)
	}
}

func TestAnUnreachableSecondIsNeverAFinding(t *testing.T) {
	sc := newConfirmScene(t)
	sc.second.FailAll(true)
	got := sc.round(t, 15*time.Minute)
	if got.SecondState != state.SecondWaiting || got.SecondError == "" || got.SecondMissing != 0 ||
		!got.SecondLastCheck.IsZero() {
		t.Fatalf("at 15m: state %q error %q missing %d last %v", got.SecondState, got.SecondError, got.SecondMissing, got.SecondLastCheck)
	}
	if !strings.Contains(sc.log.String(), "second_unreachable") {
		t.Errorf("log: %s", sc.log)
	}
	got = sc.round(t, 24*time.Hour)
	if got.SecondState != state.SecondUnchecked || got.SecondMissing != 0 || got.SecondError == "" {
		t.Errorf("at 24h: state %q missing %d error %q", got.SecondState, got.SecondMissing, got.SecondError)
	}
}

func TestASecondErrorNeverHoldsTheCredentials(t *testing.T) {
	sc := newConfirmScene(t)
	const user, pass = "confirmuser", "hunter2secret"
	cfg := sc.d.Config()
	cfg.Second.User, cfg.Second.Pass = user, pass
	sc.d.Apply(cfg)
	sc.d.SetReader(func(s config.ServerConfig) (*nntp.Conn, error) {
		u, p := s.Credentials()
		return nil, fmt.Errorf("481 login %s with %s refused", u, p)
	})
	got := sc.round(t, 15*time.Minute)
	for what, text := range map[string]string{"SecondError": got.SecondError, "log": sc.log.String()} {
		if !strings.Contains(text, "********") || strings.Contains(text, user) || strings.Contains(text, pass) {
			t.Errorf("%s: %s", what, text)
		}
	}
}

func TestConfirmationRunsBesideAnUploadAndWhilePaused(t *testing.T) {
	sc := newConfirmScene(t)
	sc.second.Remove(sc.ids[0])
	h := newFakeServer()
	release := make(chan struct{})
	sc.d.poster = func(s config.ServerConfig) (upload.Articles, error) {
		next, err := h.conn(s)
		return &gatedPoster{next: next, hold: 0, release: release}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, sc.d, ctx, false)
	up, err := sc.d.Enqueue(sourceFile(t, t.TempDir(), 200_000))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300 && sc.d.Status().Current == nil; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if sc.d.Status().Current == nil {
		t.Fatal("the upload never started")
	}
	if err := sc.d.Pause(); err != nil {
		t.Fatal(err)
	}

	got := sc.round(t, 24*time.Hour)
	if got.SecondState != state.SecondProblem || got.SecondMissing != 1 {
		t.Errorf("beside an upload and paused: state %q missing %d", got.SecondState, got.SecondMissing)
	}

	close(release)
	if err := sc.d.Continue(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, sc.d, state.Done, up.ID)
}

func TestARepostWaitsAgain(t *testing.T) {
	d, store, _, a, _ := repostScene(t)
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
	if got.Reposts != 1 || got.SecondState != state.SecondWaiting || !got.SecondSince.Equal(got.LastRepost) ||
		!got.SecondConfirmed.IsZero() {
		t.Errorf("reposts %d state %q since %v last repost %v confirmed %v",
			got.Reposts, got.SecondState, got.SecondSince, got.LastRepost, got.SecondConfirmed)
	}
}

func TestAWaitingJobFollowsANewHost(t *testing.T) {
	sc := newConfirmScene(t)
	other := startServer(t, sc.ids...)
	sc.d.SetReader(readByHost(map[string]*nntptest.Server{
		sc.d.Config().Server.ReadHost: sc.first, secondHost: sc.second, "other.example": other}))
	withSecond(sc.d, true, "other.example")
	got := sc.round(t, 15*time.Minute)
	if len(sc.second.Heads()) != 0 || len(other.Heads()) == 0 {
		t.Errorf("old host asked %d times, new host %d", len(sc.second.Heads()), len(other.Heads()))
	}
	if got.SecondHost != "other.example" || got.SecondState != state.SecondOK {
		t.Errorf("host %q state %q", got.SecondHost, got.SecondState)
	}
}

func TestTheCheckOffChecksNothing(t *testing.T) {
	sc := newConfirmScene(t)
	withSecond(sc.d, false, secondHost)
	before, _ := sc.store.Read(sc.job.ID)
	got := sc.round(t, 25*time.Hour)
	if len(sc.first.Heads())+len(sc.second.Heads()) != 0 {
		t.Error("a server was asked with the check off")
	}
	if got.SecondState != before.SecondState || !got.SecondTried.Equal(before.SecondTried) ||
		got.SecondHost != before.SecondHost {
		t.Errorf("job changed: %+v", got)
	}
}

func TestAGraceThatRanOutWhileOffDecidesAtOnce(t *testing.T) {
	sc := newConfirmScene(t)
	sc.second.Remove(sc.ids[0])
	withSecond(sc.d, false, secondHost)
	if got := sc.round(t, 30*time.Hour); got.SecondState != state.SecondWaiting {
		t.Fatalf("off: state %q", got.SecondState)
	}
	withSecond(sc.d, true, secondHost)
	got := sc.round(t, 30*time.Hour)
	if got.SecondState != state.SecondProblem || got.SecondMissing != 1 {
		t.Errorf("state %q missing %d", got.SecondState, got.SecondMissing)
	}
}

// A job checked at 24 hours of a 48-hour grace has no step left once the
// grace is lowered to 24 hours: the grace has run out, so the next round
// decides (docs/pumpwerk-second-provider-design.md §10).
func TestALoweredGraceDecidesAWaitingJob(t *testing.T) {
	setGrace := func(sc *confirmScene, hours int) {
		cfg := sc.d.Config()
		cfg.Second.GraceHours = hours
		sc.d.Apply(cfg)
	}
	t.Run("missing", func(t *testing.T) {
		sc := newConfirmScene(t)
		setGrace(sc, 48)
		sc.second.Remove(sc.ids[0])
		if got := sc.round(t, 24*time.Hour); got.SecondState != state.SecondWaiting {
			t.Fatalf("at 24h of 48h: state %q", got.SecondState)
		}
		setGrace(sc, 24)
		got := sc.round(t, 24*time.Hour+time.Minute)
		if got.SecondState != state.SecondProblem || got.SecondMissing != 1 {
			t.Errorf("state %q missing %d", got.SecondState, got.SecondMissing)
		}
	})
	t.Run("all there", func(t *testing.T) {
		sc := newConfirmScene(t)
		setGrace(sc, 48)
		sc.second.FailAll(true)
		if got := sc.round(t, 24*time.Hour); got.SecondState != state.SecondWaiting {
			t.Fatalf("at 24h of 48h: state %q", got.SecondState)
		}
		sc.second.FailAll(false)
		setGrace(sc, 24)
		got := sc.round(t, 24*time.Hour+time.Minute)
		if got.SecondState != state.SecondOK {
			t.Errorf("state %q error %q", got.SecondState, got.SecondError)
		}
	})
}

// A confirmation saves its finding while cleanUp moves the source: the job on
// disk must end with both the new Source and the finding.
func TestCleanUpAndConfirmationKeepEachOthersFields(t *testing.T) {
	sc := newConfirmScene(t)
	cfg := sc.d.Config()
	cfg.InDir, cfg.DoneDir = filepath.Dir(sc.job.Source), t.TempDir()
	sc.d.Apply(cfg)
	sc.clock.set(t0.Add(15 * time.Minute))
	confirmed := false
	sc.d.beforeSourceLock = func() {
		sc.d.confirm(context.Background(), sc.job.ID)
		confirmed = true
	}
	a, err := sc.store.Read(sc.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	sc.d.cleanUp(a)
	if !confirmed {
		t.Fatal("cleanUp never moved the source")
	}
	got, err := sc.store.Read(sc.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(got.Source) != cfg.DoneDir {
		t.Errorf("Source %q, want it in %q", got.Source, cfg.DoneDir)
	}
	if got.SecondState != state.SecondOK || !got.SecondConfirmed.Equal(t0.Add(15*time.Minute)) {
		t.Errorf("the confirmation is lost: state %q confirmed %v", got.SecondState, got.SecondConfirmed)
	}
}

// A user name of one or two characters would turn every such letter pair of
// the text into stars; the password is replaced whatever its length.
func TestRedactSparesShortUserNames(t *testing.T) {
	for _, c := range []struct{ user, pass, text, want string }{
		{"ab", "pw", "481 login ab with pw refused", "481 login ab with ******** refused"},
		{"a", "", "read: connection reset by peer at a", "read: connection reset by peer at a"},
		{"bob", "x", "481 bob x", "481 ******** ********"},
		{"confirmuser", "", "481 confirmuser refused", "481 ******** refused"},
	} {
		got := redact(c.text, config.SecondConfig{User: c.user, Pass: c.pass})
		if got != c.want {
			t.Errorf("user %q pass %q: %q, want %q", c.user, c.pass, got, c.want)
		}
	}
}
