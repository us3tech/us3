package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/us3tech/us3/internal/shared/desktop"
)

// fakeSwitch stands in for the system's start-at-login entry.
type fakeSwitch struct {
	on        bool
	enabled   [][]string
	disabled  int
	enableErr error
	onErr     error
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
	f.on = false
	return nil
}

func markerThere(t *testing.T, dir string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(dir, "autostart"))
	return err == nil
}

func TestTheFirstDesktopStartSwitchesAutostartOn(t *testing.T) {
	dir := t.TempDir()
	sw := &fakeSwitch{}
	cmd := []string{"/opt/pmpwrk", "serve", "-no-browser"}
	enabled, err := firstAutostart(dir, sw, cmd)
	if err != nil || !enabled {
		t.Fatalf("enabled %v, %v", enabled, err)
	}
	if len(sw.enabled) != 1 || !slices.Equal(sw.enabled[0], cmd) {
		t.Errorf("Enable calls: %v", sw.enabled)
	}
	if !markerThere(t, dir) {
		t.Error("no marker after the first start")
	}
}

func TestALaterStartLeavesTheUsersChoice(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "autostart"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sw := &fakeSwitch{}
	if _, err := firstAutostart(dir, sw, []string{"/opt/pmpwrk", "serve", "-no-browser"}); err != nil {
		t.Fatal(err)
	}
	if len(sw.enabled) != 0 || sw.on {
		t.Errorf("the switch was turned on again: %v", sw.enabled)
	}
}

func TestAFailedDefaultIsNotRetried(t *testing.T) {
	dir := t.TempDir()
	sw := &fakeSwitch{enableErr: errors.New("reg.exe failed")}
	cmd := []string{`C:\pmpwrk.exe`, "serve", "-no-browser"}
	if enabled, err := firstAutostart(dir, sw, cmd); err != nil || enabled {
		t.Fatalf("enabled %v, %v", enabled, err)
	}
	if !markerThere(t, dir) {
		t.Fatal("no marker after a failed default")
	}
	if _, err := firstAutostart(dir, sw, cmd); err != nil {
		t.Fatal(err)
	}
	if len(sw.enabled) != 1 {
		t.Errorf("Enable calls: %d, want 1", len(sw.enabled))
	}
}

func TestAMovedExeIsRewritten(t *testing.T) {
	sw := &fakeSwitch{on: true}
	moved := []string{`C:\Program Files\pmpwrk\pmpwrk.exe`, "serve", "-no-browser"}
	refreshAutostart(sw, moved)
	if len(sw.enabled) != 1 || !slices.Equal(sw.enabled[0], moved) {
		t.Errorf("Enable calls: %v", sw.enabled)
	}
}

func TestRefreshLeavesAnOffSwitchAlone(t *testing.T) {
	sw := &fakeSwitch{}
	refreshAutostart(sw, []string{"/opt/pmpwrk", "serve", "-no-browser"})
	if len(sw.enabled) != 0 || sw.disabled != 0 {
		t.Errorf("Enable %v, Disable %d", sw.enabled, sw.disabled)
	}
}

func TestTheSwitchOptionEnablesAndDisables(t *testing.T) {
	sw := &fakeSwitch{}
	cmd := []string{"/opt/pmpwrk", "serve", "-no-browser"}
	o := autostartOption{sw: sw, command: cmd}
	if err := o.Set(true); err != nil || !o.On() {
		t.Fatalf("Set(true): %v, On %v", err, o.On())
	}
	if !slices.Equal(sw.enabled[0], cmd) {
		t.Errorf("Enable with %v", sw.enabled[0])
	}
	if err := o.Set(false); err != nil || o.On() || sw.disabled != 1 {
		t.Errorf("Set(false): %v, On %v, Disable %d", err, o.On(), sw.disabled)
	}
	sw.onErr = errors.New("cannot ask")
	if o.On() {
		t.Error("an unanswered switch shows as on")
	}
}

// The card posts the whole form on a tray-only change: an unchanged value
// must not touch the entry, and one the system could not report must not
// be removed.
func TestTheSwitchOptionLeavesAnUnchangedOrUnknownEntryAlone(t *testing.T) {
	sw := &fakeSwitch{on: true}
	o := autostartOption{sw: sw, command: []string{"/opt/pmpwrk", "serve", "-no-browser"}}
	if err := o.Set(true); err != nil || len(sw.enabled) != 0 || sw.disabled != 0 {
		t.Errorf("unchanged on: %v, Enable %v, Disable %d", err, sw.enabled, sw.disabled)
	}
	sw.on = false
	if err := o.Set(false); err != nil || len(sw.enabled) != 0 || sw.disabled != 0 {
		t.Errorf("unchanged off: %v, Enable %v, Disable %d", err, sw.enabled, sw.disabled)
	}
	sw.on, sw.onErr = true, errors.New("cannot ask")
	if err := o.Set(false); err != nil || sw.disabled != 0 || !sw.on {
		t.Errorf("unknown: %v, Disable %d", err, sw.disabled)
	}
}

func TestTheFirstDesktopStartWritesTheEntryOnce(t *testing.T) {
	dir := t.TempDir()
	sw := &fakeSwitch{}
	cmd := []string{"/opt/pmpwrk", "serve", "-no-browser"}
	settleAutostart(dir, sw, cmd)
	if len(sw.enabled) != 1 {
		t.Errorf("first start: Enable calls %v, want one", sw.enabled)
	}
	// The next start refreshes the entry, which is on now.
	settleAutostart(dir, sw, cmd)
	if len(sw.enabled) != 2 {
		t.Errorf("second start: Enable calls %v, want two in all", sw.enabled)
	}
}

func TestAFailedDefaultIsStillRefreshedWhenTheSystemReportsOn(t *testing.T) {
	sw := &fakeSwitch{on: true, enableErr: errors.New("launchctl failed")}
	settleAutostart(t.TempDir(), sw, []string{"/opt/pmpwrk", "serve", "-no-browser"})
	if len(sw.enabled) != 2 {
		t.Errorf("Enable calls %v, want default and refresh", sw.enabled)
	}
}

// docs/release-design.md §12.13: no entry and no switch on a Linux desktop.
func TestPmpwrkStartsAtLoginOnlyOnMacOSAndWindows(t *testing.T) {
	for goos, want := range map[string]bool{"darwin": true, "windows": true, "linux": false, "freebsd": false} {
		if got := autostartSupported(goos); got != want {
			t.Errorf("%s: %v, want %v", goos, got, want)
		}
	}
	dir := t.TempDir()
	if sw := startAtLogin("linux", dir, "/usr/local/bin/pmpwrk", false); sw != nil {
		t.Errorf("linux: switch %v, want none", sw)
	}
	if markerThere(t, dir) {
		t.Error("linux: the first-start marker was written")
	}
}

// open -a … --args hands the app only what follows --args; that must reach
// serve, or the login entry starts nothing.
func TestTheBundleLoginEntryStartsServe(t *testing.T) {
	exe := "/Applications/pmpwrk.app/Contents/MacOS/pmpwrk"
	command := autostartCommand(exe, true)
	want := []string{"/usr/bin/open", "-a", "/Applications/pmpwrk.app", "--args", "-no-browser"}
	if !slices.Equal(command, want) {
		t.Fatalf("command %q, want %q", command, want)
	}
	i := slices.Index(command, "--args")
	cmd, args := route(command[i+1:], true)
	if cmd != "serve" || !slices.Equal(args, []string{"-no-browser"}) {
		t.Errorf("routed to %q %q, want serve [-no-browser]", cmd, args)
	}
	if bare := autostartCommand("/usr/local/bin/pmpwrk", false); !slices.Equal(bare, desktop.StartCommand("/usr/local/bin/pmpwrk", "")) {
		t.Errorf("bare command %q", bare)
	}
	if cmd, args := route(autostartCommand(`C:\pmpwrk.exe`, false)[1:], true); cmd != "serve" || !slices.Equal(args, []string{"-no-browser"}) {
		t.Errorf("exe entry routed to %q %q", cmd, args)
	}
}
