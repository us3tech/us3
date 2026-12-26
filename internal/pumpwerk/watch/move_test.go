package watch

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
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

// tree reads every regular file below root, by relative path.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func moveFolderScene(t *testing.T) (src, done string, want map[string]string) {
	t.Helper()
	dir := t.TempDir()
	src = filepath.Join(dir, "Film.2024")
	want = map[string]string{"film.mkv": "a movie", "Subs/de.srt": "Untertitel", "Extras/x/y.txt": "deep"}
	for p, b := range want {
		full := filepath.Join(src, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(src, "Empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	done = filepath.Join(dir, "done")
	// A folder of the same name is already there and must stay untouched.
	if err := os.MkdirAll(filepath.Join(done, "Film.2024"), 0o700); err != nil {
		t.Fatal(err)
	}
	return src, done, want
}

func checkMovedFolder(t *testing.T, src, done, dest string, want map[string]string) {
	t.Helper()
	if filepath.Dir(dest) != done || filepath.Base(dest) != "Film.2024 (2)" {
		t.Errorf("landed at %q; want %q", dest, filepath.Join(done, "Film.2024 (2)"))
	}
	got := tree(t, dest)
	if len(got) != len(want) {
		t.Errorf("moved %v; want %v", got, want)
	}
	for p, b := range want {
		if got[p] != b {
			t.Errorf("%s = %q, want %q", p, got[p], b)
		}
	}
	if st, err := os.Stat(filepath.Join(dest, "Empty")); err != nil || !st.IsDir() {
		t.Errorf("the empty folder did not come along: %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Error("the source folder is still there")
	}
	if left := tree(t, filepath.Join(done, "Film.2024")); len(left) != 0 {
		t.Errorf("the folder already in done changed: %v", left)
	}
	entries, _ := os.ReadDir(done)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".transfer" {
			t.Errorf("the intermediate folder %q was left behind", e.Name())
		}
	}
}

func TestMoveAFolder(t *testing.T) {
	src, done, want := moveFolderScene(t)
	dest, err := Move(src, done)
	if err != nil {
		t.Fatal(err)
	}
	checkMovedFolder(t, src, done, dest, want)
}

func TestMoveAFolderAcrossDevices(t *testing.T) {
	src, done, want := moveFolderScene(t)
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
		t.Fatal(err)
	}
	checkMovedFolder(t, src, done, dest, want)
}

// failDirectMove makes only the direct rename fail, as across volumes.
func failDirectMove(t *testing.T) {
	orig := rename
	t.Cleanup(func() { rename = orig })
	first := true
	rename = func(from, to string) error {
		if first {
			first = false
			return syscall.EXDEV
		}
		return orig(from, to)
	}
}

// A file under the intermediate name is not Move's own: the copy is refused
// and the file stays as it was.
func TestAnIntermediateFileInTheWayIsLeftAlone(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(src, []byte("a movie"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := filepath.Join(dir, "done")
	if err := os.MkdirAll(done, 0o700); err != nil {
		t.Fatal(err)
	}
	stranger := filepath.Join(done, "film.mkv.transfer")
	if err := os.WriteFile(stranger, []byte("someone else's"), 0o600); err != nil {
		t.Fatal(err)
	}
	failDirectMove(t)

	if _, err := Move(src, done); err == nil || !strings.Contains(err.Error(), stranger) {
		t.Errorf("Move: %v; want a refusal naming %s", err, stranger)
	}
	if b, err := os.ReadFile(stranger); err != nil || string(b) != "someone else's" {
		t.Errorf("the file in the way is now %q, %v", b, err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Error("the source must stay put when the move fails")
	}
}

func TestAnIntermediateFolderInTheWayIsLeftAlone(t *testing.T) {
	src, done, _ := moveFolderScene(t)
	stranger := filepath.Join(done, "Film.2024 (2).transfer")
	if err := os.MkdirAll(stranger, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stranger, "keep.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	failDirectMove(t)

	if _, err := Move(src, done); err == nil || !strings.Contains(err.Error(), stranger) {
		t.Errorf("Move: %v; want a refusal naming %s", err, stranger)
	}
	if got := tree(t, stranger); len(got) != 1 || got["keep.txt"] != "mine" {
		t.Errorf("the folder in the way is now %v", got)
	}
	if _, err := os.Stat(src); err != nil {
		t.Error("the source must stay put when the move fails")
	}
}
