package sevenz

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/token"
)

// The counter-check for the writer is 7-Zip itself (Spec §13): it must test,
// list and extract the stream with the password, and refuse it without.

func lookup7zz(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("7-Zip counter-check does not run under -short")
	}
	p, err := exec.LookPath("7zz")
	if err != nil {
		t.Skip("7zz not found, skipping the counter-check")
	}
	return p
}

// referenceTree is the folder of the plan: a film with subtitles, an empty
// file, an empty folder and non-ASCII names.
func referenceTree(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "src")
	writeTree(t, root, map[string][]byte{
		"film.mkv":       randomBytes(3<<20, 21),
		"film.nfo":       []byte("Ein Film.\n"),
		"Subs/de.srt":    randomBytes(1500, 22),
		"Subs/en.srt":    randomBytes(1499, 23),
		"leer.txt":       nil,
		"Ünïcödé/日本.txt": []byte("こんにちは\n"),
	}, "Extras")
	return root
}

type archive struct {
	path     string
	password string
	tree     *Tree
}

// buildArchive writes the tree as a stream with a fresh version 2 token.
func buildArchive(t *testing.T, tree *Tree) archive {
	t.Helper()
	return buildTampered(t, tree, nil)
}

func buildTampered(t *testing.T, tree *Tree, tm *tamper) archive {
	t.Helper()
	tok, err := token.NewV2(1, 384, 10)
	if err != nil {
		t.Fatal(err)
	}
	l, err := NewLayout(tree.Entries, KeysOf(tok))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "stream.7z")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := write(f, l, tree.Open, tm); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return archive{path: path, password: tok.Password(), tree: tree}
}

func scanned(t *testing.T, root string) *Tree {
	t.Helper()
	tree, err := ScanDir(root)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func run7zz(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(lookup7zz(t), args...)
	cmd.Stdin = strings.NewReader("") // a password prompt must fail, not hang
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestSevenZipTestsTheArchive(t *testing.T) {
	lookup7zz(t)
	a := buildArchive(t, scanned(t, referenceTree(t)))
	out, err := run7zz(t, "t", "-p"+a.password, a.path)
	if err != nil {
		t.Fatalf("7zz t failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Everything is Ok") {
		t.Errorf("no %q:\n%s", "Everything is Ok", out)
	}
}

func TestSevenZipExtractsTheSameTree(t *testing.T) {
	lookup7zz(t)
	root := referenceTree(t)
	a := buildArchive(t, scanned(t, root))
	dst := filepath.Join(t.TempDir(), "out")
	out, err := run7zz(t, "x", "-p"+a.password, "-o"+dst, a.path)
	if err != nil {
		t.Fatalf("7zz x failed: %v\n%s", err, out)
	}
	want, got := snapshot(t, root), snapshot(t, dst)
	for p, w := range want {
		g, ok := got[p]
		switch {
		case !ok:
			t.Errorf("%s is missing after extraction", p)
		case g != w:
			t.Errorf("%s differs after extraction", p)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s was extracted but is not in the source", p)
		}
	}
	if len(want) != 9 {
		t.Errorf("source snapshot has %d paths, want 9", len(want))
	}
}

// snapshot maps every path below root to "dir" or the file's content.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	m := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			m[filepath.ToSlash(rel)] = "dir"
			return nil
		}
		b, err := os.ReadFile(p)
		m[filepath.ToSlash(rel)] = "file:" + string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSevenZipRejectsAWrongPassword(t *testing.T) {
	lookup7zz(t)
	a := buildArchive(t, scanned(t, referenceTree(t)))
	if out, err := run7zz(t, "t", "-pwrong", a.path); err == nil {
		t.Errorf("7zz accepted a wrong password:\n%s", out)
	}
}

// "Copy" means no compression: the folder of Spec §13.4 has 7zAES as its only
// coder, which 7-Zip lists as "7zAES:19" (as measured in docs/spike-7z.md).
func TestSevenZipSeesCopyAnd7zAES(t *testing.T) {
	lookup7zz(t)
	a := buildArchive(t, scanned(t, referenceTree(t)))
	out, err := run7zz(t, "l", "-slt", "-p"+a.password, a.path)
	if err != nil {
		t.Fatalf("7zz l failed: %v\n%s", err, out)
	}
	items := listItems(out)
	if len(items) != len(a.tree.Entries) {
		t.Fatalf("7zz lists %d items, want %d:\n%s", len(items), len(a.tree.Entries), out)
	}
	block := 0
	for i, e := range a.tree.Entries {
		it := items[i]
		if it["Path"] != filepath.FromSlash(e.Path) {
			t.Errorf("item %d is %q, want %q", i, it["Path"], e.Path)
		}
		if it["Size"] != strconv.FormatInt(e.Size, 10) {
			t.Errorf("%s: Size = %q, want %d", e.Path, it["Size"], e.Size)
		}
		if e.Size == 0 {
			continue
		}
		if it["Method"] != "7zAES:19" {
			t.Errorf("%s: Method = %q, want %q", e.Path, it["Method"], "7zAES:19")
		}
		if it["Block"] != strconv.Itoa(block) {
			t.Errorf("%s: Block = %q, want %d", e.Path, it["Block"], block)
		}
		block++
	}
	for _, line := range []string{"Solid = +", "Modified = 2", "Attributes = "} {
		if strings.Contains(out, line) {
			t.Errorf("listing contains %q:\n%s", line, out)
		}
	}
}

// listItems parses the per-item blocks of 7zz l -slt, which follow the
// "----------" line and are separated by blank lines.
func listItems(out string) []map[string]string {
	_, body, ok := strings.Cut(out, "\n----------\n")
	if !ok {
		return nil
	}
	var items []map[string]string
	for block := range strings.SplitSeq(body, "\n\n") {
		it := map[string]string{}
		for line := range strings.Lines(block) {
			if k, v, ok := strings.Cut(strings.TrimRight(line, "\r\n"), " = "); ok {
				it[k] = v
			}
		}
		if it["Path"] != "" {
			items = append(items, it)
		}
	}
	return items
}

func TestSevenZipListsNothingWithoutPassword(t *testing.T) {
	lookup7zz(t)
	a := buildArchive(t, scanned(t, referenceTree(t)))
	out, err := run7zz(t, "l", a.path)
	if err == nil {
		t.Errorf("7zz listed the archive without a password:\n%s", out)
	}
	if strings.Contains(out, "film") {
		t.Errorf("a name leaked without the password:\n%s", out)
	}
}

func TestSevenZipAccepts230Files(t *testing.T) {
	lookup7zz(t)
	root := filepath.Join(t.TempDir(), "many")
	files := map[string][]byte{}
	for i := range 230 {
		files[fmt.Sprintf("Disc %d/Track %03d.mp3", i%3, i)] = randomBytes(100+i*7, uint64(i))
	}
	writeTree(t, root, files)
	a := buildArchive(t, scanned(t, root))
	out, err := run7zz(t, "t", "-p"+a.password, a.path)
	if err != nil || !strings.Contains(out, "Everything is Ok") {
		t.Fatalf("7zz t failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Files: 230") {
		t.Errorf("7zz does not count 230 files:\n%s", out)
	}
}

func TestSevenZipAcceptsASingleFile(t *testing.T) {
	lookup7zz(t)
	dir := t.TempDir()
	content := randomBytes(70_001, 99)
	src := filepath.Join(dir, "Einzelfilm.mkv")
	if err := os.WriteFile(src, content, 0o644); err != nil {
		t.Fatal(err)
	}
	tree, err := ScanFile(src)
	if err != nil {
		t.Fatal(err)
	}
	a := buildArchive(t, tree)
	dst := filepath.Join(t.TempDir(), "out")
	if out, err := run7zz(t, "x", "-p"+a.password, "-o"+dst, a.path); err != nil {
		t.Fatalf("7zz x failed: %v\n%s", err, out)
	}
	got, err := os.ReadFile(filepath.Join(dst, "Einzelfilm.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Error("extracted file differs from the source")
	}
}

// Without an empty SubStreamsInfo, 7-Zip would pass both of these (Spec §13.4).
func TestSevenZipDetectsAWrongCRC(t *testing.T) {
	lookup7zz(t)
	a := buildTampered(t, scanned(t, referenceTree(t)), &tamper{crcs: func(c []uint32) { c[1] ^= 1 }})
	if out, err := run7zz(t, "t", "-p"+a.password, a.path); err == nil {
		t.Errorf("7zz accepted a wrong CRC:\n%s", out)
	}
}

func TestSevenZipDetectsAWrongIV(t *testing.T) {
	lookup7zz(t)
	a := buildTampered(t, scanned(t, referenceTree(t)), &tamper{iv: func(k uint64, iv []byte) []byte {
		if k == 2 {
			iv = bytes.Clone(iv)
			iv[0] ^= 1
		}
		return iv
	}})
	if out, err := run7zz(t, "t", "-p"+a.password, a.path); err == nil {
		t.Errorf("7zz accepted a file encrypted under the wrong IV:\n%s", out)
	}
}
