package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/token"
)

func folderLink(t *testing.T, title string) Link {
	t.Helper()
	tok, err := token.NewV2(1_000_000, 128, 10)
	if err != nil {
		t.Fatal(err)
	}
	return Link{Title: title, Token: tok}
}

// A version 2 link is an entry like any other; its path is the title,
// without an extension (Spec §13.8).
func TestAFolderLinkIsAccepted(t *testing.T) {
	l, err := ParseLink(folderLink(t, "Series/Season 1").String())
	if err != nil {
		t.Fatal(err)
	}
	if l.Path() != "Series/Season 1" {
		t.Errorf("path %q, want the title", l.Path())
	}
}

func TestAppendAddsAFolderLink(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library")
	l := folderLink(t, "Season 1")
	if _, added, err := Append(path, l); err != nil || !added {
		t.Fatalf("added %v, err %v; want the line added", added, err)
	}
	if _, added, err := Append(path, l); err != nil || added {
		t.Errorf("second click: added %v, err %v; want it already there", added, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(data)) != l.String() {
		t.Errorf("the file holds %q, %v; want the one link", data, err)
	}
}

func TestALibraryWithAFolderLineListsItAsAnEntry(t *testing.T) {
	text := strings.Join([]string{
		line(t, "Film A"),
		folderLink(t, "Season 1").String(),
		line(t, "Film B"),
	}, "\n")
	root, problems := Build(strings.NewReader(text))
	if got := strings.Join(names(root), ","); got != "Film A.mkv,Film B.mkv,Season 1" {
		t.Errorf("root holds %s, want both films and the folder entry", got)
	}
	if season := root.child("Season 1"); season == nil || season.IsDir() || season.Entry.Line != 2 {
		t.Errorf("Season 1 is %+v, want the entry of line 2", season)
	}
	if len(problems) != 0 {
		t.Errorf("problems %v, want none", problems)
	}
}
