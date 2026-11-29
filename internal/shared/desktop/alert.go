package desktop

import (
	"errors"
	"os/exec"
)

// ErrNoDialog: nothing to show a dialog with — DSM, a server. The caller's
// log has to do. English on purpose, as handler.ErrUnsupported.
var ErrNoDialog = errors.New("no way to show a dialog")

// linuxDialog picks what the desktop has (docs/desktop-design.md §3.4).
// zenity reads Pango markup unless told not to.
func linuxDialog(lookPath func(string) (string, error), title, msg string) []string {
	if _, err := lookPath("zenity"); err == nil {
		return []string{"zenity", "--error", "--no-markup", "--title", title, "--text", msg}
	}
	if _, err := lookPath("kdialog"); err == nil {
		return []string{"kdialog", "--title", title, "--error", msg}
	}
	if _, err := lookPath("notify-send"); err == nil {
		return []string{"notify-send", "--", title, msg}
	}
	return nil
}

// osascriptAlert passes title and text as argv: inside the script's text
// a quote in msg would be code.
func osascriptAlert(title, msg string) []string {
	return []string{"/usr/bin/osascript",
		"-e", "on run argv",
		"-e", "display alert (item 1 of argv) message (item 2 of argv) as critical",
		"-e", "end run",
		title, msg}
}

// osascriptNotify passes title and text as argv, as osascriptAlert does.
func osascriptNotify(title, msg string) []string {
	return []string{"/usr/bin/osascript",
		"-e", "on run argv",
		"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
		"-e", "end run",
		title, msg}
}

// runDialog waits: the dialog must stand before the process exits.
func runDialog(cmd []string) error {
	if len(cmd) == 0 {
		return ErrNoDialog
	}
	return exec.Command(cmd[0], cmd[1:]...).Run()
}
