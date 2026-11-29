package handler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/us3tech/us3/internal/shared/desktop"
)

const lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"

// JXA hands back a CFStringRef: castRefToObject(…).js unpacks it, and a
// missing handler has no .js. Arguments come through argv, so nothing is
// spliced into the script.
const jxaCurrent = `function run(argv) {
	ObjC.import('CoreServices');
	var o = ObjC.castRefToObject($.LSCopyDefaultHandlerForURLScheme($(argv[0])));
	return (o && o.js !== undefined) ? String(o.js) : '';
}`

const jxaSetDefault = `function run(argv) {
	ObjC.import('CoreServices');
	return String($.LSSetDefaultHandlerForURLScheme($(argv[0]), $(argv[1])));
}`

// mac claims a scheme with an AppleScript applet, unless turbine already
// runs from an app bundle — then the bundle itself becomes the handler and
// no applet is built (docs/desktop-design.md §4.1). macOS hands a clicked
// link to the app as an Apple Event, not in argv, and a Go binary without
// cgo cannot take one from an applet's shell script (docs/spike-urlhandler.md).
type mac struct {
	run      runner
	apps     string // LaunchServices only takes the bundle from ~/Applications
	app      string
	bundleID string
	missing  string // the notice the applet shows when turbine is gone
	bundle   string // the .app turbine runs from; empty outside one
	appID    string // that bundle's CFBundleIdentifier
}

// BundleOf is the .app exe runs from, empty outside one.
func BundleOf(exe string) string { return desktop.BundleOf(exe) }

func (m mac) dest() string { return filepath.Join(m.apps, m.app) }

func (m mac) Current(scheme string) (string, error) {
	out, err := m.run("/usr/bin/osascript", "-l", "JavaScript", "-e", jxaCurrent, scheme)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (m mac) Own(name string) bool {
	return strings.EqualFold(name, m.bundleID) || (m.appID != "" && strings.EqualFold(name, m.appID))
}

// RefusedError is LaunchServices turning down a new default with an
// OSStatus. English on purpose, like ErrUnsupported: the caller words it in
// the language of whoever reads it.
type RefusedError struct{ Status string }

func (e RefusedError) Error() string {
	return "LaunchServices refused the handler with status " + e.Status
}

// setDefault runs jxaSetDefault and turns a refused OSStatus into an error;
// both Claim and Release need the same check.
func (m mac) setDefault(scheme, target string) error {
	out, err := m.run("/usr/bin/osascript", "-l", "JavaScript", "-e", jxaSetDefault, scheme, target)
	if err != nil {
		return err
	}
	if status := strings.TrimSpace(string(out)); status != "0" {
		return RefusedError{Status: status}
	}
	return nil
}

// idOf reads CFBundleIdentifier; plutil ships with every Mac.
func (m mac) idOf(bundle string) (string, error) {
	out, err := m.run("/usr/bin/plutil", "-extract", "CFBundleIdentifier", "raw", "-o", "-",
		filepath.Join(bundle, "Contents", "Info.plist"))
	return strings.TrimSpace(string(out)), err
}

// removeOldApplet clears the applet a previous install left in
// ~/Applications, unless that path is the bundle itself: the app can be
// installed right where the applet used to live (docs/desktop-design.md
// §4.1). A failed or mismatching id means leave it alone — it might not be
// turbine's.
func (m mac) removeOldApplet() {
	dest := filepath.Join(m.apps, "turbine.app")
	if dest == m.bundle {
		return
	}
	if _, err := os.Stat(dest); err != nil {
		return
	}
	if id, err := m.idOf(dest); err != nil || id != m.bundleID {
		return
	}
	m.run(lsregister, "-u", dest)
	os.RemoveAll(dest)
}

func (m mac) Claim(scheme string, command []string) error {
	if m.bundle != "" {
		m.removeOldApplet()
		if _, err := m.run(lsregister, "-f", m.bundle); err != nil {
			return err
		}
		return m.setDefault(scheme, m.appID)
	}
	if err := os.MkdirAll(m.apps, 0o755); err != nil {
		return err
	}
	// Built beside its destination, so the last step is a rename on one
	// volume.
	tmp, err := os.MkdirTemp(m.apps, ".turbine-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	built := filepath.Join(tmp, m.app)
	if _, err := m.run("/usr/bin/osacompile", "-o", built, "-e", appletSource(command, m.missing)); err != nil {
		return err
	}
	types, err := json.Marshal([]map[string]any{{
		"CFBundleURLName":    "nzblnk link",
		"CFBundleURLSchemes": []string{scheme},
	}})
	if err != nil {
		return err
	}
	plist := filepath.Join(built, "Contents", "Info.plist")
	for _, edit := range [][]string{
		{"-replace", "CFBundleIdentifier", "-string", m.bundleID},
		{"-replace", "CFBundleName", "-string", strings.TrimSuffix(m.app, ".app")},
		// No Dock icon for a program that only hands a link on.
		{"-replace", "LSUIElement", "-bool", "true"},
		{"-replace", "CFBundleURLTypes", "-json", string(types)},
	} {
		if _, err := m.run("/usr/bin/plutil", append(edit, plist)...); err != nil {
			return err
		}
	}

	dest := m.dest()
	if _, err := os.Stat(dest); err == nil {
		// An old bundle the database has already forgotten is fine.
		m.run(lsregister, "-u", dest)
		if err := os.RemoveAll(dest); err != nil {
			return err
		}
	}
	if err := os.Rename(built, dest); err != nil {
		return err
	}
	if _, err := m.run(lsregister, "-f", dest); err != nil {
		return err
	}
	return m.setDefault(scheme, m.bundleID)
}

// Release cannot make LaunchServices forget a default — only replace it —
// so with no predecessor turbine's own registration is only withdrawn, not
// replaced (the applet is deregistered and removed). An app bundle cannot
// even be deregistered that way — the bundle is not turbine's to delete —
// so with no predecessor it just stays the handler and Release reports
// ErrNoPredecessor for the caller to explain.
func (m mac) Release(scheme, previous string) error {
	if m.bundle != "" {
		if previous == "" {
			return ErrNoPredecessor
		}
		return m.setDefault(scheme, previous)
	}
	if previous != "" {
		if err := m.setDefault(scheme, previous); err != nil {
			return err
		}
	}
	m.run(lsregister, "-u", m.dest())
	return os.RemoveAll(m.dest())
}

func (m mac) Forward(previous, link string) error {
	_, err := m.run("/usr/bin/open", "-b", previous, link)
	return err
}

func (m mac) Notify(title, message string) error {
	_, err := m.run("/usr/bin/osascript",
		"-e", "on run argv",
		"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
		"-e", "end run",
		title, message)
	return err
}

// appletSource is the AppleScript that receives the link and calls command
// with it. try keeps a failing turbine from raising a dialog: turbine open
// reports through its own notification. Only a turbine that is gone — sh
// exits 126 or 127 — cannot, so the applet shows missing instead.
func appletSource(command []string, missing string) string {
	var b strings.Builder
	b.WriteString("on open location theURL\n\ttry\n\t\tdo shell script ")
	for _, c := range command {
		b.WriteString("quoted form of " + appleString(c) + ` & " " & `)
	}
	b.WriteString("quoted form of theURL\n")
	b.WriteString("\ton error number n\n")
	b.WriteString("\t\tif n is 126 or n is 127 then display notification " + appleString(missing) + ` with title "turbine"` + "\n")
	b.WriteString("\tend try\nend open location\n")
	return b.String()
}

func appleString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
