package script

import (
	"bytes"
	"context"
	"encoding/csv"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"

	// Smart App Control on the test host blocks this package's test binary
	// as it is, small and creating job objects; pmpwrk.exe itself passes.
	// The weight of net/http gets the test binary past the same verdict.
	_ "net/http"
)

// These run on Windows itself; TestRemoteWindowsRunsTheScripts copies them
// to a Windows host. Every script sits in a folder with a space in its name.
func realWindows(t *testing.T) string {
	t.Helper()
	if testing.Short() || os.Getenv("US3_WINDOWS_REAL") != "1" {
		t.Skip("starts real processes; set US3_WINDOWS_REAL=1 on a Windows machine")
	}
	i18n.SetLang("en")
	t.Cleanup(func() { i18n.SetLang("") })
	dir := filepath.Join(t.TempDir(), "Max Muster", "hooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeScript(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// pings lists the PIDs of every running PING.EXE.
func pings(t *testing.T) map[string]bool {
	t.Helper()
	out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq PING.EXE", "/FO", "CSV", "/NH").Output()
	if err != nil {
		t.Fatalf("tasklist: %v", err)
	}
	pids := map[string]bool{}
	rows, _ := csv.NewReader(bytes.NewReader(out)).ReadAll()
	for _, r := range rows {
		if len(r) > 1 && strings.EqualFold(r[0], "PING.EXE") {
			pids[r[1]] = true
		}
	}
	return pids
}

// The script's child holds the output pipe open; only the job ends it.
func TestRealTimeoutEndsTheChildren(t *testing.T) {
	dir := realWindows(t)
	s := writeScript(t, dir, "post hook.bat", "@echo off\r\nping -n 600 127.0.0.1\r\n")
	before := pings(t)

	var logged bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logged, nil))
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- Run(context.Background(), s, Env{Event: "post"}, 2*time.Second, log) }()

	ours := map[string]bool{}
	var err error
watch:
	for {
		select {
		case err = <-done:
			break watch
		case <-time.After(100 * time.Millisecond):
			for pid := range pings(t) {
				if !before[pid] {
					ours[pid] = true
				}
			}
		}
	}
	took := time.Since(start)
	t.Logf("Run returned after %s, ping PIDs seen: %v", took, ours)

	if err == nil || !strings.Contains(err.Error(), "ran longer than") {
		t.Errorf("err = %v, want the timeout error", err)
	}
	// Past the timeout plus WaitDelay, Run gave up on the pipe instead of
	// the job ending its holder.
	if took > 2*time.Second+5*time.Second {
		t.Errorf("Run took %s", took)
	}
	if len(ours) == 0 {
		t.Fatalf("the script's ping was never seen running; log:\n%s", logged.String())
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		var alive []string
		for pid := range pings(t) {
			if ours[pid] {
				alive = append(alive, pid)
			}
		}
		if len(alive) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ping still running after the timeout: PIDs %v", alive)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestRealPowerShellScriptSeesTheEnvironment(t *testing.T) {
	dir := realWindows(t)
	t.Setenv("US3_ACCESS", "user:secret")
	t.Setenv("second_creds", "user:second")
	s := writeScript(t, dir, "pre.ps1", "Write-Output $env:US3_EVENT\r\nWrite-Output \"access=$env:US3_ACCESS.\"\r\nWrite-Output \"second=$env:SECOND_CREDS.\"\r\n")

	var logged bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logged, nil))
	if err := Run(context.Background(), s, Env{Event: "pre"}, 60*time.Second, log, "SECOND_CREDS"); err != nil {
		t.Fatalf("Run: %v\nlog:\n%s", err, logged.String())
	}
	for _, want := range []string{"output=pre\n", `output="access=."`, `output="second=."`} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("no %q in the log:\n%s", want, logged.String())
		}
	}
}

func TestRealExitCodeIsTheError(t *testing.T) {
	dir := realWindows(t)
	s := writeScript(t, dir, "veto.cmd", "@echo off\r\nexit /b 3\r\n")
	err := Run(context.Background(), s, Env{Event: "pre"}, 30*time.Second, quiet())
	if err == nil || !strings.Contains(err.Error(), "ended with code 3") {
		t.Errorf("err = %v, want \"ended with code 3\"", err)
	}
}
