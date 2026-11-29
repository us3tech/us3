package script

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Runs this package's TestReal* on a Windows host (docs/release-design.md
// §8): the job object, PowerShell and the exit code against a real Windows.
func TestRemoteWindowsRunsTheScripts(t *testing.T) {
	host := os.Getenv("US3_WINDOWS_HOST")
	if testing.Short() || host == "" {
		t.Skip("needs a Windows host over SSH; set US3_WINDOWS_HOST")
	}
	exe := filepath.Join(t.TempDir(), "script.test.exe")
	build := exec.Command("go", "test", "-c", "-o", exe, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=windows", "GOARCH=amd64")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go test -c: %v\n%s", err, out)
	}
	if out, err := exec.Command("scp", "-q", exe, host+":us3-script-test.exe").CombinedOutput(); err != nil {
		t.Fatalf("scp: %v\n%s", err, out)
	}
	t.Cleanup(func() { exec.Command("ssh", host, "del us3-script-test.exe").Run() })

	out, err := exec.Command("ssh", host, "set US3_WINDOWS_REAL=1&& us3-script-test.exe -test.run Real -test.v").CombinedOutput()
	t.Logf("on %s:\n%s", host, out)
	if err != nil {
		t.Fatalf("script tests on %s: %v", host, err)
	}
	for _, want := range []string{
		"--- PASS: TestRealTimeoutEndsTheChildren",
		"--- PASS: TestRealPowerShellScriptSeesTheEnvironment",
		"--- PASS: TestRealExitCodeIsTheError",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("no %q", want)
		}
	}
	if !strings.Contains(string(out), "\nPASS") {
		t.Error("the run did not end in PASS")
	}
}
