package desktop

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/us3tech/us3/internal/shared/appfile"
)

// Force: -no-tray wins over -tray, the safer of the two.
func Force(on, off bool) string {
	switch {
	case off:
		return "off"
	case on:
		return "on"
	}
	return ""
}

// StartLog sends slog to dir/name as well (docs/desktop-design.md §3.5).
// Empty when the file cannot be opened: then there is no log and no link
// to it, but the service starts.
func StartLog(dir, name string) string {
	path := filepath.Join(dir, name)
	f, err := OpenLog(path)
	if err != nil {
		slog.Warn("log_unwritable", "err", err)
		return ""
	}
	// f first: io.MultiWriter stops at the first error, and stderr is
	// exactly what a detached start has none of (no console on Windows, a
	// closed one on Unix) — the file must not go dark along with it.
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(f, lenient{os.Stderr}), nil)))
	return path
}

// lenient swallows a writer's errors so it never breaks a MultiWriter for
// the writers after it.
type lenient struct{ w io.Writer }

func (l lenient) Write(p []byte) (int, error) {
	l.w.Write(p)
	return len(p), nil
}

// FatalAlert is cli.Alert in desktop mode. The log comes first: where no
// dialog can be shown (DSM, headless) it is the only place the message
// reaches (docs/desktop-design.md §3.4).
func FatalAlert(title string, alert func(title, msg string) error) func(string) {
	return func(msg string) {
		slog.Error("fatal", "err", msg)
		if err := alert(title, msg); err != nil {
			slog.Warn("dialog_failed", "err", err)
		}
	}
}

// OnSignals shuts down on the first signal. A second one exits at once: a
// shutdown can hang on a mount that will not let go, and Ctrl-C must still
// work then. The instance file goes first, or the next start would find it
// pointing at nothing (final review finding 9).
func OnSignals(sig <-chan os.Signal, stop func(), instance string, exit func(int)) {
	<-sig
	stop()
	<-sig
	appfile.RemoveInstance(instance)
	exit(1)
}
