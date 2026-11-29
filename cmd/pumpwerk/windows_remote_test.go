package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// docs/release-design.md §3.2: an SSH start is session 0, so pmpwrk.exe
// without arguments must print its usage (exit 2) instead of serving.
func TestAWindowsSSHStartIsNoDesktopSession(t *testing.T) {
	host := os.Getenv("US3_WINDOWS_HOST")
	if testing.Short() || host == "" {
		t.Skip("needs a Windows host over SSH; set US3_WINDOWS_HOST")
	}
	exe := filepath.Join(t.TempDir(), "pmpwrk.exe")
	build := exec.Command("go", "build", "-o", exe, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=windows", "GOARCH=amd64")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	if out, err := exec.Command("scp", "-q", exe, host+":us3-pmpwrk-test.exe").CombinedOutput(); err != nil {
		t.Fatalf("scp: %v\n%s", err, out)
	}
	t.Cleanup(func() { exec.Command("ssh", host, "del us3-pmpwrk-test.exe").Run() })

	out, _ := exec.Command("ssh", host, `cmd /v:on /c "us3-pmpwrk-test.exe 2>&1 & echo exit=!ERRORLEVEL!"`).CombinedOutput()
	if !strings.Contains(string(out), "pmpwrk serve") || !strings.Contains(string(out), "exit=2") {
		t.Errorf("no arguments: %q, want the usage and exit=2", out)
	}
}
