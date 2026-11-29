package desktop

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/appfile"
)

func TestForceFromTheFlags(t *testing.T) {
	for _, c := range []struct {
		on, off bool
		want    string
	}{{false, false, ""}, {true, false, "on"}, {false, true, "off"}, {true, true, "off"}} {
		if got := Force(c.on, c.off); got != c.want {
			t.Errorf("Force(%v, %v) = %q, want %q", c.on, c.off, got, c.want)
		}
	}
}

func TestStartLogSendsSlogToTheFile(t *testing.T) {
	defer slog.SetDefault(slog.Default())
	dir := t.TempDir()
	path := StartLog(dir, "turbine.log")
	if path != filepath.Join(dir, "turbine.log") {
		t.Fatalf("StartLog = %q", path)
	}
	slog.Warn("tray_failed", "err", "none")
	got, _ := os.ReadFile(path)
	if !strings.Contains(string(got), "tray_failed") {
		t.Errorf("log %q, want the slog event", got)
	}
}

// No log is no reason not to start.
func TestAnUnwritableLogDoesNotStopTheStart(t *testing.T) {
	defer slog.SetDefault(slog.Default())
	if got := StartLog(filepath.Join(t.TempDir(), "missing", "dir"), "turbine.log"); got != "" {
		t.Errorf("StartLog in a missing directory = %q, want empty", got)
	}
}

// A broken stderr — no console after FreeConsole on Windows, a closed one
// on Unix — must not take turbine.log down with it (review finding 1).
func TestStartLogSurvivesABrokenStderr(t *testing.T) {
	defer slog.SetDefault(slog.Default())
	realStderr := os.Stderr
	defer func() { os.Stderr = realStderr }()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close() // the write end now errors on every Write
	os.Stderr = w
	defer w.Close()

	dir := t.TempDir()
	path := StartLog(dir, "turbine.log")
	slog.Warn("tray_failed", "err", "none")

	got, _ := os.ReadFile(path)
	if !strings.Contains(string(got), "tray_failed") {
		t.Errorf("log %q, want the slog event despite a broken stderr", got)
	}
}

// Without a dialog (DSM, headless) the fatal message must still reach the
// log (docs/desktop-design.md §3.4, final review finding I3).
func TestAFatalMessageIsLoggedWhenNoDialogShows(t *testing.T) {
	defer slog.SetDefault(slog.Default())
	var buf strings.Builder
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	FatalAlert("turbine", func(title, msg string) error { return errors.New("no display") })("Port 8765 is taken")
	log := buf.String()
	for _, want := range []string{"msg=fatal", "Port 8765 is taken", "msg=dialog_failed"} {
		if !strings.Contains(log, want) {
			t.Errorf("log %q, want %q", log, want)
		}
	}
}

// Final review finding 9: a shutdown that hangs — a mount that will not
// let go — must still yield to a second Ctrl-C, and leave no instance file
// pointing at a turbine that is gone.
func TestASecondSignalExitsAtOnce(t *testing.T) {
	instance := filepath.Join(t.TempDir(), "instance")
	appfile.WriteInstance(instance, "http://127.0.0.1:8765/")
	sig := make(chan os.Signal)
	stopped := make(chan struct{})
	exited := make(chan int, 1)
	go OnSignals(sig, func() { close(stopped) }, instance, func(code int) { exited <- code })

	sig <- os.Interrupt
	<-stopped
	select {
	case <-exited:
		t.Fatal("the first signal exited instead of shutting down")
	case <-time.After(50 * time.Millisecond):
	}
	select {
	case sig <- os.Interrupt:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody listens for a second signal")
	}
	select {
	case code := <-exited:
		if code == 0 {
			t.Error("a forced exit reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second signal did not exit")
	}
	if _, err := os.Stat(instance); err == nil {
		t.Error("the instance file outlived the forced exit")
	}
}
