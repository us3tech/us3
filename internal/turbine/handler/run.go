package handler

import (
	"os/exec"

	"github.com/us3tech/us3/internal/shared/desktop"
)

// runner runs a program to its end and returns what it printed; starter
// only starts one — a downloader handed a link keeps running. Tests
// replace both to see the command lines without running them.
type (
	runner  func(name string, args ...string) ([]byte, error)
	starter func(name string, args ...string) error
)

var execRun runner = desktop.Run

// DesktopSession reports whether this login runs a graphical session
// (desktop.Graphical); without one a link handler has nobody to click.
func DesktopSession() bool { return desktop.Graphical() }

// execStart leaves the window alone: what it starts — the browser through
// rundll32, a previous handler — is meant to be seen.
func execStart(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
