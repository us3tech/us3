//go:build windows

package handler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// These run on Windows itself, against the real registry and a real .lnk,
// under a scheme and names of their own — never nzblnk: or the Start
// menu's turbine.lnk. The Run value's counterpart is in
// internal/shared/desktop. cmd/turbine's
// TestTheSystemSwitchesOnARealWindows copies them to a Windows host.
func realWindows(t *testing.T) {
	t.Helper()
	if testing.Short() || os.Getenv("US3_WINDOWS_REAL") != "1" {
		t.Skip("changes the registry; set US3_WINDOWS_REAL=1 on a Windows machine")
	}
}

func TestRealWindowsClaimsAndReleasesAScheme(t *testing.T) {
	realWindows(t)
	const scheme = "us3wintest"
	key := `HKCU\Software\Classes\` + scheme
	w := win{run: execRun, start: execStart}
	if cur, _ := w.Current(scheme); cur != "" {
		t.Fatalf("%s: already opens with %q; remove %s first", scheme, cur, key)
	}
	before, _ := w.Current(Scheme)
	t.Cleanup(func() {
		execRun("reg", "delete", key, "/f")
		if after, _ := w.Current(Scheme); after != before {
			t.Errorf("%s: handler changed from %q to %q", Scheme, before, after)
		}
	})

	exe := `C:\Program Files\us3 test\turbine.exe`
	if err := w.Claim(scheme, []string{exe, "open"}); err != nil {
		t.Fatal(err)
	}
	cur, err := w.Current(scheme)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"` + exe + `" "open" "%1"`; cur != want {
		t.Errorf("%s opens with %q, want %q", scheme, cur, want)
	}
	if !w.Own(cur) {
		t.Errorf("%q is not taken for turbine", cur)
	}

	if err := w.Release(scheme, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := execRun("reg", "query", key); err == nil {
		t.Errorf("%s is still there after Release", key)
	}
	if cur, _ := w.Current(scheme); cur != "" {
		t.Errorf("after Release %s opens with %q", scheme, cur)
	}
}

func TestRealWindowsShortcutComesAndGoes(t *testing.T) {
	realWindows(t)
	s := startMenuSwitch{run: execRun, path: filepath.Join(t.TempDir(), "turbine-us3test.lnk")}
	t.Cleanup(func() { s.Disable() })
	target, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Enable([]string{target}); err != nil {
		t.Fatal(err)
	}
	if on, err := s.On(); err != nil || !on {
		t.Fatalf("On after Enable: %v, %v", on, err)
	}
	read := "$s = New-Object -ComObject WScript.Shell\n" +
		"$sc = $s.CreateShortcut(" + psQuote(s.path) + ")\n" +
		"[Console]::OutputEncoding = [Text.Encoding]::UTF8\n" +
		"$sc.TargetPath"
	out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encodePS(read)).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); !strings.EqualFold(got, target) {
		t.Errorf("the .lnk points at %q, want %q", got, target)
	}

	if err := s.Disable(); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.On(); on {
		t.Error("On after Disable")
	}
}
