package desktop

import (
	"errors"
	"testing"
)

// From a terminal there is no loop: no tray, no switch, and Run is the
// server alone.
func TestATerminalStartRunsTheServerAlone(t *testing.T) {
	sh := Open(Start{Mode: Mode{}, URL: "http://127.0.0.1:1/", Show: func(string) { t.Error("opened the browser") }})
	if sh.Tray() != nil || sh.ShowTray() != nil {
		t.Error("a tray without the loop")
	}
	want := errors.New("server ended")
	ran := false
	if err := sh.Run(func() error { ran = true; return want }); err != want || !ran {
		t.Errorf("Run = %v, ran %v; want the server's own error", err, ran)
	}
	if !sh.BrowserAtStart() {
		t.Error("a terminal start does not open the browser")
	}
	if (Open(Start{NoBrowser: true})).BrowserAtStart() {
		t.Error("-no-browser opened it anyway")
	}
}
