package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestTheLogKeepsASmallFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "turbine.log")
	os.WriteFile(path, []byte("earlier run\n"), 0o600)
	f, err := OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("this run\n")
	f.Close()
	got, _ := os.ReadFile(path)
	if string(got) != "earlier run\nthis run\n" {
		t.Errorf("log = %q, want the earlier run kept", got)
	}
}

// docs/desktop-design.md §3.5: the file holds the last run, not the year.
func TestTheLogStartsOverPastOneMegabyte(t *testing.T) {
	path := filepath.Join(t.TempDir(), "turbine.log")
	os.WriteFile(path, bytes.Repeat([]byte("x"), logLimit+1), 0o600)
	f, err := OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("this run\n")
	f.Close()
	got, _ := os.ReadFile(path)
	if string(got) != "this run\n" {
		t.Errorf("log holds %d bytes, want only this run", len(got))
	}
}
