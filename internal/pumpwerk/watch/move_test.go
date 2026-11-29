package watch

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestMovePreservesContent(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "film.mkv")
	content := bytes.Repeat([]byte("us3"), 1000)
	if err := os.WriteFile(source, content, 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "done")

	newPath, err := Move(source, dest)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(newPath) != dest {
		t.Errorf("landed in %q, expected under %q", newPath, dest)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Error("the source is still there")
	}
	got, err := os.ReadFile(newPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Error("the content changed during the move")
	}
}

// Two movies with the same name must not overwrite each other.
func TestSameNameDoesNotOverwrite(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "done")
	if err := os.MkdirAll(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "film.mkv"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(source, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}

	newPath, err := Move(source, dest)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(newPath) == "film.mkv" {
		t.Fatal("the existing file was overwritten")
	}
	old, err := os.ReadFile(filepath.Join(dest, "film.mkv"))
	if err != nil || string(old) != "old" {
		t.Errorf("the old file is damaged: %q, %v", old, err)
	}
	got, _ := os.ReadFile(newPath)
	if string(got) != "new" {
		t.Errorf("the new file contains %q", got)
	}
}

func TestDestDirIsCreated(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(source, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Move(source, filepath.Join(dir, "a", "b", "done")); err != nil {
		t.Fatal(err)
	}
}

func TestMissingSourceGivesAnError(t *testing.T) {
	dir := t.TempDir()
	if _, err := Move(filepath.Join(dir, "missing.mkv"), filepath.Join(dir, "done")); err == nil {
		t.Fatal("a missing source must give an error")
	}
}

// The copy path only runs across filesystem boundaries — on a Synology with
// several volumes that's the normal case, and it's the one that can abort
// halfway. So the rename is made to fail here on purpose.
func TestCopyPathAcrossFilesystems(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "film.mkv")
	content := []byte("a movie, roughly")
	if err := os.WriteFile(src, content, 0o600); err != nil {
		t.Fatal(err)
	}
	done := filepath.Join(dir, "done")

	orig := rename
	defer func() { rename = orig }()
	first := true
	rename = func(from, to string) error {
		if first { // only the direct move fails, not the one out of .transfer
			first = false
			return syscall.EXDEV
		}
		return orig(from, to)
	}

	dest, err := Move(src, done)
	if err != nil {
		t.Fatalf("Move: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Errorf("content = %q, expected %q", got, content)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Error("the source is still there after the copy")
	}
	entries, err := os.ReadDir(done)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".transfer" {
			t.Errorf("the intermediate file %q was left behind", e.Name())
		}
	}
}

// An aborted copy must not leave anything that looks like a finished file.
func TestAbortedCopyLeavesNoHalfFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(src, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	done := filepath.Join(dir, "done")

	orig := rename
	defer func() { rename = orig }()
	rename = func(from, to string) error { return syscall.EXDEV }

	if _, err := Move(src, done); err == nil {
		t.Fatal("the rename out of .transfer failed, so Move must fail too")
	}
	entries, err := os.ReadDir(done)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("%d files left behind in done/: %v", len(entries), entries)
	}
	if _, err := os.Stat(src); err != nil {
		t.Error("the source must stay put when the move fails")
	}
}
