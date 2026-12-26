//go:build manual

package upload

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/us3tech/us3/internal/shared/nzb"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/token"
)

// exportSpool keeps every posted article whole, headers included, so a
// stand-in news server can hand it to a classic downloader unchanged.
type exportSpool struct {
	mu   sync.Mutex
	arts map[string]string // message ID → article
}

func (s *exportSpool) conn() (Articles, error) { return &exportConn{s: s}, nil }

type exportConn struct{ s *exportSpool }

func (c *exportConn) Close() error { return nil }

func (c *exportConn) Post(article string) (string, error) {
	head, _, ok := strings.Cut(article, "\r\n\r\n")
	if !ok {
		return "", fmt.Errorf("article has no blank line separator")
	}
	var id string
	for _, l := range strings.Split(head, "\r\n") {
		if v, ok := strings.CutPrefix(l, "Message-ID: "); ok {
			id = v
		}
	}
	if id == "" {
		return "", fmt.Errorf("article has no Message-ID")
	}
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	c.s.arts[id] = article
	return "", nil
}

// exportMarker marks a folder TestExportV2ForDownloaders wrote.
const exportMarker = ".us3-export"

// TestExportV2ForDownloaders writes a version 2 upload to US3_EXPORT_DIR as
// a classic downloader would see it: the source folder (src/), every
// generation 0 article (articles/, listed in manifest.json) and the NZB with
// the password. Nothing is posted; a stand-in news server serves the files.
// The second copies of the directory segments are written too but listed
// apart (dir_copies), as the NZB leaves them out (Spec §13.7); turbine's
// acceptance test (internal/turbine/web) serves them, a downloader does not
// need them. US3_EXPORT_SRC names a folder to upload instead of the
// generated one. manifest.json carries the token for a reader.
//
//	US3_EXPORT_DIR=/abs/dir go test -tags manual -run TestExportV2ForDownloaders ./internal/pumpwerk/upload
func TestExportV2ForDownloaders(t *testing.T) {
	out := os.Getenv("US3_EXPORT_DIR")
	if out == "" {
		t.Skip("US3_EXPORT_DIR not set")
	}
	if !filepath.IsAbs(out) {
		t.Fatalf("US3_EXPORT_DIR %q is not absolute", out)
	}
	own := os.Getenv("US3_EXPORT_SRC")
	if own != "" && (!filepath.IsAbs(own) || !outside(out, own)) {
		t.Fatalf("US3_EXPORT_SRC %q must be absolute and outside US3_EXPORT_DIR, which is cleared", own)
	}
	// Cleared only when it is empty or an earlier export: a mistyped
	// variable must not cost someone's folder, nor someone's file.
	if fi, err := os.Lstat(out); err == nil && !fi.IsDir() {
		t.Fatalf("US3_EXPORT_DIR %q is not a folder; refusing to remove it", out)
	}
	marker := filepath.Join(out, exportMarker)
	if list, err := os.ReadDir(out); err == nil && len(list) > 0 {
		if _, err := os.Stat(marker); err != nil {
			t.Fatalf("US3_EXPORT_DIR %q holds files but no %s; refusing to clear it", out, exportMarker)
		}
	}
	if err := os.RemoveAll(out); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(out, "src")
	if own != "" {
		src = own
	} else {
		writeExportSource(t, src)
	}

	tree := scanFolder(t, src)
	size, err := sevenz.StreamSize(tree.Entries)
	if err != nil {
		t.Fatal(err)
	}
	// Block size and recovery as in the default configuration.
	tok, err := token.NewV2(uint64(size), 375, 10)
	if err != nil {
		t.Fatal(err)
	}
	sp := &exportSpool{arts: map[string]string{}}
	o := Options{Token: tok, Tree: tree, Group: "alt.binaries.test",
		From: "probe@example.invalid", Workers: 4, Retries: -1, Poster: sp.conn}
	res, err := Run(context.Background(), nil, o)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	type entry struct {
		ID   string `json:"id"`
		File string `json:"file"`
	}
	manifest := struct {
		Name       string  `json:"name"`
		Password   string  `json:"password"`
		Token      string  `json:"token"`
		StreamSize int64   `json:"stream_size"`
		Data       []entry `json:"data"`
		DirCopies  []entry `json:"dir_copies"`
		PAR2       []entry `json:"par2"`
	}{Name: tok.ArticleName(), Password: tok.Password(), Token: tok.String(), StreamSize: size}
	dir := filepath.Join(out, "articles")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	put := func(id, file string) entry {
		a, ok := sp.arts[id]
		if !ok {
			t.Fatalf("article %s was not posted", id)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(a), 0o644); err != nil {
			t.Fatal(err)
		}
		return entry{ID: strings.Trim(id, "<>"), File: file}
	}
	for i := 0; i < res.Segments; i++ {
		manifest.Data = append(manifest.Data,
			put(tok.SegmentID(uint64(i), 0), fmt.Sprintf("d%05d.art", i)))
	}
	for i := 0; i < res.Segments; i++ {
		if id := tok.SegmentID(uint64(i), 1); sp.arts[id] != "" {
			manifest.DirCopies = append(manifest.DirCopies, put(id, fmt.Sprintf("c%05d.art", i)))
		}
	}
	if len(manifest.DirCopies) != res.DirCopies {
		t.Errorf("%d directory copies found, the upload reports %d", len(manifest.DirCopies), res.DirCopies)
	}
	for j := 0; j < res.PAR2Parts; j++ {
		manifest.PAR2 = append(manifest.PAR2,
			put(tok.PAR2ID(uint64(j), 0), fmt.Sprintf("p%05d.art", j)))
	}
	if got, want := len(sp.arts), res.Segments+res.DirCopies+res.PAR2Parts; got != want {
		t.Errorf("%d articles posted, want %d", got, want)
	}
	mj, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "manifest.json"), mj, 0o644); err != nil {
		t.Fatal(err)
	}

	var doc bytes.Buffer
	if err := nzb.Write(&doc, tok, nzb.Options{Group: "alt.binaries.test",
		Poster: "probe@example.invalid", Name: tok.ArticleName(), WithPassword: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "Bergwanderung.nzb"), doc.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("stream %d bytes, %d data articles (+%d directory copies, not in the NZB), %d PAR2 articles, %s",
		tok.StreamSize(), res.Segments, res.DirCopies, res.PAR2Parts, tok.ArticleName())
}

// outside reports whether p lies outside dir, links resolved as far as the
// paths exist. "..foo" is a name inside dir, not a way out of it.
func outside(dir, p string) bool {
	rel, err := filepath.Rel(resolved(dir), resolved(p))
	return err == nil && (rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// resolved resolves links in the longest part of p that exists: a folder
// still to be created under a linked one (/var on macOS) must compare
// equal to its own parent resolved.
func resolved(p string) string {
	p = filepath.Clean(p)
	for rest := ""; ; {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

// writeExportSource is the folder the earlier runs of docs/spike-7z.md used:
// a random 30 MiB "video" with an NFO, two subtitles, an empty file, an
// empty folder and a non-ASCII name.
func writeExportSource(t *testing.T, src string) {
	t.Helper()
	film := make([]byte, 30<<20)
	rand.New(rand.NewSource(12)).Read(film)
	files := map[string][]byte{
		"Bergwanderung.mkv":         film,
		"Bergwanderung.nfo":         []byte("US3 v2: folder upload from the Go writer\n"),
		"Subs/Bergwanderung.de.srt": []byte("1\n00:00:01,000 --> 00:00:02,000\nHallo\n"),
		"Subs/Bergwanderung.en.srt": []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"),
		"leer.txt":                  nil,
		"Übersicht – Größe.txt":     []byte("Gipfel: 2962 m\n"),
	}
	for p, b := range files {
		full := filepath.Join(src, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(src, "Extras"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestOutsideIsExact(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{
		filepath.Join(dir, "src"):          false,
		filepath.Join(dir, "..src"):        false,
		dir:                                false,
		filepath.Join(link, "src"):         false,
		filepath.Dir(dir):                  true,
		filepath.Join(dir+"-other", "src"): true,
	} {
		if got := outside(dir, p); got != want {
			t.Errorf("outside(%q, %q) = %v, want %v", dir, p, got, want)
		}
	}
}
