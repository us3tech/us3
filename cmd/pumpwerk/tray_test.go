package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
)

type fakeView struct {
	calls chan string
	page  string
}

func newFakeView() *fakeView { return &fakeView{calls: make(chan string, 64)} }

func (v *fakeView) SetStatus(s string) { v.calls <- "status:" + s }
func (v *fakeView) SetToggle(s string) { v.calls <- "toggle:" + s }
func (v *fakeView) Notify(t, m string) { v.calls <- "notify:" + t + "|" + m }
func (v *fakeView) NotifyPage(t, m, page string) {
	v.page = page
	v.calls <- "notify:" + t + "|" + m
}

func (v *fakeView) next(t *testing.T) string {
	t.Helper()
	select {
	case c := <-v.calls:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no call from the tray")
		return ""
	}
}

func (v *fakeView) none(t *testing.T) {
	t.Helper()
	select {
	case c := <-v.calls:
		t.Fatalf("unexpected call %q", c)
	default:
	}
}

type fakeService struct {
	mu                sync.Mutex
	st                daemon.Status
	cfg               config.Config
	changed           chan struct{}
	polled            chan struct{} // one value per Changed call
	pauseErr, contErr error
	pauses, conts     int
}

func newFakeService() *fakeService {
	return &fakeService{changed: make(chan struct{}), polled: make(chan struct{}, 64)}
}

func (s *fakeService) Status() daemon.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}

func (s *fakeService) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.polled <- struct{}{}
	return s.changed
}

func (s *fakeService) Config() config.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

func (s *fakeService) Pause() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pauses++
	if s.pauseErr == nil {
		s.st.Paused = true
	}
	return s.pauseErr
}

func (s *fakeService) Continue() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conts++
	if s.contErr == nil {
		s.st.Paused = false
	}
	return s.contErr
}

func (s *fakeService) Paused() (bool, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Paused, s.st.PausedSince
}

func (s *fakeService) set(f func(*daemon.Status)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.st)
}

// change signals a change and waits until the watcher has fetched the next
// channel, so the signal is known to be taken.
func (s *fakeService) change(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	old := s.changed
	s.changed = make(chan struct{})
	s.mu.Unlock()
	close(old)
	select {
	case <-s.polled:
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher did not take the change")
	}
}

// start runs watchTray and returns its tick channel; the first Changed call
// is drained.
func start(t *testing.T, v *fakeView, s *fakeService) (tick chan time.Time, stop func()) {
	t.Helper()
	tick = make(chan time.Time)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { watchTray(ctx, v, s, tick, time.UTC); close(done) }()
	stop = func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("watchTray did not end")
		}
	}
	t.Cleanup(stop)
	<-s.polled
	return tick, stop
}

func TestTrayStatusPerState(t *testing.T) {
	loc := time.UTC
	since := time.Date(2026, 10, 23, 14, 3, 0, 0, loc)
	job := &state.Job{Source: "/in/Sintel.mkv"}
	for _, tc := range []struct {
		st             daemon.Status
		status, toggle string
	}{
		{daemon.Status{}, "Ready", "Pause"},
		{daemon.Status{Current: job, Posted: 0, Total: 0}, "Uploading · Sintel.mkv · 0 %", "Pause"},
		{daemon.Status{Current: job, Posted: 429, Total: 1000}, "Uploading · Sintel.mkv · 42 %", "Pause"},
		{daemon.Status{Repost: &daemon.Repost{Name: "Sintel.mkv", Posted: 1, Total: 4}}, "Reposting · Sintel.mkv", "Pause"},
		{daemon.Status{Paused: true, PausedSince: since}, "Paused since 14:03", "Continue"},
		{daemon.Status{Paused: true, PausedSince: since, Current: job, Posted: 999, Total: 1000}, "Paused since 14:03 · Sintel.mkv at 99 %", "Continue"},
		{daemon.Status{Paused: true, PausedSince: since, Repost: &daemon.Repost{Name: "Sintel.mkv", Posted: 1, Total: 4}}, "Paused since 14:03 · Sintel.mkv at 25 %", "Continue"},
	} {
		s, g := trayStatus("en", tc.st, loc)
		if s != tc.status || g != tc.toggle {
			t.Errorf("%+v: %q / %q, want %q / %q", tc.st, s, g, tc.status, tc.toggle)
		}
	}
	for _, tc := range []struct {
		st             daemon.Status
		status, toggle string
	}{
		{daemon.Status{}, "Bereit", "Anhalten"},
		{daemon.Status{Current: job, Posted: 429, Total: 1000}, "Lädt hoch · Sintel.mkv · 42 %", "Anhalten"},
		{daemon.Status{Repost: &daemon.Repost{Name: "Sintel.mkv", Posted: 1, Total: 4}}, "Postet nach · Sintel.mkv", "Anhalten"},
		{daemon.Status{Paused: true, PausedSince: since}, "Angehalten seit 14:03", "Fortsetzen"},
		{daemon.Status{Paused: true, PausedSince: since, Current: job, Posted: 999, Total: 1000}, "Angehalten seit 14:03 · Sintel.mkv bei 99 %", "Fortsetzen"},
	} {
		if s, g := trayStatus("de", tc.st, loc); s != tc.status || g != tc.toggle {
			t.Errorf("de %+v: %q / %q, want %q / %q", tc.st, s, g, tc.status, tc.toggle)
		}
	}
}

func TestTheToggleFollowsTheDaemon(t *testing.T) {
	s, v := newFakeService(), newFakeView()
	toggle(s, v)
	if s.pauses != 1 || s.conts != 0 {
		t.Fatalf("pauses %d, continues %d, want 1 and 0", s.pauses, s.conts)
	}
	toggle(s, v)
	if s.pauses != 1 || s.conts != 1 {
		t.Fatalf("pauses %d, continues %d, want 1 and 1", s.pauses, s.conts)
	}
	v.none(t)
}

func TestAFailedToggleNotifies(t *testing.T) {
	var logged bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	s, v := newFakeService(), newFakeView()
	s.pauseErr = errors.New("read-only")
	toggle(s, v)
	if got, want := v.next(t), "notify:pmpwrk|The pause holds, but it could not be saved; a restart would forget it."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	s.pauseErr = nil
	s.set(func(st *daemon.Status) { st.Paused = true })
	s.contErr = errors.New("read-only")
	toggle(s, v)
	for _, ev := range []string{"tray_pause_failed", "tray_continue_failed"} {
		if !strings.Contains(logged.String(), ev) {
			t.Errorf("log lacks %s: %q", ev, logged.String())
		}
	}
	if got, want := v.next(t), "notify:pmpwrk|The upload goes on, but the saved pause could not be removed; a restart would pause again."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheTrayDrawsAtOnceAndOnlyOnChange(t *testing.T) {
	s, v := newFakeService(), newFakeView()
	tick, _ := start(t, v, s)
	if got := v.next(t); got != "status:Ready" {
		t.Fatalf("got %q", got)
	}
	if got := v.next(t); got != "toggle:Pause" {
		t.Fatalf("got %q", got)
	}
	// The third send is taken only after the loop has finished the first two.
	for range 3 {
		tick <- time.Now()
	}
	v.none(t)
}

func TestTheTrayRedrawsOnATickAfterAChange(t *testing.T) {
	s, v := newFakeService(), newFakeView()
	tick, _ := start(t, v, s)
	v.next(t)
	v.next(t)
	s.set(func(st *daemon.Status) {
		st.Paused, st.PausedSince = true, time.Date(2026, 10, 23, 9, 5, 0, 0, time.UTC)
	})
	s.change(t)
	v.none(t)
	tick <- time.Now()
	if got := v.next(t); got != "status:Paused since 09:05" {
		t.Fatalf("got %q", got)
	}
	if got := v.next(t); got != "toggle:Continue" {
		t.Fatalf("got %q", got)
	}
	for range 3 {
		tick <- time.Now()
	}
	v.none(t)
}

func TestTheTrayFollowsARunningUpload(t *testing.T) {
	s, v := newFakeService(), newFakeView()
	job := &state.Job{Source: "/in/a.mkv"}
	s.set(func(st *daemon.Status) { st.Current, st.Total = job, 100 })
	tick, _ := start(t, v, s)
	v.next(t)
	v.next(t)
	for _, p := range []int{10, 20} {
		s.set(func(st *daemon.Status) { st.Posted = p })
		tick <- time.Now()
		want := map[int]string{10: "status:Uploading · a.mkv · 10 %", 20: "status:Uploading · a.mkv · 20 %"}[p]
		if got := v.next(t); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func TestTheTrayFollowsTheLanguage(t *testing.T) {
	s, v := newFakeService(), newFakeView()
	tick, _ := start(t, v, s)
	v.next(t)
	v.next(t)
	s.mu.Lock()
	s.cfg.Web.Language = "de"
	s.mu.Unlock()
	s.change(t)
	tick <- time.Now()
	if got := v.next(t); got != "status:Bereit" {
		t.Fatalf("got %q", got)
	}
	if got := v.next(t); got != "toggle:Anhalten" {
		t.Fatalf("got %q", got)
	}
}

func TestWatchTrayEndsWithItsContext(t *testing.T) {
	s, v := newFakeService(), newFakeView()
	_, stop := start(t, v, s)
	stop()
}

func TestTheTrayGetsOneNotificationPerRound(t *testing.T) {
	one := daemon.Notice{ID: "a", Name: "Sintel (2010).mkv", Sentence: "Missing at news.example — segments: 7."}
	v := newFakeView()
	notifyRed(v, "en", testBase, nil)
	v.none(t)
	notifyRed(v, "en", testBase, []daemon.Notice{one})
	if got, want := v.next(t), "notify:pmpwrk|Sintel (2010).mkv needs you — Missing at news.example — segments: 7."; got != want {
		t.Errorf("one: %q, want %q", got, want)
	}
	notifyRed(v, "en", testBase, []daemon.Notice{one, {ID: "b"}, {ID: "c"}})
	if got, want := v.next(t), "notify:pmpwrk|3 uploads need you."; got != want {
		t.Errorf("three: %q, want %q", got, want)
	}
	v.none(t)
	notifyRed(v, "de", testBase, []daemon.Notice{one, {ID: "b"}})
	if got, want := v.next(t), "notify:pmpwrk|2 Uploads brauchen dich."; got != want {
		t.Errorf("German: %q, want %q", got, want)
	}
}

// docs/release-design.md §3.5: pmpwrk's notifications carry its own name and
// the app icon, kept in step with build/desktop by make icons.
func TestTheNotificationIconIsTheAppIcon(t *testing.T) {
	want, err := os.ReadFile("../../build/desktop/pmpwrk/app-256.png")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(appIcon, want) {
		t.Error("cmd/pumpwerk/icons/app-256.png differs from build/desktop/pmpwrk/app-256.png; run make icons")
	}
	if appID.ID != "us3.pmpwrk" || appID.Name != "pmpwrk" {
		t.Errorf("appID %+v", appID)
	}
}

const testBase = "http://127.0.0.1:8080"

func TestARedNoticeCarriesItsAftercarePage(t *testing.T) {
	v := newFakeView()
	notifyRed(v, "en", testBase, []daemon.Notice{{ID: "a b", Name: "Sintel.mkv", Sentence: "x"}})
	if v.page != testBase+"/aftercare/a%20b" {
		t.Errorf("page %q", v.page)
	}
	notifyRed(v, "en", testBase, []daemon.Notice{{ID: "1"}, {ID: "2"}})
	if v.page != testBase+"/aftercare" {
		t.Errorf("page %q", v.page)
	}
}
