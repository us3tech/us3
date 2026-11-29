package appfile

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestAMissingFileIsNoPairs(t *testing.T) {
	pairs, err := Read(filepath.Join(t.TempDir(), "none"))
	if err != nil || pairs != nil {
		t.Errorf("got %v, %v; want nothing and no error", pairs, err)
	}
}

func TestReadKeepsKeysValuesAndLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	os.WriteFile(path, []byte("# head\r\n\r\n A = 1 \r\nB=\n  # c\nC = x = y\n"), 0o600)
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []Pair{{3, "A", "1"}, {4, "B", ""}, {6, "C", "x = y"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// The pairs before a line without "=" come back with the problem, so a
// caller that checks them first reports the earliest wrong line.
func TestReadStopsAtALineWithoutEquals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	os.WriteFile(path, []byte("A = 1\nB = 2\nnothing\nC = 3\n"), 0o600)
	got, err := Read(path)
	var p Problem
	if !errors.As(err, &p) || p.Line != 3 {
		t.Fatalf("err %v, want a problem on line 3", err)
	}
	if len(got) != 2 || got[1].Key != "B" {
		t.Errorf("pairs %+v, want A and B", got)
	}
}

func TestPairValues(t *testing.T) {
	for _, c := range []struct {
		value string
		on    bool
		ok    bool
	}{{"yes", true, true}, {"YES", true, true}, {"No", false, true}, {"maybe", false, false}, {"", false, false}} {
		on, err := Pair{Line: 4, Key: "Tray", Value: c.value}.Bool()
		if on != c.on || (err == nil) != c.ok {
			t.Errorf("Bool(%q) = %v, %v", c.value, on, err)
		}
		var p Problem
		if err != nil && (!errors.As(err, &p) || p.Line != 4) {
			t.Errorf("Bool(%q): %v is no problem on line 4", c.value, err)
		}
	}
	for value, ok := range map[string]bool{"1": true, "8765": true, "65535": true, "0": false, "65536": false, "-1": false, "x": false} {
		if _, err := (Pair{Key: "Port", Value: value}).Port(); (err == nil) != ok {
			t.Errorf("Port(%q): %v", value, err)
		}
	}
	var p Problem
	if err := (Pair{Line: 7, Key: "Colour"}).Unknown(); !errors.As(err, &p) || p.Line != 7 {
		t.Errorf("Unknown: %v", err)
	}
}

func TestWriteAlignsTheKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "f")
	err := Write(path, "an app: settings.", []Pair{{Key: "Port", Value: "1"}, {Key: "Language", Value: ""}, {Key: "A", Value: YesNo(true)}})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if want := "# an app: settings.\nPort     = 1\nLanguage = \nA        = yes\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("mode %v: the file must be the owner's alone", fi.Mode())
	}
}

func TestWriteAtomicIfLeavesTheFileWhenToldNo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	os.WriteFile(path, []byte("old"), 0o600)
	moved, err := WriteAtomicIf(path, []byte("new"), func() bool { return false })
	if moved || err != nil {
		t.Fatalf("moved %v, %v", moved, err)
	}
	if got, _ := os.ReadFile(path); string(got) != "old" {
		t.Errorf("file %q, want it untouched", got)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("%d files, want no temporary one left behind", len(entries))
	}
}

// The new content is on the disk before the rename makes it the file: a
// power loss right after must not leave an empty pmpwrk.conf behind.
func TestWriteAtomicSyncsBeforeTheRename(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	os.WriteFile(path, []byte("old"), 0o600)
	var synced, before bool
	syncFile = func(f *os.File) error {
		synced = true
		b, _ := os.ReadFile(path)
		before = string(b) == "old"
		return f.Sync()
	}
	t.Cleanup(func() { syncFile = (*os.File).Sync })
	if err := WriteAtomic(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if !synced || !before {
		t.Errorf("synced %v, before the rename %v", synced, before)
	}

	syncFile = func(*os.File) error { return errors.New("disk gone") }
	if err := WriteAtomic(path, []byte("newer")); err == nil {
		t.Error("a failed sync went unreported")
	}
	if b, _ := os.ReadFile(path); string(b) != "new" {
		t.Errorf("after a failed sync the file holds %q", b)
	}
}
