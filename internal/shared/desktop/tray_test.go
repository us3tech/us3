package desktop

import (
	"path/filepath"
	"slices"
	"testing"
)

// systray swallows a missing session bus; NewTray has to notice it itself
// (docs/desktop-design.md §2.2).
func TestNoSessionBus(t *testing.T) {
	for _, c := range []struct {
		addr, runtime string
		busExists     bool
		want          bool
	}{
		{"unix:path=/run/user/1000/bus", "", false, false},
		{"", "/run/user/1000", true, false},
		{"", "/run/user/1000", false, true},
		{"", "", false, true},
	} {
		env := map[string]string{"DBUS_SESSION_BUS_ADDRESS": c.addr, "XDG_RUNTIME_DIR": c.runtime}
		exists := func(p string) bool { return c.busExists && p == filepath.Join(c.runtime, "bus") }
		if got := noSessionBus(func(k string) string { return env[k] }, exists); got != c.want {
			t.Errorf("noSessionBus(%q, %q, bus %v) = %v, want %v", c.addr, c.runtime, c.busExists, got, c.want)
		}
	}
}

// menuItems lists the menu as labels, "-" for a separator, "~" before a
// disabled item.
func TestTheMenuIsTurbinesWithoutAStatus(t *testing.T) {
	got := menuItems(Menu{Open: "Open turbine", Quit: "Quit"})
	want := []string{"Open turbine", "-", "Quit"}
	if !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestAStatusAddsItsLineAndTheToggle(t *testing.T) {
	got := menuItems(Menu{Status: "Ready", Toggle: "Pause", Open: "Open pmpwrk", Quit: "Quit"})
	want := []string{"~Ready", "Pause", "-", "Open pmpwrk", "-", "Quit"}
	if !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}
