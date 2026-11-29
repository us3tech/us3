// Package desktop is the shell of a tool started without a terminal:
// the tray, dialogs, the log file, on macOS the app delegate and the
// link handler, and the start around the HTTP server
// (docs/desktop-design.md, docs/shared-webui-design.md §2). It is the
// only package that imports systray and goffi.
package desktop

// Mode is how serve runs (docs/desktop-design.md §2.1).
type Mode struct {
	Detached bool // no terminal: log file, dialogs
	Visible  bool // the tray icon shows
}

// Loop reports whether the tray's event loop runs. Without a terminal it
// runs even with the icon hidden: on macOS links and the reopen arrive
// only through it (§3.2).
func (m Mode) Loop() bool { return m.Detached || m.Visible }

// Decide: force is "" without a flag, "on" for -tray, "off" for -no-tray.
func Decide(detached, setting bool, force string) Mode {
	m := Mode{Detached: detached, Visible: detached && setting}
	switch force {
	case "on":
		m.Visible = true
	case "off":
		m.Visible = false
	}
	return m
}
