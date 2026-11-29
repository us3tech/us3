package desktop

import (
	"log/slog"
	"runtime"
)

// Shell is the start of a desktop app around its HTTP server
// (docs/desktop-design.md §3.1, §3.2): app events on macOS, then the tray,
// then the server on another goroutine while the tray's loop holds the
// main thread.
type Shell struct {
	tray      *Tray
	bundled   bool
	loop      bool
	noBrowser bool
}

// Start is what the app hands Open.
type Start struct {
	Icon       Icon
	Mode       Mode
	Bundled    bool   // runs from a macOS .app bundle
	URL        string // what the menu, a reopen and a plain launch open
	NoBrowser  bool
	Show       func(url string)
	Open, Quit string // menu labels, translated by the caller
	OnQuit     func()
	// Status, Toggle and OnToggle add the status line and the toggle to
	// the menu; an empty Status leaves the menu at Open and Quit.
	Status, Toggle string
	OnToggle       func()
	// Link takes a clicked link on macOS; it carries a token, never log
	// it. nil registers no link handler.
	Link func(raw string)
	// Click opens the page of a clicked notification on macOS; nil means
	// Show.
	Click func(url string)
}

// Open must come after the listener is up — a link can arrive at once —
// and before the app's server is built, which takes ShowTray. App events
// come first: systray finishes the launch, and an event without a handler
// is lost (§3.2).
func Open(s Start) *Shell {
	sh := &Shell{bundled: s.Bundled, loop: s.Mode.Loop(), noBrowser: s.NoBrowser}
	if sh.loop && sh.bundled {
		click := s.Click
		if click == nil {
			click = s.Show
		}
		err := Listen(Events{
			Launched: func(isDefault bool) {
				slog.Info("launched", "default", isDefault)
				if isDefault && !s.NoBrowser {
					s.Show(s.URL)
				}
			},
			Reopened: func() { slog.Info("reopened"); s.Show(s.URL) },
			Link:     s.Link,
			Click:    click,
		})
		if err != nil {
			// No delegate will report the launch: open the browser at
			// once, as outside a bundle.
			slog.Warn("app_events_failed", "err", err)
			sh.bundled = false
		}
	}
	if sh.loop {
		sh.tray = NewTray(s.Icon, Menu{
			Open: s.Open, Quit: s.Quit,
			OnOpen: func() { s.Show(s.URL) }, OnQuit: s.OnQuit,
			Status: s.Status, Toggle: s.Toggle, OnToggle: s.OnToggle,
		}, s.Mode.Visible)
	}
	return sh
}

func (sh *Shell) Tray() *Tray { return sh.tray }

// ShowTray is nil without a tray: the settings page hides the switch then,
// since it would change nothing in this run.
func (sh *Shell) ShowTray() func(bool) {
	if sh.tray == nil {
		return nil
	}
	return sh.tray.SetVisible
}

func (sh *Shell) BrowserAtStart() bool {
	return BrowserAtStart(runtime.GOOS, sh.bundled, sh.loop, sh.noBrowser)
}

// Run serves until serve returns. With a tray, the tray's loop takes the
// calling thread — the main thread on macOS (§2.2) — and Remove ends it
// once the server is done. The calling program must therefore lock the main
// thread in an init function (cmd/turbine: runtime.LockOSThread).
func (sh *Shell) Run(serve func() error) error {
	if sh.tray == nil {
		return serve()
	}
	done := make(chan error, 1)
	go func() { done <- serve(); sh.tray.Remove() }()
	if err := sh.tray.Run(); err != nil {
		slog.Warn("tray_failed", "err", err)
	}
	return <-done
}
