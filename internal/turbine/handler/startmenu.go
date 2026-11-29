package handler

import (
	"path/filepath"
	"strings"

	"github.com/us3tech/us3/internal/shared/desktop"
)

// Switch is desktop.Switch: start at login lives there, shared with
// pmpwrk; only the Start menu entry is turbine's own.
type Switch = desktop.Switch

// startMenuSwitch is the .lnk at path, normally %APPDATA%\Microsoft\Windows\
// Start Menu\Programs\turbine.lnk.
type startMenuSwitch struct {
	run  runner
	path string
}

func (s startMenuSwitch) On() (bool, error) { return desktop.FileOn(s.path) }

// Enable writes the .lnk without arguments: the Start menu starts the
// program like a double-click, so only command[0] is used.
func (s startMenuSwitch) Enable(command []string) error {
	script := shortcutScript(s.path, command[0], filepath.Dir(command[0]))
	_, err := s.run("powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encodePS(script))
	return err
}

func (s startMenuSwitch) Disable() error { return desktop.RemoveIfExists(s.path) }

// shortcutScript writes a .lnk through WScript.Shell; no COM binding in Go
// (docs/desktop-design.md §4.4). Paths go in as PowerShell literals, never
// spliced in raw.
func shortcutScript(lnk, target, workdir string) string {
	return strings.Join([]string{
		"$s = New-Object -ComObject WScript.Shell",
		"$sc = $s.CreateShortcut(" + psQuote(lnk) + ")",
		"$sc.TargetPath = " + psQuote(target),
		"$sc.WorkingDirectory = " + psQuote(workdir),
		"$sc.Save()",
	}, "\n")
}
