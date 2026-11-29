package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func line(t *testing.T, title string) string {
	return Link{Title: title, Token: newToken(t)}.String()
}

func names(n *Node) []string {
	var out []string
	for _, c := range n.Children {
		out = append(out, c.Name)
	}
	return out
}

func TestBuildsTreeFromLines(t *testing.T) {
	text := strings.Join([]string{
		"# my library",
		"",
		line(t, "Series/Sintel/S01E02"),
		line(t, "Mountain.Hike.2026.1080p"),
		"nzblnk:?t=Broken&h=us3notatoken",
		line(t, "Series/Sintel/S01E01"),
	}, "\n")
	root, problems := Build(strings.NewReader(text))

	if got := strings.Join(names(root), ","); got != "Mountain.Hike.2026.1080p.mkv,Series" {
		t.Errorf("root holds %s", got)
	}
	chernobyl := root.child("Series").child("Sintel")
	if got := strings.Join(names(chernobyl), ","); got != "S01E01.mkv,S01E02.mkv" {
		t.Errorf("Sintel holds %s, want sorted episodes", got)
	}
	if len(problems) != 1 || problems[0].Line != 5 {
		t.Errorf("problems %v, want one on line 5", problems)
	}
}

func TestDuplicatePathKeepsTheFirst(t *testing.T) {
	text := line(t, "Mountain Hike") + "\n" + line(t, "Mountain Hike")
	root, problems := Build(strings.NewReader(text))
	if len(root.Children) != 1 || root.Children[0].Entry.Line != 1 {
		t.Errorf("tree %v, want the entry from line 1", names(root))
	}
	if len(problems) != 1 || problems[0].Line != 2 {
		t.Errorf("problems %v, want one on line 2", problems)
	}
}

func TestFileAndFolderOfTheSameNameClash(t *testing.T) {
	text := line(t, "A") + "\n" + line(t, "A.mkv/B")
	_, problems := Build(strings.NewReader(text))
	if len(problems) != 1 || problems[0].Line != 2 {
		t.Errorf("problems %v, want one on line 2", problems)
	}
}

func TestMissingFileIsAnEmptyLibrary(t *testing.T) {
	l := Open(filepath.Join(t.TempDir(), "library"))
	if _, err := l.Refresh(); err != nil {
		t.Fatal(err)
	}
	root, ok := l.Lookup("/")
	if !ok || !root.IsDir() || len(root.Children) != 0 {
		t.Error("missing file did not give an empty root")
	}
}

func TestRefreshRereadsOnlyAfterAChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library")
	first := line(t, "Old")
	if err := os.WriteFile(path, []byte(first), 0o600); err != nil {
		t.Fatal(err)
	}
	l := Open(path)
	if _, err := l.Refresh(); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-time.Hour).Truncate(time.Second)
	os.Chtimes(path, stamp, stamp)
	l.Refresh()

	// Same size, same mtime: not read again, so the old tree stays.
	same := strings.Replace(first, "t=Old", "t=New", 1)
	os.WriteFile(path, []byte(same), 0o600)
	os.Chtimes(path, stamp, stamp)
	if _, err := l.Refresh(); err != nil {
		t.Fatal(err)
	}
	if _, ok := l.Lookup("Old.mkv"); !ok {
		t.Fatal("reread although nothing about the file changed")
	}

	later := stamp.Add(time.Minute)
	os.Chtimes(path, later, later)
	if _, err := l.Refresh(); err != nil {
		t.Fatal(err)
	}
	if _, ok := l.Lookup("New.mkv"); !ok {
		t.Error("changed file not reread")
	}
	if !l.ModTime().Equal(later) {
		t.Errorf("mod time %v, want %v", l.ModTime(), later)
	}
}

func TestDirHonorsTheConfigDirOverride(t *testing.T) {
	t.Setenv("US3_CONFIG_DIR", "/tmp/us3-config-override")
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if dir != "/tmp/us3-config-override" {
		t.Errorf("Dir() = %q, want the override unchanged", dir)
	}

	t.Setenv("US3_CONFIG_DIR", "")
	dir, err = Dir()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(dir) != "us3" {
		t.Errorf("Dir() = %q, want it to end in us3", dir)
	}
}

func TestLookupCleansPaths(t *testing.T) {
	root, _ := Build(strings.NewReader(line(t, "Series/Sintel/S01E01")))
	l := &Library{root: root, loaded: true}
	for _, name := range []string{"/Series/../Series/Sintel/", "Series/Sintel", "/Series/Sintel/S01E01.mkv"} {
		if _, ok := l.Lookup(name); !ok {
			t.Errorf("%q not found", name)
		}
	}
	if _, ok := l.Lookup("/Series/Nope"); ok {
		t.Error("found something that is not there")
	}
}
