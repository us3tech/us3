package desktop

import (
	"errors"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/us3tech/us3/internal/shared/appfile"
)

// Switch is one entry a tool puts into the system and takes out again —
// start at login, or turbine's Windows Start menu (docs/desktop-design.md
// §4). Its state comes from the system, never from settings, so a switch
// never disagrees with an entry someone removed by hand
// (docs/desktop-design.md §4).
type Switch interface {
	On() (bool, error)
	// Enable writes the entry anew, also over an old one.
	Enable(command []string) error
	// Disable removes the entry; a missing one is no error.
	Disable() error
}

// StartCommand is what a start at login runs (docs/desktop-design.md
// §4.2): the bundle through open -a, else the binary itself.
func StartCommand(self, bundle string) []string {
	if bundle != "" {
		return []string{"/usr/bin/open", "-a", bundle, "--args", "-no-browser"}
	}
	return []string{self, "serve", "-no-browser"}
}

// launchAgent is the plist for ~/Library/LaunchAgents. The agent starts the
// app through open -a, so LaunchServices knows the process as the app and a
// clicked link reaches it, not a second process (docs/desktop-design.md
// §4.2).
func launchAgent(label string, command []string) string {
	var args strings.Builder
	for _, c := range command {
		args.WriteString("\t\t<string>" + html.EscapeString(c) + "</string>\n")
	}
	return "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
		"<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n" +
		"<plist version=\"1.0\">\n<dict>\n" +
		"\t<key>Label</key>\n\t<string>" + html.EscapeString(label) + "</string>\n" +
		"\t<key>ProgramArguments</key>\n\t<array>\n" + args.String() + "\t</array>\n" +
		"\t<key>RunAtLoad</key>\n\t<true/>\n" +
		"\t<key>ProcessType</key>\n\t<string>Interactive</string>\n" +
		"</dict>\n</plist>\n"
}

func launchAgentPath(home, label string) string {
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

// launchAgentSwitch is the plist at path, normally
// ~/Library/LaunchAgents/<label>.plist. No launchctl load: the entry takes
// effect at the next login, which is fine since the app already runs
// (docs/desktop-design.md §4.2).
type launchAgentSwitch struct {
	path  string
	label string
}

func (s launchAgentSwitch) On() (bool, error) { return FileOn(s.path) }

func (s launchAgentSwitch) Enable(command []string) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	return appfile.WriteAtomic(s.path, []byte(launchAgent(s.label, command)))
}

func (s launchAgentSwitch) Disable() error { return RemoveIfExists(s.path) }

// runKeyPath is where programs register themselves to start with the
// session; HKCU needs no elevation, unlike HKLM's counterpart.
const runKeyPath = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

// runValue is the command line for HKCU\…\Run\<name>.
func runValue(command []string) string { return WinCommandLine(command) }

// runKeySwitch is the value named name under runKeyPath.
type runKeySwitch struct {
	run  runner
	name string
}

// On: reg.exe exits non-zero alike for a missing value and any other
// failure, so any error here just means "off".
func (s runKeySwitch) On() (bool, error) {
	_, err := s.run("reg", "query", runKeyPath, "/v", s.name)
	return err == nil, nil
}

func (s runKeySwitch) Enable(command []string) error {
	_, err := s.run("reg", "add", runKeyPath, "/v", s.name, "/d", runValue(command), "/f")
	return err
}

// Disable deletes the value. reg.exe fails alike for "already gone" and a
// real problem, so a failed delete only counts as a failure when On still
// reports true afterwards.
func (s runKeySwitch) Disable() error {
	if _, err := s.run("reg", "delete", runKeyPath, "/v", s.name, "/f"); err != nil {
		if on, onErr := s.On(); onErr != nil || on {
			return err
		}
	}
	return nil
}

// autostartEntry is ~/.config/autostart/<name>.desktop.
func autostartEntry(name string, command []string) string {
	return "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=" + name + "\n" +
		"Exec=" + EntryExec(command) + "\n" +
		"X-GNOME-Autostart-enabled=true\n"
}

func xdgAutostartPath(getenv func(string) string, home, name string) string {
	configHome := getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	}
	return filepath.Join(configHome, "autostart", name+".desktop")
}

// xdgAutostartSwitch is the .desktop file at path, normally
// ~/.config/autostart/<name>.desktop.
type xdgAutostartSwitch struct {
	path string
	name string
}

func (s xdgAutostartSwitch) On() (bool, error) { return FileOn(s.path) }

func (s xdgAutostartSwitch) Enable(command []string) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	return appfile.WriteAtomic(s.path, []byte(autostartEntry(s.name, command)))
}

func (s xdgAutostartSwitch) Disable() error { return RemoveIfExists(s.path) }

// EntryExec quotes command for the Exec key of a .desktop file, by the
// Desktop Entry Specification: reserved characters need double quotes,
// inside them ", `, $ and \ take a backslash, and the string escape of the
// file format doubles every backslash once more. A literal % is written %%.
func EntryExec(command []string) string {
	out := make([]string, len(command))
	for i, a := range command {
		a = strings.ReplaceAll(a, "%", "%%")
		if strings.ContainsAny(a, " \t\n\"'\\><~|&;$*?#()`") || a == "" {
			a = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`).Replace(a) + `"`
			a = strings.ReplaceAll(a, `\`, `\\`)
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}

// Graphical reports whether this login runs a graphical session. Without
// one — SSH, a server, DSM — an autostart entry never runs and a link
// handler has nobody to click (docs/desktop-design.md §4). Unlike Session it
// does not ask whether this process has a terminal.
func Graphical() bool { return graphical(os.Getenv) }

func graphical(getenv func(string) string) bool {
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XDG_CURRENT_DESKTOP"} {
		if getenv(k) != "" {
			return true
		}
	}
	return false
}

// FileOn reports whether path exists — the state of every switch that is
// a file.
func FileOn(path string) (bool, error) {
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, err
	}
}

// RemoveIfExists deletes path; a missing entry is no error, per Switch.
func RemoveIfExists(path string) error {
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
