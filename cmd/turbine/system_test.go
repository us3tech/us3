package main

import (
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/handler"
)

// fakeLinks stands in for handler.System (system.go's links field). Its own
// name and current handler are told apart from the scheme argument, and it
// never touches a real nzblnk: registration (docs/desktop-design.md §6:
// against the real thing is opt-in, never the default `go test`).
type fakeLinks struct {
	current, own         string
	currentErr           error
	claimErr, releaseErr error
	// refuseClaim: Claim succeeds without an error, yet the system keeps
	// its old handler — lsregister's own failure mode (handler.go's
	// Register doc comment).
	refuseClaim bool
	claims      [][]string
	released    []string
}

func (f *fakeLinks) Current(string) (string, error) { return f.current, f.currentErr }
func (f *fakeLinks) Own(name string) bool           { return name != "" && name == f.own }
func (f *fakeLinks) Notify(string, string) error    { return nil }
func (f *fakeLinks) Forward(string, string) error   { return nil }

func (f *fakeLinks) Claim(_ string, command []string) error {
	f.claims = append(f.claims, command)
	if f.claimErr != nil {
		return f.claimErr
	}
	if !f.refuseClaim {
		f.current = f.own
	}
	return nil
}

func (f *fakeLinks) Release(_, previous string) error {
	f.released = append(f.released, previous)
	if f.releaseErr != nil {
		return f.releaseErr
	}
	f.current = previous
	return nil
}

// fakeSwitch stands in for handler.Switch (system.go's autostart and
// startMenu fields).
type fakeSwitch struct {
	on                    bool
	onErr                 error
	enabled               [][]string
	enableErr, disableErr error
	disabled              int
}

func (f *fakeSwitch) On() (bool, error) { return f.on, f.onErr }

func (f *fakeSwitch) Enable(command []string) error {
	f.enabled = append(f.enabled, command)
	if f.enableErr != nil {
		return f.enableErr
	}
	f.on = true
	return nil
}

func (f *fakeSwitch) Disable() error {
	f.disabled++
	if f.disableErr != nil {
		return f.disableErr
	}
	f.on = false
	return nil
}

func TestStartCommand(t *testing.T) {
	if got, want := startCommand("/opt/turbine", "/Applications/turbine.app"),
		[]string{"/usr/bin/open", "-a", "/Applications/turbine.app", "--args", "-no-browser"}; !slices.Equal(got, want) {
		t.Errorf("bundle: got %q, want %q", got, want)
	}
	if got, want := startCommand("/opt/turbine", ""),
		[]string{"/opt/turbine", "serve", "-no-browser"}; !slices.Equal(got, want) {
		t.Errorf("no bundle: got %q, want %q", got, want)
	}
}

func TestStateReadsTheSystem(t *testing.T) {
	links := &fakeLinks{current: "us3.turbine", own: "us3.turbine"}
	autostart := &fakeSwitch{on: true}
	s := &system{links: links, autostart: autostart}

	st := s.State("en")
	if !st.CanLinks || !st.Links {
		t.Errorf("links: %+v", st)
	}
	if !st.CanAutostart || !st.Autostart {
		t.Errorf("autostart: %+v", st)
	}
	if st.CanStartMenu || st.StartMenu {
		t.Errorf("start menu should be absent: %+v", st)
	}

	nada := &system{}
	if nst := nada.State("en"); nst.CanLinks || nst.CanAutostart || nst.CanStartMenu {
		t.Errorf("nil switches should show as unavailable: %+v", nst)
	}
}

func TestSetLinksRegistersAndUnregisters(t *testing.T) {
	links := &fakeLinks{current: "com.newslazer.client", own: "us3.turbine"}
	prev := filepath.Join(t.TempDir(), "previous-handler")
	s := &system{links: links, self: "/opt/turbine", lang: "en", prevPath: prev}

	if err := s.SetLinks(true, "en"); err != nil {
		t.Fatal(err)
	}
	want, err := handlerCommand(s.self, s.lang, runtime.GOOS, s.libPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(links.claims) != 1 || !slices.Equal(links.claims[0], want) {
		t.Errorf("claimed %q, want one call with %q", links.claims, want)
	}
	if got, _ := handler.LoadPrevious(prev); got != "com.newslazer.client" {
		t.Errorf("remembered predecessor %q", got)
	}

	if err := s.SetLinks(false, "en"); err != nil {
		t.Fatal(err)
	}
	if len(links.released) != 1 || links.released[0] != "com.newslazer.client" {
		t.Errorf("released %q, want one call with the predecessor", links.released)
	}
}

// A bundle with no remembered predecessor cannot be cleared, only replaced
// (docs/desktop-design.md §4.1). The page must show this, not a raw
// sentinel, and the state must keep explaining it while turbine stays the
// handler.
func TestSetLinksOffWithoutPredecessorExplains(t *testing.T) {
	links := &fakeLinks{current: "us3.turbine", own: "us3.turbine", releaseErr: handler.ErrNoPredecessor}
	prev := filepath.Join(t.TempDir(), "previous-handler") // none saved: LoadPrevious returns ""
	s := &system{links: links, prevPath: prev}

	err := s.SetLinks(false, "en")
	if err == nil || errors.Is(err, handler.ErrNoPredecessor) {
		t.Fatalf("SetLinks(false) = %v, want a translated sentence, not the raw sentinel", err)
	}

	st := s.State("en")
	if !st.Links {
		t.Errorf("Links = false, want it to stay on: %+v", st)
	}
	if st.Note != err.Error() {
		t.Errorf("Note %q, want it to match the error %q", st.Note, err.Error())
	}
}

// The app moved while autostart was on; the next desktop start must rewrite
// the entry with the new path (docs/desktop-design.md §4.3).
func TestARefreshRewritesOnlyWhatIsOn(t *testing.T) {
	autostart := &fakeSwitch{on: true}
	startMenu := &fakeSwitch{on: false}
	links := &fakeLinks{current: "us3.turbine", own: "us3.turbine"}
	s := &system{
		links: links, autostart: autostart, startMenu: startMenu,
		self: "/opt/turbine 2/turbine", lang: "en",
	}

	s.refresh()

	wantAutostart := startCommand(s.self, s.bundle)
	if len(autostart.enabled) != 1 || !slices.Equal(autostart.enabled[0], wantAutostart) {
		t.Errorf("autostart Enable calls %v, want one with %q", autostart.enabled, wantAutostart)
	}
	if len(startMenu.enabled) != 0 {
		t.Errorf("start menu Enable called although it is off: %v", startMenu.enabled)
	}
	wantLinks, err := handlerCommand(s.self, s.lang, runtime.GOOS, s.libPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(links.claims) != 1 || !slices.Equal(links.claims[0], wantLinks) {
		t.Errorf("links Claim calls %v, want one with %q", links.claims, wantLinks)
	}

	// LaunchServices follows a moved bundle on its own: refresh must not
	// re-Claim while running from one.
	links.claims = nil
	s.bundle = "/Applications/turbine.app"
	s.refresh()
	if len(links.claims) != 0 {
		t.Errorf("Claim called in bundle mode: %v", links.claims)
	}
}

// Neither desktop.Run's errors (reg.exe, powershell.exe) nor the switches'
// filesystem errors go through i18n, so a
// setter must wrap one before a viewer sees it — showing it as is would leak
// raw English (or worse) onto a German settings page. This checks the
// behavior (the raw error is not what comes back), not the wrapped wording.
func TestAFailingSwitchWrapsTheRawError(t *testing.T) {
	raw := errors.New("reg: exit status 1: access denied")
	for _, tc := range []struct {
		name string
		set  func(*system) error
	}{
		{"autostart", func(s *system) error {
			s.autostart = &fakeSwitch{enableErr: raw}
			return s.SetAutostart(true, "en")
		}},
		{"startmenu", func(s *system) error {
			s.startMenu = &fakeSwitch{enableErr: raw}
			return s.SetStartMenu(true, "en")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.set(&system{})
			if err == nil || errors.Is(err, raw) || err.Error() == raw.Error() {
				t.Errorf("got %v, want the raw error wrapped in a sentence", err)
			}
		})
	}
}

// SetLinks' own raw-error path: a handler.System call (osascript, xdg-mime,
// reg.exe under the hood) failing outright, as opposed to Register itself
// refusing the result (handled below).
func TestSetLinksWrapsARawFailure(t *testing.T) {
	raw := errors.New("osascript: exit status 1")
	links := &fakeLinks{current: "com.newslazer.client", own: "us3.turbine", claimErr: raw}
	prev := filepath.Join(t.TempDir(), "previous-handler")
	s := &system{links: links, prevPath: prev}

	err := s.SetLinks(true, "en")
	if err == nil || errors.Is(err, raw) || err.Error() == raw.Error() {
		t.Errorf("got %v, want the raw error wrapped in a sentence", err)
	}
}

// handler.Register's own two rejections are already whole, translated
// sentences (handler.IsSentence) and must reach the viewer unwrapped, not
// nested inside changeFailed's generic one.
func TestSetLinksPassesRegistersOwnRejectionThroughUnwrapped(t *testing.T) {
	links := &fakeLinks{current: "com.newslazer.client", own: "us3.turbine", refuseClaim: true}
	prev := filepath.Join(t.TempDir(), "previous-handler")
	s := &system{links: links, prevPath: prev}

	err := s.SetLinks(true, "en")
	if err == nil {
		t.Fatal("want an error")
	}
	if !handler.IsSentence(err) {
		t.Errorf("got %v, want handler's own rejection sentence, unwrapped", err)
	}
}

// Where the handler tools are missing — FreeBSD, DSM, a server — the links
// switch and the library page's hint could only fail, so neither is shown
// (docs/desktop-design.md §4).
func TestNoDesktopHidesTheLinksSwitch(t *testing.T) {
	s := &system{links: &fakeLinks{currentErr: handler.ErrUnsupported}}
	if st := s.State("en"); st.CanLinks {
		t.Errorf("CanLinks with ErrUnsupported: %+v", st)
	}
	// Any other failure is a desktop that could not be asked this once.
	s = &system{links: &fakeLinks{currentErr: errors.New("osascript: exit status 1")}}
	if st := s.State("en"); !st.CanLinks {
		t.Errorf("a passing failure hid the switch: %+v", st)
	}
}

func TestWithoutAnySwitchThePageGetsNoSystem(t *testing.T) {
	s := &system{links: &fakeLinks{currentErr: handler.ErrUnsupported}}
	if opt := s.option(); opt != nil {
		t.Errorf("option() = %v, want nil without a switch to show", opt)
	}
	s.autostart = &fakeSwitch{}
	if s.option() == nil {
		t.Error("option() = nil although start at login is available")
	}
}

// What the settings page shows comes in the page's language, not the
// process's: an app started from Finder has no LANG, and each browser asks
// in its own.
func TestSystemMessagesFollowThePagesLanguage(t *testing.T) {
	i18n.SetLang("en")
	t.Cleanup(func() { i18n.SetLang("") })
	differ := func(name string, say func(lang string) string) {
		t.Helper()
		if de, en := say("de"), say("en"); de == "" || de == en {
			t.Errorf("%s: de %q, en %q, want two different sentences", name, de, en)
		}
	}
	errText := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}

	differ("note", func(lang string) string {
		links := &fakeLinks{current: "us3.turbine", own: "us3.turbine", releaseErr: handler.ErrNoPredecessor}
		s := &system{links: links, prevPath: filepath.Join(t.TempDir(), "previous-handler")}
		s.SetLinks(false, "en")
		return s.State(lang).Note
	})
	differ("no predecessor", func(lang string) string {
		links := &fakeLinks{current: "us3.turbine", own: "us3.turbine", releaseErr: handler.ErrNoPredecessor}
		s := &system{links: links, prevPath: filepath.Join(t.TempDir(), "previous-handler")}
		return errText(s.SetLinks(false, lang))
	})
	differ("rejection", func(lang string) string {
		links := &fakeLinks{current: "com.newslazer.client", own: "us3.turbine", refuseClaim: true}
		s := &system{links: links, prevPath: filepath.Join(t.TempDir(), "previous-handler")}
		return errText(s.SetLinks(true, lang))
	})
	differ("LaunchServices", func(lang string) string {
		links := &fakeLinks{current: "com.newslazer.client", own: "us3.turbine", claimErr: handler.RefusedError{Status: "-54"}}
		s := &system{links: links, prevPath: filepath.Join(t.TempDir(), "previous-handler")}
		return errText(s.SetLinks(true, lang))
	})
	differ("unsupported", func(lang string) string {
		links := &fakeLinks{currentErr: handler.ErrUnsupported}
		s := &system{links: links, prevPath: filepath.Join(t.TempDir(), "previous-handler")}
		return errText(s.SetLinks(true, lang))
	})
	differ("raw failure", func(lang string) string {
		s := &system{autostart: &fakeSwitch{enableErr: errors.New("access denied")}}
		return errText(s.SetAutostart(true, lang))
	})
}

// A raw error that ends in a period must not leave two behind once wrapped.
func TestAWrappedErrorEndsInOnePeriod(t *testing.T) {
	s := &system{autostart: &fakeSwitch{enableErr: errors.New("The disk is full.")}}
	if err := s.SetAutostart(true, "en"); err == nil || strings.Contains(err.Error(), "..") {
		t.Errorf("got %v, want one sentence with one period", err)
	}
}
