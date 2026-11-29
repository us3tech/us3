package library

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func appendOK(t *testing.T, path string, l Link) (Link, bool) {
	t.Helper()
	got, added, err := Append(path, l)
	if err != nil {
		t.Fatal(err)
	}
	return got, added
}

func TestAppendCreatesTheFileForTheOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "us3", "library")
	l := Link{Title: "Mountain Hike (2026)", Token: newToken(t)}
	if _, added := appendOK(t, path, l); !added {
		t.Fatal("nothing added to a missing file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != l.String()+"\n" {
		t.Errorf("file %q", data)
	}
	if runtime.GOOS == "windows" {
		return
	}
	// The file holds tokens, and a token yields the password (Spec §9).
	for p, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s: mode %v, want %v", p, got, want)
		}
	}
}

// The file belongs to the user: comments, order and a missing final newline
// stay as they are, and the new line goes after them.
func TestAppendLeavesTheFileAsItIs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library")
	before := "# films\n" + line(t, "B") + "\n\n# series\n" + line(t, "A")
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	l := Link{Title: "C", Token: newToken(t)}
	appendOK(t, path, l)
	data, _ := os.ReadFile(path)
	if want := before + "\n" + l.String() + "\n"; string(data) != want {
		t.Errorf("file\n%s\nwant\n%s", data, want)
	}
}

func TestAppendSkipsATokenAlreadyThere(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library")
	tok := newToken(t)
	appendOK(t, path, Link{Title: "Filme/Mountain Hike", Token: tok})
	before, _ := os.ReadFile(path)

	got, added := appendOK(t, path, Link{Title: "Mountain Hike (2026)", Token: tok})
	if added {
		t.Error("the same token was added twice")
	}
	if got.Title != "Filme/Mountain Hike" {
		t.Errorf("got title %q, want the one already in the file", got.Title)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("file changed")
	}
}

// Build drops the second of two lines on one path, but its token is still
// in the file: clicking that link again must not revive it under a number.
func TestAppendSkipsATokenOnADroppedLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library")
	dropped := Link{Title: "Pilot", Token: newToken(t)}
	before := line(t, "Pilot") + "\n" + dropped.String() + "\n"
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	root, problems := Build(strings.NewReader(before))
	if len(problems) != 1 || len(names(root)) != 1 {
		t.Fatalf("setup: Build kept %q with problems %v", names(root), problems)
	}
	if _, added := appendOK(t, path, dropped); added {
		t.Error("a dropped line's token was added again")
	}
	if after, _ := os.ReadFile(path); string(after) != before {
		t.Errorf("file changed:\n%s", after)
	}
}

// Commenting a line out removes the entry (docs/webdav-design.md §3), so
// clicking the link again brings it back.
func TestAppendIgnoresACommentedOutLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library")
	l := Link{Title: "Mountain Hike", Token: newToken(t)}
	if err := os.WriteFile(path, []byte("# "+l.String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, added := appendOK(t, path, l); !added {
		t.Error("a commented-out entry blocked the link")
	}
}

func TestAppendNumbersATakenPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library")
	var titles []string
	for range 3 {
		got, _ := appendOK(t, path, Link{Title: "Series/Pilot", Token: newToken(t)})
		titles = append(titles, got.Title)
	}
	want := []string{"Series/Pilot", "Series/Pilot (2)", "Series/Pilot (3)"}
	if strings.Join(titles, "|") != strings.Join(want, "|") {
		t.Errorf("titles %q, want %q", titles, want)
	}

	f, _ := os.Open(path)
	defer f.Close()
	root, problems := Build(f)
	if len(problems) != 0 {
		t.Errorf("the file has problems: %v", problems)
	}
	if got := names(root.child("Series")); len(got) != 3 {
		t.Errorf("Series holds %q", got)
	}
}

// A title whose path runs through a file can never be placed, however it is
// numbered. That must end in an error, not in a loop.
func TestAppendGivesUpOnAPathThroughAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library")
	appendOK(t, path, Link{Title: "Pilot", Token: newToken(t)})
	if _, _, err := Append(path, Link{Title: "Pilot.mkv/Extra", Token: newToken(t)}); err == nil {
		t.Error("placed an entry below a file")
	}
}

func TestAppendErrorsDoNotCarryTheToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library")
	appendOK(t, path, Link{Title: "Pilot", Token: newToken(t)})
	tok := newToken(t)
	_, _, err := Append(path, Link{Title: "Pilot.mkv/Extra", Token: tok})
	if err == nil || strings.Contains(err.Error(), tok.String()) {
		t.Errorf("error %v", err)
	}
}
