//go:build linux

package mount

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/source/sourcetest"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/pool"
	"github.com/us3tech/us3/internal/turbine/shelf"
)

const movie = "Mountain.Hike.2026.1080p"

// libTime only moves forward. Tests in this package do not run in parallel.
var libTime = time.Now()

type fixture struct {
	dir     string // the mount point
	libPath string
	news    *nntptest.Server
	tok     token.Token
	data    []byte
	dials   *atomic.Int32
}

func writeLibrary(t *testing.T, path string, links ...library.Link) {
	t.Helper()
	lines := []string{"# test library"}
	for _, l := range links {
		lines = append(lines, l.String())
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Library.Refresh keys on size and mtime, and a re-pointed title keeps
	// the file's size; every write gets a later time than the one before.
	libTime = libTime.Add(time.Minute)
	later := libTime
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

func appendLink(t *testing.T, path string, link library.Link) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(link.String() + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	libTime = libTime.Add(time.Minute)
	if err := os.Chtimes(path, libTime, libTime); err != nil {
		t.Fatal(err)
	}
}

// newFixture mounts a library of links; nil means the movie and one
// episode on the uploaded stream, an empty slice no library file at all.
func newFixture(t *testing.T, size int, links []library.Link) *fixture {
	t.Helper()
	requireFUSE(t)
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	data := sourcetest.Data(size, 1)
	tok := sourcetest.Upload(t, news, data, "mkv")

	libPath := filepath.Join(t.TempDir(), "library")
	if links == nil {
		links = []library.Link{
			{Title: movie, Token: tok},
			{Title: "Series/Sintel/S01E01", Token: tok},
		}
	}
	if len(links) > 0 {
		writeLibrary(t, libPath, links...)
	}

	dials := &atomic.Int32{}
	p := pool.New(func() (*nntp.Conn, error) {
		dials.Add(1)
		return news.Dial()
	}, 4, time.Minute)
	t.Cleanup(func() { p.Close() })

	dir := t.TempDir()
	srv, err := Mount(dir, shelf.New(library.Open(libPath), shelf.Pooled(p, 4)))
	if err != nil {
		t.Fatal(err)
	}
	// Registered after TempDir, so it runs before the folder is removed.
	t.Cleanup(func() { srv.Unmount() })
	return &fixture{dir, libPath, news, tok, data, dials}
}

// Plex rescans its libraries all the time. A scan that fetched articles
// would be a download per title per scan (docs/fuse-design.md §5).
func TestScanningTheMountDoesNotTouchUsenet(t *testing.T) {
	f := newFixture(t, 700_000, nil)

	entries, err := os.ReadDir(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != movie+".mkv,Series" {
		t.Errorf("root lists %v", names)
	}

	fi, err := os.Stat(filepath.Join(f.dir, movie+".mkv"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != 700_000 || fi.Mode() != 0o444 {
		t.Errorf("file: size %d, mode %v", fi.Size(), fi.Mode())
	}
	if !fi.ModTime().Equal(time.Unix(int64(f.tok.Created), 0)) {
		t.Errorf("file time %v, want the token's", fi.ModTime())
	}
	st := fi.Sys().(*syscall.Stat_t)
	if st.Nlink != 1 || st.Uid != uint32(os.Getuid()) {
		t.Errorf("nlink %d, uid %d", st.Nlink, st.Uid)
	}

	di, err := os.Stat(filepath.Join(f.dir, "Series"))
	if err != nil {
		t.Fatal(err)
	}
	if !di.IsDir() || di.Mode().Perm() != 0o555 {
		t.Errorf("folder mode %v", di.Mode())
	}
	if _, err := os.Stat(filepath.Join(f.dir, "Series/Sintel/S01E01.mkv")); err != nil {
		t.Error(err)
	}
	for _, probe := range []string{".grab", "@eaDir", "Series/.plexignore"} {
		if _, err := os.Stat(filepath.Join(f.dir, probe)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stat %s: %v, want not exist", probe, err)
		}
	}

	if n := f.dials.Load(); n != 0 {
		t.Errorf("scanning dialled %d connections, want none", n)
	}
}

func TestTheMountIsReadOnly(t *testing.T) {
	f := newFixture(t, 300_000, nil)
	file := filepath.Join(f.dir, movie+".mkv")

	if _, err := os.OpenFile(file, os.O_WRONLY, 0); !errors.Is(err, syscall.EROFS) {
		t.Errorf("open for writing: %v, want EROFS", err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "new.mkv"), nil, 0o644); !errors.Is(err, syscall.EROFS) {
		t.Errorf("create: %v, want EROFS", err)
	}
	if err := os.Mkdir(filepath.Join(f.dir, "Films"), 0o755); !errors.Is(err, syscall.EROFS) {
		t.Errorf("mkdir: %v, want EROFS", err)
	}
	if err := os.Remove(file); !errors.Is(err, syscall.EROFS) {
		t.Errorf("remove: %v, want EROFS", err)
	}
}

// eventually retries until the folder timeout has passed.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * dirTimeout)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within %v", what, 3*dirTimeout)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestNewLinksShowWithoutRestart(t *testing.T) {
	f := newFixture(t, 300_000, nil)
	os.ReadDir(filepath.Join(f.dir, "Series/Sintel"))

	appendLink(t, f.libPath, library.Link{Title: "Series/Sintel/S01E02", Token: f.tok})

	eventually(t, "S01E02 appears", func() bool {
		_, err := os.Stat(filepath.Join(f.dir, "Series/Sintel/S01E02.mkv"))
		return err == nil
	})
}

func TestFilesKeepTheirInodeAcrossRereads(t *testing.T) {
	f := newFixture(t, 300_000, nil)
	file := filepath.Join(f.dir, movie+".mkv")
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}

	appendLink(t, f.libPath, library.Link{Title: "Late Addition", Token: f.tok})
	eventually(t, "the reread", func() bool {
		_, err := os.Stat(filepath.Join(f.dir, "Late Addition.mkv"))
		return err == nil
	})

	// The kernel would otherwise still answer the second stat from its
	// dentry/attribute cache (dirTimeout/fileTimeout), never calling back
	// into dirNode.Lookup — which is the point of this test.
	time.Sleep(dirTimeout + 100*time.Millisecond)

	after, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	a := before.Sys().(*syscall.Stat_t).Ino
	b := after.Sys().(*syscall.Stat_t).Ino
	if a != b {
		t.Errorf("inode changed from %d to %d on a reread", a, b)
	}
}

// Review focus 2: the same title re-pointed to another link is another
// file. Reusing the old inode would let the page cache serve the old bytes.
func TestRepointedTitleIsAnotherFile(t *testing.T) {
	f := newFixture(t, 300_000, nil)
	file := filepath.Join(f.dir, movie+".mkv")
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}

	other := sourcetest.Upload(t, f.news, sourcetest.Data(200_000, 2), "mkv")
	writeLibrary(t, f.libPath, library.Link{Title: movie, Token: other})

	eventually(t, "the new size", func() bool {
		fi, err := os.Stat(file)
		return err == nil && fi.Size() == 200_000
	})
	after, _ := os.Stat(file)
	if before.Sys().(*syscall.Stat_t).Ino == after.Sys().(*syscall.Stat_t).Ino {
		t.Error("a re-pointed title kept its inode")
	}
}

// Review focus 5: before the first link there is no library file, and
// that is an empty library, not a failure.
func TestMissingLibraryIsAnEmptyMount(t *testing.T) {
	f := newFixture(t, 300_000, []library.Link{})

	entries, err := os.ReadDir(f.dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("root: %v, %d entries — want an empty folder", err, len(entries))
	}

	appendLink(t, f.libPath, library.Link{Title: "First", Token: f.tok})
	eventually(t, "the first entry", func() bool {
		_, err := os.Stat(filepath.Join(f.dir, "First.mkv"))
		return err == nil
	})
}

// archiveRoot is the root of a library holding the version 2 entry "Film",
// on a node tree without a kernel behind it.
func archiveRoot(t *testing.T) (*dirNode, map[string][]byte, *nntptest.Server, token.Token) {
	t.Helper()
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	files := map[string][]byte{
		"film.mkv":    sourcetest.Data(300_000, 7),
		"film.nfo":    []byte("A film.\n"),
		"Subs/de.srt": []byte("1\n00:00:01,000 --> 00:00:02,000\nHallo\n"),
		"Subs/en.srt": []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"),
	}
	film := sourcetest.UploadV2(t, news, files, []string{"Extras"})
	libPath := filepath.Join(t.TempDir(), "library")
	writeLibrary(t, libPath, library.Link{Title: "Film", Token: film})
	p := pool.New(news.Dial, 4, time.Minute)
	t.Cleanup(func() { p.Close() })
	root := &dirNode{sh: shelf.New(library.Open(libPath), shelf.Pooled(p, 0))}
	fs.NewNodeFS(root, &fs.Options{})
	return root, files, news, film
}

func lookup(t *testing.T, d *dirNode, name string) (*fs.Inode, fuse.EntryOut) {
	t.Helper()
	var out fuse.EntryOut
	in, errno := d.Lookup(context.Background(), name, &out)
	if errno != 0 {
		t.Fatalf("Lookup(%s/%s): %v", d.path, name, errno)
	}
	return in, out
}

func readdir(t *testing.T, d *dirNode) []fuse.DirEntry {
	t.Helper()
	ds, errno := d.Readdir(context.Background())
	if errno != 0 {
		t.Fatalf("Readdir(%s): %v", d.path, errno)
	}
	var out []fuse.DirEntry
	for ds.HasNext() {
		e, errno := ds.Next()
		if errno != 0 {
			t.Fatal(errno)
		}
		out = append(out, e)
	}
	return out
}

func TestLookupInsideAnArchive(t *testing.T) {
	root, files, _, film := archiveRoot(t)
	in, out := lookup(t, root, "Film")
	if out.Attr.Mode != syscall.S_IFDIR|0o555 || out.Attr.Size != 0 {
		t.Errorf("Film: mode %o, size %d; want a folder of size 0", out.Attr.Mode, out.Attr.Size)
	}
	if out.Attr.Mtime != uint64(film.Created) {
		t.Errorf("Film: time %d, want the token's %d", out.Attr.Mtime, film.Created)
	}
	filmDir := in.Operations().(*dirNode)
	var names []string
	for _, e := range readdir(t, filmDir) {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "Extras,Subs,film.mkv,film.nfo" {
		t.Errorf("Film lists %v", names)
	}

	in, out = lookup(t, filmDir, "Subs")
	if out.Attr.Mode != syscall.S_IFDIR|0o555 {
		t.Errorf("Subs: mode %o", out.Attr.Mode)
	}
	_, out = lookup(t, in.Operations().(*dirNode), "de.srt")
	if out.Attr.Mode != syscall.S_IFREG|0o444 || out.Attr.Size != uint64(len(files["Subs/de.srt"])) || out.Attr.Mtime != uint64(film.Created) {
		t.Errorf("de.srt: mode %o, size %d, time %d", out.Attr.Mode, out.Attr.Size, out.Attr.Mtime)
	}
	var none fuse.EntryOut
	if _, errno := filmDir.Lookup(context.Background(), "nope.txt", &none); errno != syscall.ENOENT {
		t.Errorf("Lookup(Film/nope.txt): %v, want ENOENT", errno)
	}
}

func TestInodesDifferWithinAnArchive(t *testing.T) {
	root, _, _, _ := archiveRoot(t)
	in, _ := lookup(t, root, "Film")
	filmDir := in.Operations().(*dirNode)
	seen := map[uint64]string{}
	for _, e := range readdir(t, filmDir) {
		child, _ := lookup(t, filmDir, e.Name)
		ino := child.StableAttr().Ino
		if ino != e.Ino {
			t.Errorf("%s: Readdir says inode %d, Lookup %d", e.Name, e.Ino, ino)
		}
		if other, ok := seen[ino]; ok {
			t.Errorf("%s and %s share inode %d", e.Name, other, ino)
		}
		seen[ino] = e.Name
	}
	if len(seen) != 4 {
		t.Errorf("saw %d inodes, want 4", len(seen))
	}
}

func TestReadInsideAnArchive(t *testing.T) {
	root, files, news, film := archiveRoot(t)
	in, _ := lookup(t, root, "Film")
	filmDir := in.Operations().(*dirNode)
	file, _ := lookup(t, filmDir, "film.mkv")
	fn := file.Operations().(*fileNode)
	dest := make([]byte, 5000)
	res, errno := fn.Read(context.Background(), nil, dest, 1000)
	if errno != 0 {
		t.Fatalf("Read: %v", errno)
	}
	got, _ := res.Bytes(nil)
	if !bytes.Equal(got, files["film.mkv"][1000:6000]) {
		t.Error("bytes read inside the archive differ")
	}

	// A directory that cannot be fetched is an I/O error, not a missing
	// file, and it is not remembered (Spec §13.8).
	root, _, news, film = archiveRoot(t)
	id := film.SegmentID(0, 0)
	art, _ := news.Article(id)
	news.Remove(id)
	in, _ = lookup(t, root, "Film")
	filmDir = in.Operations().(*dirNode)
	var out fuse.EntryOut
	if _, errno := filmDir.Lookup(context.Background(), "film.mkv", &out); errno != syscall.EIO {
		t.Errorf("Lookup without the directory: %v, want EIO", errno)
	}
	if _, errno := filmDir.Readdir(context.Background()); errno != syscall.EIO {
		t.Errorf("Readdir without the directory: %v, want EIO", errno)
	}
	news.Put(id, art)
	lookup(t, filmDir, "film.mkv")
	if got := readdir(t, filmDir); len(got) != 4 {
		t.Errorf("Readdir after the repair lists %v, want the 4 children", got)
	}
}

// The library keeps a folder's nodes sorted by name, so an order that
// differs from it can only be built by hand.
func TestLibraryTokensPairByName(t *testing.T) {
	a, err := token.New(1000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := token.New(2000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	folder := &library.Node{Name: "Series", Children: []*library.Node{
		{Name: "b.mkv", Entry: &library.Entry{Link: library.Link{Title: "Series/b", Token: b}}},
		{Name: "Sub"},
		{Name: "a.mkv", Entry: &library.Entry{Link: library.Link{Title: "Series/a", Token: a}}},
	}}
	got := libraryTokens(shelf.Item{Info: shelf.Info{Dir: true}, Node: folder})
	if len(got) != 2 || got["a.mkv"].String() != a.String() || got["b.mkv"].String() != b.String() {
		t.Errorf("libraryTokens paired the files wrongly: %d entries", len(got))
	}
	if libraryTokens(shelf.Item{Info: shelf.Info{Dir: true}, Token: a, Inner: "Subs"}) != nil {
		t.Error("a folder inside an archive has library tokens")
	}
}
