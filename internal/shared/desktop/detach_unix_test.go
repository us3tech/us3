//go:build darwin || linux

package desktop

import (
	"os"
	"testing"
)

// A double click in the Finder hands the process /dev/null as stdin — a
// character device, so a test on os.ModeCharDevice alone would take it
// for a terminal.
func TestDevNullIsNoTerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if terminal(f.Fd()) {
		t.Error("/dev/null counts as a terminal")
	}
}

func TestAPipeIsNoTerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if terminal(r.Fd()) {
		t.Error("a pipe counts as a terminal")
	}
}
