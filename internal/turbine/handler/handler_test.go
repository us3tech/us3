package handler

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/us3tech/us3/internal/shared/i18n"
)

func TestRegisterRemembersTheHandlerBefore(t *testing.T) {
	prev := filepath.Join(t.TempDir(), "us3", "previous-handler")
	s := &fakeSystem{current: "com.newslazer.client", own: "us3.turbine"}
	got, err := Register(s, "us3test", []string{"/bin/turbine", "open"}, prev, "en")
	if err != nil {
		t.Fatal(err)
	}
	if got != "com.newslazer.client" {
		t.Errorf("previous %q", got)
	}
	if len(s.claimed) != 2 {
		t.Errorf("claimed with %q", s.claimed)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(prev)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", fi.Mode().Perm())
		}
	}
}

// After an update a user runs register again. turbine then holds the
// scheme, and remembering it would lose the real predecessor.
func TestRegisterAgainKeepsThePredecessor(t *testing.T) {
	prev := filepath.Join(t.TempDir(), "previous-handler")
	s := &fakeSystem{current: "com.newslazer.client", own: "us3.turbine"}
	if _, err := Register(s, "us3test", []string{"turbine"}, prev, "en"); err != nil {
		t.Fatal(err)
	}
	got, err := Register(s, "us3test", []string{"turbine"}, prev, "en")
	if err != nil {
		t.Fatal(err)
	}
	if got != "com.newslazer.client" {
		t.Errorf("previous %q after a second register", got)
	}
}

func TestRegisterWithoutPredecessor(t *testing.T) {
	prev := filepath.Join(t.TempDir(), "previous-handler")
	s := &fakeSystem{own: "us3.turbine"}
	got, err := Register(s, "us3test", []string{"turbine"}, prev, "en")
	if err != nil || got != "" {
		t.Errorf("got %q, %v", got, err)
	}
}

// lsregister reports success even for a bundle LaunchServices ignores
// (docs/spike-urlhandler.md). Only reading back tells.
func TestRegisterNoticesTheSystemKeptItsHandler(t *testing.T) {
	prev := filepath.Join(t.TempDir(), "previous-handler")
	s := &fakeSystem{current: "com.newslazer.client", own: "us3.turbine", refuse: true}
	if _, err := Register(s, "us3test", []string{"turbine"}, prev, "en"); err == nil {
		t.Error("no error although the system kept its handler")
	}
}

// A system that leaves the scheme without any handler after the claim has
// no name to report; the message must not end in an empty one.
func TestRegisterNoticesTheSystemTookNoHandler(t *testing.T) {
	prev := filepath.Join(t.TempDir(), "previous-handler")
	s := &fakeSystem{own: "us3.turbine", refuse: true}
	_, err := Register(s, "us3test", []string{"turbine"}, prev, "en")
	if err == nil {
		t.Fatal("no error although the system took no handler")
	}
	if err.Error() == i18n.TfIn("en", "The system still opens %s: links with %s.", "us3test", "") {
		t.Errorf("reported an empty handler: %v", err)
	}
}

func TestPreviousRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "previous-handler")
	cmd := `"C:\Program Files\NZB Monkey\nzbmonkey.exe" "%1"`
	if err := SavePrevious(path, cmd); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadPrevious(path); err != nil || got != cmd {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestMissingPreviousIsEmpty(t *testing.T) {
	got, err := LoadPrevious(filepath.Join(t.TempDir(), "none"))
	if got != "" || err != nil {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestUnregisterHandsTheSchemeBack(t *testing.T) {
	prev := filepath.Join(t.TempDir(), "previous-handler")
	SavePrevious(prev, "com.newslazer.client")
	s := &fakeSystem{current: "us3.turbine.app", own: "us3.turbine.app"}
	if err := Unregister(s, Scheme, prev); err != nil {
		t.Fatal(err)
	}
	if s.current != "com.newslazer.client" {
		t.Errorf("after Unregister the scheme opens with %q, want the predecessor", s.current)
	}
}

// The predecessor is turbine itself, an old applet — it must never come
// back as a handler (docs/desktop-design.md §4).
func TestReleaseNeverRestoresTurbineItself(t *testing.T) {
	prev := filepath.Join(t.TempDir(), "previous-handler")
	SavePrevious(prev, "us3.turbine")
	s := &fakeSystem{current: "us3.turbine.app", own: "us3.turbine.app", alsoOwn: "us3.turbine"}
	if err := Unregister(s, Scheme, prev); err != nil {
		t.Fatal(err)
	}
	if len(s.released) != 1 || s.released[0] != "" {
		t.Errorf("released to %q, want no predecessor", s.released)
	}
}

func TestUnregisterLeavesAForeignHandlerAlone(t *testing.T) {
	prev := filepath.Join(t.TempDir(), "previous-handler")
	s := &fakeSystem{current: "com.newslazer.client", own: "us3.turbine.app"}
	if err := Unregister(s, Scheme, prev); err != nil {
		t.Fatal(err)
	}
	if len(s.released) != 0 {
		t.Error("Unregister touched a scheme turbine does not hold")
	}
}

// A rejection is read by whoever asked — the settings page answers each
// browser in its own language, not the process's.
func TestRegisterRejectsInTheCallersLanguage(t *testing.T) {
	i18n.SetLang("en")
	t.Cleanup(func() { i18n.SetLang("") })
	reject := func(lang string) string {
		s := &fakeSystem{current: "com.newslazer.client", own: "us3.turbine", refuse: true}
		_, err := Register(s, "us3test", []string{"turbine"}, filepath.Join(t.TempDir(), "previous-handler"), lang)
		if err == nil {
			t.Fatal("no error although the system kept its handler")
		}
		return err.Error()
	}
	if reject("de") == reject("en") {
		t.Error("the rejection ignores the language it was asked in")
	}
}
