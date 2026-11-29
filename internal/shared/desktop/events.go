package desktop

import (
	"errors"
	"strings"
)

// ErrUnsupported: this system has no such thing — Listen outside macOS,
// Autostart without a desktop to start with.
var ErrUnsupported = errors.New("not supported on this system")

// Events are what macOS tells a running app (docs/desktop-design.md §3.2).
// Each runs on a goroutine of its own, never on the main thread, which
// belongs to AppKit.
type Events struct {
	// Launched: the launch is done. defaultLaunch is false when a link
	// started the app.
	Launched func(defaultLaunch bool)
	// Reopened: a double click on the app while it runs.
	Reopened func()
	// Link: a clicked link. It carries a token — never log it. nil
	// registers no link handler.
	Link func(string)
	// Click: a click on a notification that carries a page. nil sets no
	// notification delegate and leaves notifications to osascript
	// (docs/notifications-design.md §4.4).
	Click func(url string)
}

// Bundled reports whether exe runs from inside an .app bundle.
func Bundled(exe string) bool { return strings.Contains(exe, ".app/Contents/MacOS/") }

// BundleOf is the .app exe runs from, empty outside one.
func BundleOf(exe string) string {
	i := strings.Index(exe, ".app/Contents/MacOS/")
	if i < 0 {
		return ""
	}
	return exe[:i+len(".app")]
}

// BrowserAtStart: a bundle with its loop waits for Launched, which knows
// whether a link started it (§3.2). Everything else opens at once.
func BrowserAtStart(goos string, bundled, loop, noBrowser bool) bool {
	if noBrowser {
		return false
	}
	return !(goos == "darwin" && bundled && loop)
}
