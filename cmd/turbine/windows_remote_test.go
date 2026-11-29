package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// docs/desktop-design.md §2.4: the detached manifest must leave the CLI
// whole — output, and the exit code of a usage error.
func TestTheWindowsCLISurvivesTheManifest(t *testing.T) {
	host := os.Getenv("US3_WINDOWS_HOST")
	if testing.Short() || host == "" {
		t.Skip("needs a Windows host over SSH; set US3_WINDOWS_HOST")
	}
	exe := filepath.Join(t.TempDir(), "turbine.exe")
	build := exec.Command("go", "build", "-o", exe, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=windows", "GOARCH=amd64")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	if out, err := exec.Command("scp", "-q", exe, host+":us3-desktop-test.exe").CombinedOutput(); err != nil {
		t.Fatalf("scp: %v\n%s", err, out)
	}
	t.Cleanup(func() { exec.Command("ssh", host, "del us3-desktop-test.exe").Run() })

	out, err := exec.Command("ssh", host, "us3-desktop-test.exe help").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "turbine") {
		t.Errorf("help: %v, output %q", err, out)
	}
	out, _ = exec.Command("ssh", host, `cmd /v:on /c "us3-desktop-test.exe open >nul 2>&1 & echo exit=!ERRORLEVEL!"`).CombinedOutput()
	if !strings.Contains(string(out), "exit=2") {
		t.Errorf("open without a link: %q, want exit=2 (usage)", out)
	}
}

// Runs internal/turbine/handler's and internal/shared/desktop's
// TestRealWindows* on the Windows host: the scheme, the Run value and the
// Start menu entry against the real registry and WScript.Shell, under names
// of their own (docs/desktop-design.md §4).
func TestTheSystemSwitchesOnARealWindows(t *testing.T) {
	host := os.Getenv("US3_WINDOWS_HOST")
	if testing.Short() || host == "" {
		t.Skip("needs a Windows host over SSH; set US3_WINDOWS_HOST")
	}
	for _, pkg := range []struct {
		name, dir string
		want      []string
	}{
		{"handler", "../../internal/turbine/handler", []string{
			"--- PASS: TestRealWindowsClaimsAndReleasesAScheme",
			"--- PASS: TestRealWindowsShortcutComesAndGoes",
		}},
		{"desktop", "../../internal/shared/desktop", []string{
			"--- PASS: TestRealWindowsRunValueComesAndGoes",
			"--- PASS: TestRealWindowsAUMIDRegisters",
		}},
	} {
		t.Run(pkg.name, func(t *testing.T) {
			exe := filepath.Join(t.TempDir(), pkg.name+".test.exe")
			build := exec.Command("go", "test", "-c", "-o", exe, pkg.dir)
			build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=windows", "GOARCH=amd64")
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("go test -c: %v\n%s", err, out)
			}
			remote := "us3-" + pkg.name + "-test.exe"
			if out, err := exec.Command("scp", "-q", exe, host+":"+remote).CombinedOutput(); err != nil {
				t.Fatalf("scp: %v\n%s", err, out)
			}
			t.Cleanup(func() { exec.Command("ssh", host, "del "+remote).Run() })

			out, err := exec.Command("ssh", host, "set US3_WINDOWS_REAL=1&& "+remote+" -test.run Real -test.v").CombinedOutput()
			t.Logf("on %s:\n%s", host, out)
			if err != nil {
				t.Fatalf("%s tests on %s: %v", pkg.name, host, err)
			}
			for _, want := range pkg.want {
				if !strings.Contains(string(out), want) {
					t.Errorf("no %q", want)
				}
			}
			if !strings.Contains(string(out), "\nPASS") {
				t.Error("the run did not end in PASS")
			}
		})
	}
}
