package watch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func place(t *testing.T, dir, name string, size int) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// A file that's still growing isn't done. Touching it too early would mean
// generating a token with the wrong size.
func TestGrowingFileIsNotDone(t *testing.T) {
	dir := t.TempDir()
	w := NewWatcher(dir, 50*time.Millisecond)
	p := place(t, dir, "film.mkv", 100)

	ready, err := w.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(ready) != 0 {
		t.Fatal("nothing can be ready on the first look — there's no comparison yet")
	}

	// It keeps growing.
	if err := os.WriteFile(p, make([]byte, 200), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	ready, err = w.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(ready) != 0 {
		t.Errorf("the size changed, yet it counts as ready: %+v", ready)
	}

	// Now it sits still.
	time.Sleep(60 * time.Millisecond)
	ready, err = w.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(ready) != 1 || ready[0].Path != p {
		t.Fatalf("after the settle time expected: [%s], got %+v", p, ready)
	}
	if ready[0].Size != 200 {
		t.Errorf("size %d, expected 200", ready[0].Size)
	}
}

// Reporting the same file twice would mean uploading it twice.
func TestReadyReportsOnlyOnce(t *testing.T) {
	dir := t.TempDir()
	w := NewWatcher(dir, time.Millisecond)
	place(t, dir, "film.mkv", 100)

	time.Sleep(5 * time.Millisecond)
	w.Ready() // first look remembers the size
	time.Sleep(5 * time.Millisecond)
	first, _ := w.Ready()
	if len(first) != 1 {
		t.Fatalf("%d candidates, expected 1", len(first))
	}
	second, _ := w.Ready()
	if len(second) != 0 {
		t.Errorf("the same file reported a second time: %+v", second)
	}
}

// Half-finished drops often carry an extension that marks them as such.
func TestPartialFilesAreSkipped(t *testing.T) {
	dir := t.TempDir()
	w := NewWatcher(dir, time.Millisecond)
	for _, name := range []string{"a.part", "b.tmp", "c.filepart", ".hidden.mkv", "d.mkv.!ut"} {
		place(t, dir, name, 100)
	}
	place(t, dir, "real.mkv", 100)

	time.Sleep(5 * time.Millisecond)
	w.Ready()
	time.Sleep(5 * time.Millisecond)
	ready, _ := w.Ready()
	if len(ready) != 1 {
		t.Fatalf("%d candidates, expected only real.mkv: %+v", len(ready), ready)
	}
	if filepath.Base(ready[0].Path) != "real.mkv" {
		t.Errorf("reported %q", ready[0].Path)
	}
}

func TestDirectoriesAndEmptyFilesAreSkipped(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	place(t, dir, "empty.mkv", 0)
	w := NewWatcher(dir, time.Millisecond)

	time.Sleep(5 * time.Millisecond)
	w.Ready()
	time.Sleep(5 * time.Millisecond)
	ready, _ := w.Ready()
	if len(ready) != 0 {
		t.Errorf("expected nothing, got %+v", ready)
	}
}

// When a reported file is moved away, the watcher must forget it — otherwise
// its memory keeps growing forever.
func TestForget(t *testing.T) {
	dir := t.TempDir()
	w := NewWatcher(dir, time.Millisecond)
	p := place(t, dir, "film.mkv", 100)

	time.Sleep(5 * time.Millisecond)
	w.Ready()
	time.Sleep(5 * time.Millisecond)
	w.Ready()
	w.Forget(p)
	if n := w.Known(); n != 0 {
		t.Errorf("%d entries remembered, expected 0", n)
	}
}

func TestMissingDirectoryIsNotACrash(t *testing.T) {
	w := NewWatcher(filepath.Join(t.TempDir(), "does-not-exist"), time.Millisecond)
	if _, err := w.Ready(); err == nil {
		t.Error("a missing directory should give an error")
	}
	// But not a crash — the test would already have failed otherwise.
}

func TestFilesTellsGrowingFromSettled(t *testing.T) {
	dir := t.TempDir()
	w := NewWatcher(dir, 50*time.Millisecond)
	place(t, dir, "b.mkv", 100)
	place(t, dir, "a.mkv", 100)
	place(t, dir, ".hidden.mkv", 100)
	place(t, dir, "c.mkv.part", 100)
	w.Ready()
	if got := w.Files(); len(got) != 2 || got[0].Path != filepath.Join(dir, "a.mkv") || got[0].Settled || got[1].Settled {
		t.Fatalf("first look: %+v; want a and b, by name, neither settled", got)
	}
	time.Sleep(60 * time.Millisecond)
	w.Ready()
	if got := w.Files(); !got[0].Settled || !got[1].Settled {
		t.Errorf("after the settle time: %+v", got)
	}
	place(t, dir, "a.mkv", 200)
	w.Ready()
	if got := w.Files(); got[0].Settled || got[0].Size != 200 {
		t.Errorf("a grew: %+v", got[0])
	}
}

// folder lays down files below dir/name; sizes by relative path.
func folder(t *testing.T, dir, name string, sizes map[string]int) string {
	t.Helper()
	root := filepath.Join(dir, name)
	for p, n := range sizes {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, make([]byte, n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// A subfolder is one candidate. It settles like a file, by the number and
// the summed size of its files at every level; hidden names count at no
// level.
func TestAFolderSettlesWhenItsFilesDo(t *testing.T) {
	dir := t.TempDir()
	w := NewWatcher(dir, 50*time.Millisecond)
	root := folder(t, dir, "Film", map[string]int{"film.mkv": 300, "Subs/de.srt": 20, "Subs/.hidden": 7, ".git/x": 9})
	if err := os.Mkdir(filepath.Join(dir, "Empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	folder(t, dir, ".Hidden", map[string]int{"a.mkv": 10})

	if ready, _ := w.Ready(); len(ready) != 0 {
		t.Fatalf("ready on the first look: %+v", ready)
	}
	if got := w.Files(); len(got) != 1 || got[0].Path != root || !got[0].Dir || got[0].Size != 320 {
		t.Fatalf("Files = %+v; want only Film, a folder of 320 bytes", got)
	}
	time.Sleep(60 * time.Millisecond)
	ready, err := w.Ready()
	if err != nil {
		t.Fatal(err)
	}
	if len(ready) != 1 || ready[0].Path != root || !ready[0].Dir || ready[0].Size != 320 {
		t.Fatalf("after the settle time: %+v; want Film, a folder of 320 bytes", ready)
	}
	if again, _ := w.Ready(); len(again) != 0 {
		t.Errorf("the folder was reported twice: %+v", again)
	}
}

// A folder still filling up is not ready: a new file, or one growing at any
// level, starts the clock over. An empty folder never is.
func TestAGrowingFolderIsNotReady(t *testing.T) {
	dir := t.TempDir()
	w := NewWatcher(dir, 50*time.Millisecond)
	folder(t, dir, "Film", map[string]int{"film.mkv": 300})
	if err := os.Mkdir(filepath.Join(dir, "Empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	w.Ready()

	time.Sleep(60 * time.Millisecond)
	folder(t, dir, "Film", map[string]int{"Subs/de.srt": 20}) // one more file
	if ready, _ := w.Ready(); len(ready) != 0 {
		t.Fatalf("a new file in the folder, yet it counts as ready: %+v", ready)
	}
	time.Sleep(60 * time.Millisecond)
	folder(t, dir, "Film", map[string]int{"Subs/de.srt": 40}) // the same count, more bytes
	if ready, _ := w.Ready(); len(ready) != 0 {
		t.Fatalf("a file in the folder grew, yet it counts as ready: %+v", ready)
	}
	if got := w.Files(); len(got) != 1 || got[0].Settled {
		t.Errorf("Files = %+v; want Film, not settled", got)
	}
	time.Sleep(60 * time.Millisecond)
	ready, _ := w.Ready()
	if len(ready) != 1 || filepath.Base(ready[0].Path) != "Film" || ready[0].Size != 340 {
		t.Errorf("once still: %+v; want Film with 340 bytes and never Empty", ready)
	}
}

// A partial file anywhere in a folder means a transfer is still running:
// the folder is not ready however long it holds still, and becomes ready
// once the file has its final name.
func TestAFolderWithAPartialFileIsNotReady(t *testing.T) {
	dir := t.TempDir()
	w := NewWatcher(dir, 20*time.Millisecond)
	root := folder(t, dir, "Film", map[string]int{"film.mkv": 300, "Subs/de.srt.part": 20})
	for range 3 {
		if ready, _ := w.Ready(); len(ready) != 0 {
			t.Fatalf("ready with a partial file inside: %+v", ready)
		}
		time.Sleep(30 * time.Millisecond)
	}
	if got := w.Files(); len(got) != 1 || got[0].Settled {
		t.Errorf("Files = %+v; want Film, not settled", got)
	}
	if err := os.Rename(filepath.Join(root, "Subs", "de.srt.part"), filepath.Join(root, "Subs", "de.srt")); err != nil {
		t.Fatal(err)
	}
	w.Ready()
	time.Sleep(30 * time.Millisecond)
	if ready, _ := w.Ready(); len(ready) != 1 || ready[0].Size != 320 {
		t.Errorf("after the rename: %+v; want Film with 320 bytes", ready)
	}
}

func TestHiddenAndPartialMakeSkip(t *testing.T) {
	for name, want := range map[string][2]bool{
		".DS_Store": {true, false}, "a.mkv.part": {false, true}, ".x.tmp": {true, true}, "a.mkv": {false, false},
	} {
		if Hidden(name) != want[0] || Partial(name) != want[1] || skip(name) != (want[0] || want[1]) {
			t.Errorf("%s: Hidden %v, Partial %v, skip %v", name, Hidden(name), Partial(name), skip(name))
		}
	}
}
