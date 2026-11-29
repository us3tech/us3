package handler

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestShortcutScript(t *testing.T) {
	lnk := `C:\Users\Jürgen Müller\Start Menu\turbine.lnk`
	target := `C:\Program Files\turbine\turbine.exe`
	workdir := `C:\Program Files\turbine`
	got := shortcutScript(lnk, target, workdir)
	want := strings.Join([]string{
		"$s = New-Object -ComObject WScript.Shell",
		"$sc = $s.CreateShortcut(" + psQuote(lnk) + ")",
		"$sc.TargetPath = " + psQuote(target),
		"$sc.WorkingDirectory = " + psQuote(workdir),
		"$sc.Save()",
	}, "\n")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A path with a space and an umlaut; the other builders' cases moved to
// internal/shared/desktop with the start-at-login switches.
func TestShortcutScriptQuotesAPathWithSpaces(t *testing.T) {
	winExe := `C:\Users\Jürgen Müller\turbine.exe`
	lnk := `C:\Users\Jürgen Müller\Start Menu\turbine.lnk`
	if script := shortcutScript(lnk, winExe, filepath.Dir(winExe)); !strings.Contains(script, psQuote(winExe)) {
		t.Errorf("shortcutScript: no quoted target in\n%s", script)
	}
}

func TestStartMenuSwitchEnableRunsPowerShell(t *testing.T) {
	f := &fakeRun{}
	lnk := filepath.Join(t.TempDir(), "turbine.lnk")
	s := startMenuSwitch{run: f.run, path: lnk}
	// The Start menu starts the program without arguments, like a double-click.
	cmd := []string{`C:\Program Files\turbine\turbine.exe`, "serve", "-no-browser"}
	if err := s.Enable(cmd); err != nil {
		t.Fatal(err)
	}
	call := f.calls[0]
	if call[0] != "powershell.exe" {
		t.Errorf("program %q, want powershell.exe", call[0])
	}
	if !slices.Equal(call[1:4], []string{"-NoProfile", "-NonInteractive", "-EncodedCommand"}) {
		t.Errorf("args %q", call[1:4])
	}
	script := decodePS(t, call[4])
	if want := shortcutScript(lnk, cmd[0], filepath.Dir(cmd[0])); script != want {
		t.Errorf("script %q, want %q", script, want)
	}
}

func TestStartMenuSwitchOnAndDisable(t *testing.T) {
	lnk := filepath.Join(t.TempDir(), "turbine.lnk")
	f := &fakeRun{}
	s := startMenuSwitch{run: f.run, path: lnk}

	if on, err := s.On(); err != nil || on {
		t.Fatalf("On() = %v, %v before creation", on, err)
	}
	if err := os.WriteFile(lnk, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if on, err := s.On(); err != nil || !on {
		t.Fatalf("On() = %v, %v after creation", on, err)
	}
	if err := s.Disable(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lnk); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("lnk still there: %v", err)
	}
	if err := s.Disable(); err != nil {
		t.Errorf("Disable on a missing lnk: %v", err)
	}
}
