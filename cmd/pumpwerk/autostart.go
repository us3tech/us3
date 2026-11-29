package main

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/us3tech/us3/internal/pumpwerk/web"
	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/desktop"
)

// firstAutostart turns start at login on once, at the first desktop start
// (docs/release-design.md §3.4, §11.2). The marker is written even when
// Enable fails, so a broken entry is not tried again at every start; after
// it, only the settings page changes the entry. It reports whether it
// wrote the entry, which then needs no refresh.
func firstAutostart(dir string, sw desktop.Switch, command []string) (bool, error) {
	marker := filepath.Join(dir, "autostart")
	if _, err := os.Stat(marker); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	enabled := true
	if err := sw.Enable(command); err != nil {
		slog.Warn("autostart_default_failed", "err", err)
		enabled = false
	}
	return enabled, appfile.WriteAtomic(marker, nil)
}

// refreshAutostart rewrites an entry that is on with the current path, so a
// moved exe still starts at login (docs/desktop-design.md §4.3). Nothing
// reads an error at start; it goes to the log.
func refreshAutostart(sw desktop.Switch, command []string) {
	if on, err := sw.On(); err != nil || !on {
		return
	}
	if err := sw.Enable(command); err != nil {
		slog.Warn("refresh_failed", "what", "autostart", "err", err)
	}
}

// autostartOption is the switch as web.Options.Autostart.
type autostartOption struct {
	sw      desktop.Switch
	command []string
}

// On shows a switch the system cannot be asked about as off.
func (o autostartOption) On() bool {
	on, err := o.sw.On()
	return err == nil && on
}

// Set leaves an entry alone that already is as asked, and never removes
// one the system could not report: the card posts every switch with each
// save, and an unanswered On shows as off (docs/desktop-design.md §4).
func (o autostartOption) Set(on bool) error {
	cur, err := o.sw.On()
	if (err == nil && cur == on) || (err != nil && !on) {
		return nil
	}
	if on {
		return o.sw.Enable(o.command)
	}
	return o.sw.Disable()
}

// autostartCommand is what the login entry runs. A bundle is started
// through open -a, which hands pmpwrk only "-no-browser" — main routes a
// leading flag to serve in a desktop session.
func autostartCommand(exe string, bundled bool) []string {
	bundle := ""
	if bundled {
		bundle = desktop.BundleOf(exe)
	}
	return desktop.StartCommand(exe, bundle)
}

// autostartSupported: pmpwrk starts at login only on macOS and Windows
// (docs/release-design.md §3.4, §12.13); a Linux desktop is not a goal.
func autostartSupported(goos string) bool {
	return goos == "darwin" || goos == "windows"
}

// startAtLogin sets the default and rewrites a moved entry, and returns the
// switch for the settings page — nil where pmpwrk has none.
func startAtLogin(goos, dir, exe string, bundled bool) web.Autostart {
	if !autostartSupported(goos) {
		return nil
	}
	sw, err := desktop.Autostart("pmpwrk", "us3.pmpwrk")
	if err != nil {
		if !errors.Is(err, desktop.ErrUnsupported) {
			slog.Warn("native_autostart_failed", "err", err)
		}
		return nil
	}
	command := autostartCommand(exe, bundled)
	settleAutostart(dir, sw, command)
	return autostartOption{sw: sw, command: command}
}

// settleAutostart runs the first-start default, and the refresh only when the
// default did not just write the entry.
func settleAutostart(dir string, sw desktop.Switch, command []string) {
	enabled, err := firstAutostart(dir, sw, command)
	if err != nil {
		slog.Warn("autostart_marker_failed", "err", err)
	}
	if !enabled {
		refreshAutostart(sw, command)
	}
}
