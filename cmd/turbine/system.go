package main

import (
	"errors"
	"log/slog"
	"runtime"
	"strings"
	"sync"

	"github.com/us3tech/us3/internal/shared/desktop"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/handler"
	"github.com/us3tech/us3/internal/turbine/web"
)

// system implements web.System over handler (docs/desktop-design.md §4).
// Every field is read-only after construction except stuck, which SetLinks
// and State share under mu.
type system struct {
	links     handler.System // nil: no desktop
	autostart handler.Switch // nil: none
	startMenu handler.Switch // nil: none
	self      string         // the running binary
	bundle    string         // its .app on macOS, else empty
	lang      string         // the language a clicked link's notice comes in
	libPath   string         // the library serve uses; the handler passes it to turbine open
	prevPath  string

	mu    sync.Mutex
	stuck bool // Unregister hit ErrNoPredecessor, so turbine stays the handler
}

// newSystem looks up this machine's real handler and switches; it is the
// only place in this package that calls handler.Native, its siblings and
// desktop.Autostart, so system_test.go never touches the real system
// (docs/desktop-design.md §6: against the real thing is opt-in, never the
// default `go test`) — its tests build *system by hand with doubles
// instead.
func newSystem(self, bundle, lang, libPath, prevPath string) *system {
	s := &system{self: self, bundle: bundle, lang: lang, libPath: libPath, prevPath: prevPath}
	// xdg-mime answers over SSH too; without a session a link has nobody
	// to click it (docs/desktop-design.md §4).
	if runtime.GOOS != "linux" || handler.DesktopSession() {
		if links, err := handler.Native(); err == nil {
			s.links = links
		} else if !errors.Is(err, handler.ErrUnsupported) {
			slog.Warn("handler_native_failed", "err", err)
		}
	}
	if sw, err := desktop.Autostart("turbine", "us3.turbine"); err == nil {
		s.autostart = sw
	} else if !errors.Is(err, desktop.ErrUnsupported) {
		slog.Warn("native_autostart_failed", "err", err)
	}
	if sw, err := handler.NativeStartMenu(); err == nil {
		s.startMenu = sw
	} else if !errors.Is(err, handler.ErrUnsupported) {
		slog.Warn("native_start_menu_failed", "err", err)
	}
	return s
}

// option is s as web.Options.System, or nil when this machine offers none
// of the switches: then the settings page shows none and the library page
// no hint (docs/desktop-design.md §4). Asked once at start — whether the
// tools are there does not change while turbine runs.
func (s *system) option() web.System {
	if st := s.State(s.lang); st.CanLinks || st.CanAutostart || st.CanStartMenu {
		return s
	}
	return nil
}

// startCommand is what a start at login runs (docs/desktop-design.md §4.2).
var startCommand = desktop.StartCommand

func (s *system) State(lang string) web.SystemState {
	var st web.SystemState
	if s.links != nil {
		cur, err := s.links.Current(handler.Scheme)
		// Any other error is a desktop that could not be asked this once.
		st.CanLinks = !errors.Is(err, handler.ErrUnsupported)
		if err == nil {
			st.Links = s.links.Own(cur)
		}
		s.mu.Lock()
		stuck := s.stuck
		s.mu.Unlock()
		if st.Links && stuck {
			st.Note = noPredecessorMessage(lang)
		}
	}
	if s.autostart != nil {
		st.CanAutostart = true
		if on, err := s.autostart.On(); err == nil {
			st.Autostart = on
		}
	}
	if s.startMenu != nil {
		st.CanStartMenu = true
		if on, err := s.startMenu.On(); err == nil {
			st.StartMenu = on
		}
	}
	return st
}

func noPredecessorMessage(lang string) string {
	return i18n.TIn(lang, "There is no earlier handler to give nzblnk: links back to, so turbine stays the handler.")
}

func (s *system) setStuck(stuck bool) {
	s.mu.Lock()
	s.stuck = stuck
	s.mu.Unlock()
}

func (s *system) SetLinks(on bool, lang string) error {
	if s.links == nil {
		return noDesktopMessage(lang, s.libPath, s.prevPath)
	}
	if on {
		command, err := handlerCommand(s.self, s.lang, runtime.GOOS, s.libPath)
		if err != nil {
			return s.linksFailed(lang, err)
		}
		if _, err := handler.Register(s.links, handler.Scheme, command, s.prevPath, lang); err != nil {
			return s.linksFailed(lang, err)
		}
		s.setStuck(false)
		return nil
	}
	err := handler.Unregister(s.links, handler.Scheme, s.prevPath)
	if errors.Is(err, handler.ErrNoPredecessor) {
		s.setStuck(true)
		return errors.New(noPredecessorMessage(lang))
	}
	if err != nil {
		return s.linksFailed(lang, err)
	}
	s.setStuck(false)
	return nil
}

// linksFailed is what a viewer sees for a failure of handlerCommand or
// handler.Register/Unregister other than ErrNoPredecessor: linksMessage's
// own sentence where it has one, else the raw error from osascript,
// lsregister, xdg-mime or the filesystem wrapped by changeFailed.
func (s *system) linksFailed(lang string, err error) error {
	if msg, ok := linksMessage(lang, s.libPath, s.prevPath, err); ok {
		return msg
	}
	return changeFailed(lang, err)
}

// changeFailed wraps a raw error from a Switch or handler.System call in
// one whole, translated sentence. Neither desktop.Run (reg.exe,
// powershell.exe) nor the switches' file writes go through i18n — they are
// OS/runner errors, not user-facing messages — so passing one straight to
// the settings page would show raw English under a German UI.
func changeFailed(lang string, err error) error {
	return errors.New(i18n.TfIn(lang, "This could not be changed: %v.", strings.TrimSuffix(err.Error(), ".")))
}

func (s *system) SetAutostart(on bool, lang string) error {
	var err error
	if on {
		err = s.autostart.Enable(startCommand(s.self, s.bundle))
	} else {
		err = s.autostart.Disable()
	}
	if err != nil {
		return changeFailed(lang, err)
	}
	return nil
}

func (s *system) SetStartMenu(on bool, lang string) error {
	var err error
	if on {
		err = s.startMenu.Enable([]string{s.self})
	} else {
		err = s.startMenu.Disable()
	}
	if err != nil {
		return changeFailed(lang, err)
	}
	return nil
}

// refresh rewrites every entry that is on with the current path
// (docs/desktop-design.md §4.3). It never returns an error: called from a
// desktop start, nothing reads one, so a failure only goes to the log —
// paths and command lines are fine there, a link is not (Spec §9.1: a link
// can carry a capability token).
func (s *system) refresh() {
	if s.autostart != nil {
		if on, err := s.autostart.On(); err == nil && on {
			if err := s.autostart.Enable(startCommand(s.self, s.bundle)); err != nil {
				slog.Warn("refresh_failed", "what", "autostart", "err", err)
			}
		}
	}
	if s.startMenu != nil {
		if on, err := s.startMenu.On(); err == nil && on {
			if err := s.startMenu.Enable([]string{s.self}); err != nil {
				slog.Warn("refresh_failed", "what", "start_menu", "err", err)
			}
		}
	}
	// In a bundle, LaunchServices resolves the bundle ID to wherever the
	// .app now sits on its own; only the unbundled command line, sitting in
	// LaunchServices' database as a literal path, needs rewriting.
	if s.links != nil && s.bundle == "" {
		cur, err := s.links.Current(handler.Scheme)
		if errors.Is(err, handler.ErrUnsupported) {
			return
		}
		if err != nil {
			slog.Warn("refresh_failed", "what", "links", "err", err)
			return
		}
		if !s.links.Own(cur) {
			return
		}
		command, err := handlerCommand(s.self, s.lang, runtime.GOOS, s.libPath)
		if err != nil {
			slog.Warn("refresh_failed", "what", "links", "err", err)
			return
		}
		if err := s.links.Claim(handler.Scheme, command); err != nil {
			slog.Warn("refresh_failed", "what", "links", "err", err)
		}
	}
}
