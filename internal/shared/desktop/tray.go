package desktop

import (
	"os"
	"path/filepath"
)

// Icon is the app's tray icon: 44×44 PNGs, black for light bars and as
// macOS's template image, white for dark bars.
type Icon struct {
	Name         string // app name and tooltip
	Black, White []byte
}

// Menu is the tray's menu (docs/desktop-design.md §3.1). Labels come in
// translated: desktop does not choose the language. With a Status the menu
// leads with a disabled status line and a toggle, then a separator; without
// one it is "Open / Quit" and SetStatus and SetToggle do nothing.
type Menu struct {
	Open, Quit     string
	OnOpen, OnQuit func()
	Status, Toggle string
	OnToggle       func()
}

// menuItems lists the menu in the order NewTray builds it: labels, "-" for
// a separator, "~" before a disabled item.
func menuItems(m Menu) []string {
	var items []string
	if m.Status != "" {
		items = append(items, "~"+m.Status, m.Toggle, "-")
	}
	return append(items, m.Open, "-", m.Quit)
}

// noSessionBus: systray swallows the error of a tray without a session bus
// (DSM, a systemd service), so NewTray says it before (§2.2).
func noSessionBus(getenv func(string) string, exists func(string) bool) bool {
	if getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return false
	}
	rt := getenv("XDG_RUNTIME_DIR")
	return rt == "" || !exists(filepath.Join(rt, "bus"))
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
