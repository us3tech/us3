package sevenz

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"golang.org/x/text/unicode/norm"
)

func writeTree(t *testing.T, root string, files map[string][]byte, dirs ...string) {
	t.Helper()
	for p, d := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, d, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func readVia(t *testing.T, open OpenFunc, p string) []byte {
	t.Helper()
	f, err := open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestScanFindsFilesAndEmptyFolders(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string][]byte{"a/b.txt": []byte("hello"), "c": nil}, "empty", "a/inner")
	tree, err := ScanDir(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{{Path: "a/inner", Dir: true}, {Path: "c"}, {Path: "empty", Dir: true}, {Path: "a/b.txt", Size: 5}}
	if !slices.Equal(tree.Entries, want) {
		t.Errorf("entries %v, want %v", tree.Entries, want)
	}
	if got := string(readVia(t, tree.Open, "a/b.txt")); got != "hello" {
		t.Errorf("Open read %q", got)
	}
}

func TestScanSkipsSymlinks(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string][]byte{"real.txt": []byte("x")}, "onlylink")
	if err := os.Symlink("real.txt", filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../real.txt", filepath.Join(root, "onlylink", "l")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".", filepath.Join(root, "loop")); err != nil {
		t.Fatal(err)
	}
	tree, err := ScanDir(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{{Path: "onlylink", Dir: true}, {Path: "real.txt", Size: 1}}
	if !slices.Equal(tree.Entries, want) {
		t.Errorf("entries %v, want %v", tree.Entries, want)
	}
	if skipped := []string{"link.txt", "loop", "onlylink/l"}; !slices.Equal(tree.Skipped, skipped) {
		t.Errorf("skipped %v, want %v", tree.Skipped, skipped)
	}
}

func TestScanNormalizesNFD(t *testing.T) {
	root := t.TempDir()
	nfd := norm.NFD.String("Bär/Äpfel.txt")
	nfc := norm.NFC.String(nfd)
	if nfd == nfc {
		t.Fatal("test name has no decomposed form")
	}
	writeTree(t, root, map[string][]byte{nfd: []byte("inhalt")})
	tree, err := ScanDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Entries) != 1 || tree.Entries[0].Path != nfc {
		t.Fatalf("entries %v, want one entry %q", tree.Entries, nfc)
	}
	if got := string(readVia(t, tree.Open, nfc)); got != "inhalt" {
		t.Errorf("Open read %q", got)
	}
}

// Many file systems fold the two spellings into one name, so the collision
// is built in memory.
func TestScanRejectsNFCCollision(t *testing.T) {
	for name, fsys := range map[string]fstest.MapFS{
		"files": {
			norm.NFD.String("ä.txt"): {Data: []byte("1")},
			norm.NFC.String("ä.txt"): {Data: []byte("2")},
		},
		"folders": {
			norm.NFD.String("ä") + "/x": {Data: []byte("1")},
			norm.NFC.String("ä") + "/y": {Data: []byte("2")},
		},
	} {
		if _, err := scanFS(fsys, nil); err == nil {
			t.Errorf("%s: two names equal after NFC were accepted", name)
		}
	}
}

func TestScanSkipsSpecialFiles(t *testing.T) {
	fsys := fstest.MapFS{
		"a.txt":   {Data: []byte("1")},
		"pipe":    {Mode: fs.ModeNamedPipe},
		"d/sock":  {Mode: fs.ModeSocket},
		"d/dev":   {Mode: fs.ModeDevice},
		"e/x.lnk": {Mode: fs.ModeSymlink, Data: []byte("a.txt")},
	}
	tree, err := scanFS(fsys, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{{Path: "d", Dir: true}, {Path: "e", Dir: true}, {Path: "a.txt", Size: 1}}
	if !slices.Equal(tree.Entries, want) {
		t.Errorf("entries %v, want %v", tree.Entries, want)
	}
	if skipped := []string{"d/dev", "d/sock", "e/x.lnk", "pipe"}; !slices.Equal(tree.Skipped, skipped) {
		t.Errorf("skipped %v, want %v", tree.Skipped, skipped)
	}
}

func TestScanFailsWhereArrangeFails(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string][]byte{"empty.txt": nil}, "dir")
	if _, err := ScanDir(root); err == nil {
		t.Error("a folder without content was accepted")
	}
	if _, err := ScanDir(filepath.Join(root, "empty.txt")); err == nil {
		t.Error("ScanDir accepted a file")
	}
}

func TestScanFileIsOneEntry(t *testing.T) {
	root := t.TempDir()
	nfd := norm.NFD.String("Übersicht.mkv")
	writeTree(t, root, map[string][]byte{nfd: []byte("film")})
	tree, err := ScanFile(filepath.Join(root, nfd))
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{{Path: norm.NFC.String(nfd), Size: 4}}
	if !slices.Equal(tree.Entries, want) {
		t.Fatalf("entries %v, want %v", tree.Entries, want)
	}
	if got := string(readVia(t, tree.Open, want[0].Path)); got != "film" {
		t.Errorf("Open read %q", got)
	}
	if _, err := tree.Open("other"); err == nil {
		t.Error("Open accepted a path that is not the entry")
	}
	if _, err := ScanFile(root); err == nil {
		t.Error("ScanFile accepted a folder")
	}
}

// The caller's filter leaves entries out like links: listed in Skipped,
// a skipped folder not walked, and a folder left with only skipped entries
// counts as empty.
func TestScanDirFuncSkips(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string][]byte{
		"film.mkv":         []byte("film"),
		".DS_Store":        []byte("x"),
		"Subs/._de.srt":    []byte("x"),
		"Subs/de.srt":      []byte("Hallo"),
		".git/config":      []byte("x"),
		"Only/.hidden.txt": []byte("x"),
	})
	var seen []string
	tree, err := ScanDirFunc(root, func(rel string, d fs.DirEntry) bool {
		seen = append(seen, rel)
		return d.Name()[0] == '.'
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{{Path: "Only", Dir: true}, {Path: "film.mkv", Size: 4}, {Path: "Subs/de.srt", Size: 5}}
	if !slices.Equal(tree.Entries, want) {
		t.Errorf("entries %v, want %v", tree.Entries, want)
	}
	if skipped := []string{".DS_Store", ".git", "Only/.hidden.txt", "Subs/._de.srt"}; !slices.Equal(tree.Skipped, skipped) {
		t.Errorf("skipped %v, want %v", tree.Skipped, skipped)
	}
	if slices.Contains(seen, ".git/config") {
		t.Error("the filter was asked about an entry below a skipped folder")
	}
	plain, err := ScanDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.Skipped) != 0 || len(plain.Entries) != 6 {
		t.Errorf("ScanDir without a filter: entries %v, skipped %v", plain.Entries, plain.Skipped)
	}
}
