package library

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func libraryFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "library")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Review focus 2: a file kept by hand — a comment, a blank line, a classic
// link, Windows line ends — keeps all of it byte for byte.
func TestRewriteKeepsEverythingElseByteForByte(t *testing.T) {
	a := Link{Title: "Alpha", Token: newToken(t)}
	b := Link{Title: "Beta", Token: newToken(t)}
	classic := "nzblnk:?t=Old&h=abc&p=secret"
	before := "# my films\r\n\r\n" + a.String() + "\r\n" + classic + "\r\n" + b.String() + "\r\n"
	path := libraryFile(t, before)

	if err := Rename(path, 3, "Alpha", "Alpha (Director's Cut)"); err != nil {
		t.Fatal(err)
	}
	renamed := Link{Title: "Alpha (Director's Cut)", Token: a.Token}
	want := strings.Replace(before, a.String()+"\r", renamed.String()+"\r", 1)
	if got := read(t, path); got != want {
		t.Errorf("after rename:\n%q\nwant\n%q", got, want)
	}

	if err := Remove(path, 5, "Beta"); err != nil {
		t.Fatal(err)
	}
	want = strings.Replace(want, b.String()+"\r\n", "", 1)
	if got := read(t, path); got != want {
		t.Errorf("after remove:\n%q\nwant\n%q", got, want)
	}
}

func TestRenameToATakenTitleIsErrTaken(t *testing.T) {
	a := Link{Title: "Alpha", Token: newToken(t)}
	b := Link{Title: "Beta", Token: newToken(t)}
	path := libraryFile(t, a.String()+"\n"+b.String()+"\n")
	before := read(t, path)
	if err := Rename(path, 1, "Alpha", "Beta"); !errors.Is(err, ErrTaken) {
		t.Errorf("err = %v, want ErrTaken", err)
	}
	if read(t, path) != before {
		t.Error("a refused rename changed the file")
	}
}

func TestRenameToItsOwnTitleIsNoConflict(t *testing.T) {
	a := Link{Title: "Alpha", Token: newToken(t)}
	path := libraryFile(t, a.String()+"\n")
	if err := Rename(path, 1, "Alpha", "Alpha"); err != nil {
		t.Errorf("err = %v, want nil", err)
	}
}

func TestRenameToNothingIsErrNoTitle(t *testing.T) {
	a := Link{Title: "Alpha", Token: newToken(t)}
	path := libraryFile(t, a.String()+"\n")
	if err := Rename(path, 1, "Alpha", " / "); !errors.Is(err, ErrNoTitle) {
		t.Errorf("err = %v, want ErrNoTitle", err)
	}
}

// The page was rendered before someone edited the file: the line no longer
// holds what the viewer saw.
func TestAStaleLineIsErrGone(t *testing.T) {
	a := Link{Title: "Alpha", Token: newToken(t)}
	path := libraryFile(t, "# comment\n"+a.String()+"\n")
	for _, tc := range []struct {
		line  int
		title string
	}{{1, "Alpha"}, {2, "Gamma"}, {9, "Alpha"}} {
		if err := Remove(path, tc.line, tc.title); !errors.Is(err, ErrGone) {
			t.Errorf("Remove(%d, %q) = %v, want ErrGone", tc.line, tc.title, err)
		}
	}
	if err := Remove(filepath.Join(t.TempDir(), "none"), 1, "Alpha"); !errors.Is(err, ErrGone) {
		t.Errorf("missing file: %v, want ErrGone", err)
	}
}

// docs/web-design.md §6.2: turbine open appends from the browser while the
// interface rewrites — the appended link must survive.
func TestRewriteKeepsALinkAppendedMeanwhile(t *testing.T) {
	a := Link{Title: "Alpha", Token: newToken(t)}
	c := Link{Title: "Gamma", Token: newToken(t)}
	path := libraryFile(t, a.String()+"\n")

	appended := false
	beforeMove = func() {
		if !appended {
			appended = true
			if _, _, err := Append(path, c); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(func() { beforeMove = func() {} })

	if err := Rename(path, 1, "Alpha", "Alpha 2"); err != nil {
		t.Fatal(err)
	}
	got := read(t, path)
	want := Link{Title: "Alpha 2", Token: a.Token}.String() + "\n" + c.String() + "\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestRewriteGivesUpOnAFileThatKeepsChanging(t *testing.T) {
	a := Link{Title: "Alpha", Token: newToken(t)}
	path := libraryFile(t, a.String()+"\n")
	beforeMove = func() {
		f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		f.WriteString("# again\n")
		f.Close()
	}
	t.Cleanup(func() { beforeMove = func() {} })
	if err := Remove(path, 1, "Alpha"); !errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want ErrBusy", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("left %d files behind, want only the library", len(entries))
	}
}

func TestRewriteKeepsTheFileForTheOwnerOnly(t *testing.T) {
	a := Link{Title: "Alpha", Token: newToken(t)}
	path := libraryFile(t, a.String()+"\n")
	if err := Rename(path, 1, "Alpha", "Beta"); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
}
