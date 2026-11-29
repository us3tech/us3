package desktop

import "testing"

// docs/desktop-design.md §2.1: a double click shows the tray, a terminal
// does not, the setting hides it, a flag overrides both for one run.
func TestDecide(t *testing.T) {
	for _, c := range []struct {
		name              string
		detached, setting bool
		force             string
		want              Mode
	}{
		{"terminal", false, true, "", Mode{}},
		{"double click", true, true, "", Mode{Detached: true, Visible: true}},
		{"double click, tray off", true, false, "", Mode{Detached: true}},
		{"terminal, -tray", false, false, "on", Mode{Visible: true}},
		{"double click, -no-tray", true, true, "off", Mode{Detached: true}},
	} {
		if got := Decide(c.detached, c.setting, c.force); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// The loop runs whenever there is no terminal, visible or not: on macOS
// links arrive through it (docs/desktop-design.md §3.2).
func TestTheLoopRunsWithoutATerminalEvenWhenHidden(t *testing.T) {
	if !(Mode{Detached: true}).Loop() {
		t.Error("a hidden tray without a terminal runs no loop")
	}
	if !(Mode{Visible: true}).Loop() {
		t.Error("-tray from a terminal runs no loop")
	}
	if (Mode{}).Loop() {
		t.Error("a terminal start runs a loop")
	}
}
