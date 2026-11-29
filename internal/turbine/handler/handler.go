// Package handler claims the nzblnk: scheme for turbine and shows the
// notification after a click, per system (docs/webdav-design.md §7).
//
// The three implementations carry no build constraint, so their tests run
// on every machine; only Native picks one per GOOS.
package handler

import (
	"errors"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// Scheme is what turbine claims. Tests use one of their own, so a test run
// never touches the handler a user relies on.
const Scheme = "nzblnk"

// ErrUnsupported: no desktop to register with — DSM, a server, an SSH
// session. English on purpose: a package variable would fix the language
// at start-up, so cmd/turbine turns it into a message.
var ErrUnsupported = errors.New("no desktop to register a link handler with")

// ErrNoPredecessor: LaunchServices has no way to clear a default handler,
// only replace it, so releasing an app bundle's claim with no remembered
// predecessor leaves the bundle registered (docs/desktop-design.md §4.1).
// English on purpose, like ErrUnsupported.
var ErrNoPredecessor = errors.New("no previous handler to restore, and this system cannot clear the default")

// sentence marks an error whose text is already a whole, translated
// sentence for a viewer — Register's own two rejections below — so a
// caller knows to show it as is instead of wrapping it in one of its own.
// ErrUnsupported, ErrNoPredecessor and RefusedError need no such marker: a
// caller tells them apart with errors.Is or errors.As and words them itself.
type sentence struct{ error }

func asSentence(msg string) error { return sentence{errors.New(msg)} }

// IsSentence reports whether err already carries a whole, translated
// message meant for a viewer.
func IsSentence(err error) bool {
	var s sentence
	return errors.As(err, &s)
}

// System is one desktop's way of handling URL schemes.
type System interface {
	// Current names the handler the scheme opens with now: a bundle ID, a
	// command line or a .desktop file ID. Empty when there is none.
	Current(scheme string) (string, error)
	// Claim makes command the handler; the link comes after its last
	// arguments.
	Claim(scheme string, command []string) error
	// Forward hands a link to a handler Current named before.
	Forward(previous, link string) error
	Notify(title, message string) error
	// Own reports whether a name from Current is turbine itself.
	Own(name string) bool
	// Release hands scheme back to previous, or only withdraws turbine's
	// own registration when previous is empty (docs/desktop-design.md §4).
	Release(scheme, previous string) error
}

// Register claims scheme and remembers who held it before, so turbine open
// can pass foreign links on (Spec §11.2). It returns the remembered
// handler, empty when there was none. lang is the language of whoever reads
// a rejection: the terminal's for `register`, the page's for the settings
// switch.
func Register(s System, scheme string, command []string, previousPath, lang string) (string, error) {
	cur, err := s.Current(scheme)
	if err != nil {
		return "", err
	}
	// A second register finds turbine itself; remembering that would lose
	// the real predecessor.
	if cur != "" && !s.Own(cur) {
		if err := SavePrevious(previousPath, cur); err != nil {
			return "", err
		}
	}
	if err := s.Claim(scheme, command); err != nil {
		return "", err
	}
	// lsregister reports success for a bundle LaunchServices ignores; only
	// reading back tells (docs/spike-urlhandler.md).
	now, err := s.Current(scheme)
	if err != nil {
		return "", err
	}
	switch {
	case now == "":
		return "", asSentence(i18n.TfIn(lang, "The system did not take turbine as the handler for %s: links.", scheme))
	case !s.Own(now):
		return "", asSentence(i18n.TfIn(lang, "The system still opens %s: links with %s.", scheme, now))
	}
	return LoadPrevious(previousPath)
}

// Unregister undoes Register. A predecessor that is turbine itself — an old
// applet, an older path — is never handed the scheme back: it may be gone.
func Unregister(s System, scheme, previousPath string) error {
	cur, err := s.Current(scheme)
	if err != nil {
		return err
	}
	if !s.Own(cur) {
		return nil
	}
	prev, err := LoadPrevious(previousPath)
	if err != nil {
		return err
	}
	if s.Own(prev) {
		prev = ""
	}
	return s.Release(scheme, prev)
}
