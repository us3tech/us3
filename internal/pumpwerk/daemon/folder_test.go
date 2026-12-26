package daemon

import (
	"bytes"
	"context"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/health"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
)

// folderFiles is a film with an NFO and a subtitle: large enough for a
// stream of several segments at a block size of 128 KiB.
func folderFiles() map[string][]byte {
	film := make([]byte, 600_000)
	rand.New(rand.NewSource(8)).Read(film)
	return map[string][]byte{
		"film.mkv":    film,
		"film.nfo":    []byte("A film.\n"),
		"Subs/de.srt": []byte("1\n00:00:01,000 --> 00:00:02,000\nHallo\n"),
	}
}

// makeFolder lays files down in dir/name, plus a link the scan skips.
func makeFolder(t *testing.T, dir, name string, files map[string][]byte) string {
	t.Helper()
	root := filepath.Join(dir, name)
	for p, b := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("film.mkv", filepath.Join(root, "link.mkv")); err != nil {
		t.Fatal(err)
	}
	return root
}

func sumOf(files map[string][]byte) int64 {
	var n int64
	for _, b := range files {
		n += int64(len(b))
	}
	return n
}

// dirsOf names the directory segments of the folder at root under tok,
// ascending.
func dirsOf(t *testing.T, tok token.Token, root string) []int {
	t.Helper()
	tree, err := ScanFolder(root)
	if err != nil {
		t.Fatal(err)
	}
	set, err := upload.DirSegments(tok, tree)
	if err != nil {
		t.Fatal(err)
	}
	var dirs []int
	for i := range set {
		dirs = append(dirs, i)
	}
	slices.Sort(dirs)
	return dirs
}

func tokenOf(t *testing.T, a *state.Job) token.Token {
	t.Helper()
	tok, err := token.ParseToken(a.Token)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestEnqueueAFolderProducesAV2Token(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	files := folderFiles()
	root := makeFolder(t, dir, "Film", files)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	a, err := d.Enqueue(root)
	if err != nil {
		t.Fatal(err)
	}
	if a.Version() != 2 || a.Files != len(files) || a.Size != sumOf(files) || a.Skipped != 1 {
		t.Errorf("enqueued format %d, %d files, %d bytes, %d skipped; want 2, %d, %d, 1",
			a.Format, a.Files, a.Size, a.Skipped, len(files), sumOf(files))
	}
	done := waitFor(t, d, state.Done, a.ID)
	tok := tokenOf(t, done)
	tree, err := sevenz.ScanDir(root)
	if err != nil {
		t.Fatal(err)
	}
	want, err := sevenz.StreamSize(tree.Entries)
	if err != nil {
		t.Fatal(err)
	}
	if tok.Version != 2 || tok.StreamSize() != want {
		t.Errorf("token version %d, stream %d; want 2, %d", tok.Version, tok.StreamSize(), want)
	}
	if done.NSeg != int(tok.NSeg()) {
		t.Errorf("job names %d segments, token %d", done.NSeg, tok.NSeg())
	}
	if got, want := h.count(), done.NSeg+len(dirsOf(t, tok, root)); got != want {
		t.Errorf("%d articles arrived; want %d segments and a second copy of each directory segment",
			got, want)
	}
}

func TestEnqueueAFileFollowsUploadFormat(t *testing.T) {
	for _, format := range []int{1, 2} {
		t.Run(string(rune('0'+format)), func(t *testing.T) {
			h := newFakeServer()
			d, _, dir := setup(t, h)
			d.cfg.Upload.Format = format

			// Version 2 carries no extension, so the token's rule for one
			// does not apply (Spec §13.1).
			odd := filepath.Join(dir, "notes.markdown")
			if err := os.WriteFile(odd, []byte("# notes\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Enqueue(odd); (err == nil) != (format == 2) {
				t.Errorf("format %d: enqueueing %s gave %v", format, filepath.Base(odd), err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			start(t, d, ctx, false)
			a, err := d.Enqueue(sourceFile(t, dir, 400_000))
			if err != nil {
				t.Fatal(err)
			}
			done := waitFor(t, d, state.Done, a.ID)
			tok := tokenOf(t, done)
			if int(tok.Version) != format || int(done.Version()) != format {
				t.Errorf("token version %d, job version %d; want %d", tok.Version, done.Version(), format)
			}
			if format == 2 && (done.Files != 1 || done.Size != 400_000) {
				t.Errorf("a single file as version 2: %d files, %d bytes", done.Files, done.Size)
			}
			if format == 1 && (done.Format != 0 || done.Files != 0) {
				t.Errorf("a version 1 job carries format %d and %d files", done.Format, done.Files)
			}
		})
	}
}

func TestEmptyFolderIsRefused(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	root := filepath.Join(dir, "Empty")
	if err := os.MkdirAll(filepath.Join(root, "Sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	refused(t, d, store, root)
}

func TestFolderWithOnlyEmptyFilesIsRefused(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	root := filepath.Join(dir, "Hollow")
	if err := os.MkdirAll(filepath.Join(root, "Sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"a.txt", "Sub/b.txt"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(p)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	refused(t, d, store, root)
}

func refused(t *testing.T, d *Service, store *state.Store, root string) {
	t.Helper()
	_, err := d.Enqueue(root)
	if err == nil {
		t.Fatal("a folder without content was enqueued")
	}
	if !strings.Contains(err.Error(), root) {
		t.Errorf("the refusal does not name the folder: %v", err)
	}
	if all, _ := store.All(); len(all) != 0 {
		t.Errorf("%d jobs created for a refused folder", len(all))
	}
}

// folderServer is a service that posts into an nntptest server and reads
// from it, so what went up can be read back.
func folderServer(t *testing.T) (*Service, *state.Store, *nntptest.Server, string) {
	t.Helper()
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	d, store, dir := setup(t, newFakeServer())
	d.poster = func(config.ServerConfig) (upload.Articles, error) { return postInto{srv}, nil }
	d.SetReader(readFrom(srv))
	d.bodySample = 1
	return d, store, srv, dir
}

// readBack opens the posted stream through the token alone and compares
// every file with files.
func readBack(t *testing.T, srv *nntptest.Server, tok token.Token, files map[string][]byte) {
	t.Helper()
	conn, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	arc, err := sevenz.Open(sevenz.KeysOf(tok), tok.StreamSize(), tok.BlockLen(),
		source.New(tok, conn).SegmentFunc())
	if err != nil {
		t.Fatalf("open the posted stream: %v", err)
	}
	seen := 0
	for _, e := range arc.Entries() {
		if e.Dir {
			continue
		}
		want, ok := files[e.Path]
		if !ok {
			t.Errorf("unexpected entry %q", e.Path)
			continue
		}
		ra, size, err := arc.ReaderAt(e.Path)
		if err != nil {
			t.Fatalf("%s: %v", e.Path, err)
		}
		got := make([]byte, size)
		if _, err := ra.ReadAt(got, 0); err != nil && err != io.EOF {
			t.Fatalf("%s: %v", e.Path, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the original", e.Path)
		}
		seen++
	}
	if seen != len(files) {
		t.Errorf("%d files read back, %d uploaded", seen, len(files))
	}
}

// A folder dropped into the source directory goes all the way: one job,
// version 2, both copies of every directory segment, moved to done, and
// readable through the token alone.
func TestFolderJobUploadsAndReadsBack(t *testing.T) {
	d, _, srv, dir := folderServer(t)
	d.cfg.InDir = filepath.Join(dir, "in")
	d.cfg.DoneDir = filepath.Join(dir, "done")
	d.cfg.Watch.SettleSeconds = 0
	if err := os.MkdirAll(d.cfg.InDir, 0o700); err != nil {
		t.Fatal(err)
	}
	files := folderFiles()
	// Laid down beside it and moved in whole, so the watcher never sees
	// half a folder.
	staged := makeFolder(t, dir, "Film", files)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, true)
	if err := os.Rename(staged, filepath.Join(d.cfg.InDir, "Film")); err != nil {
		t.Fatal(err)
	}

	var id string
	for i := 0; i < 300 && id == ""; i++ {
		if all, _ := d.store.All(); len(all) > 0 {
			id = all[0].ID
		}
		time.Sleep(20 * time.Millisecond)
	}
	if id == "" {
		t.Fatal("the folder was not taken up")
	}
	done := waitFor(t, d, state.Done, id)
	if done.Version() != 2 || done.Files != len(files) {
		t.Errorf("job format %d with %d files; want 2 with %d", done.Format, done.Files, len(files))
	}
	moved := filepath.Join(d.cfg.DoneDir, "Film")
	for i := 0; i < 100; i++ {
		if a, _ := d.store.Read(id); a.Source == moved {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if a, _ := d.store.Read(id); a.Source != moved {
		t.Errorf("the job points at %q; want the folder under done, %q", a.Source, moved)
	}
	if _, err := os.Stat(filepath.Join(d.cfg.InDir, "Film")); !os.IsNotExist(err) {
		t.Error("the folder is still in the source directory")
	}

	tok := tokenOf(t, done)
	for i := 0; i < done.NSeg; i++ {
		if !srv.Has(tok.SegmentID(uint64(i), 0)) {
			t.Errorf("segment %d is missing", i)
		}
	}
	for _, i := range dirsOf(t, tok, moved) {
		if !srv.Has(tok.SegmentID(uint64(i), 1)) {
			t.Errorf("directory segment %d has no second copy", i)
		}
	}
	readBack(t, srv, tok, files)
}

// The bitmap marks a directory segment only once both copies are reported:
// a run cut off after the first copy of segment 0 posts both again on
// resume, and the duplicate counts as arrived.
func TestResumeAfterOnlyOneDirectoryCopy(t *testing.T) {
	h := newFakeServer()
	h.failAfter = 1
	d, store, dir := setup(t, h)
	d.cfg.Server.Connections = 1 // the articles go out in stream order
	root := makeFolder(t, dir, "Film", folderFiles())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	a, err := d.Enqueue(root)
	if err != nil {
		t.Fatal(err)
	}
	failed := waitFor(t, d, state.Failed, a.ID)
	cancel()
	tok := tokenOf(t, failed)
	if !h.articles[tok.SegmentID(0, 0)] || h.count() != 1 {
		t.Fatalf("%d articles arrived; the test needs exactly the first copy of segment 0", h.count())
	}
	bits, err := store.Bitmap(failed)
	if err != nil {
		t.Fatal(err)
	}
	marked := bits.Has(source.Segment, 0)
	bits.Close()
	if marked {
		t.Fatal("segment 0 is marked after one of its two copies")
	}

	h2 := &fakeServer{articles: h.articles}
	posts := &postCounter{byID: map[string]int{}}
	d2 := New(d.cfg, store, func(c config.ServerConfig) (upload.Articles, error) {
		conn, err := h2.conn(c)
		return posts.wrap(conn), err
	}, d.log)
	d2.bodySample = -1
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	start(t, d2, ctx2, false)
	if err := d2.Retry(a.ID); err != nil {
		t.Fatal(err)
	}
	done := waitFor(t, d2, state.Done, a.ID)
	if done.Token != failed.Token {
		t.Fatal("the token changed on resume")
	}
	dirs := dirsOf(t, tok, root)
	for i := 0; i < done.NSeg; i++ {
		if !h2.articles[tok.SegmentID(uint64(i), 0)] {
			t.Errorf("segment %d is missing", i)
		}
	}
	for _, i := range dirs {
		if !h2.articles[tok.SegmentID(uint64(i), 1)] {
			t.Errorf("directory segment %d has no second copy", i)
		}
	}
	if got, want := h2.count(), done.NSeg+len(dirs); got != want {
		t.Errorf("%d articles; want %d", got, want)
	}
	// The bound: the first run reported one article, the first copy of
	// segment 0, and marked nothing, and Bitmap.Set writes each mark through
	// at once, so no sync window applies within a process. The resumed run
	// therefore posts every segment and both copies of every directory
	// segment exactly once (Retries -1: no second attempt), and nothing more.
	if got, want := posts.total(), done.NSeg+len(dirs); got != want {
		t.Errorf("%d POSTs in the resumed run; want %d", got, want)
	}
	for id, n := range posts.byID {
		if n > 1 {
			t.Errorf("%s was POSTed %d times in the resumed run; at most once allowed", id, n)
		}
	}
	bits, err = store.Bitmap(done)
	if err != nil {
		t.Fatal(err)
	}
	defer bits.Close()
	if missing := bits.Missing(source.Segment); len(missing) != 0 {
		t.Errorf("segments %v still unmarked after the resume", missing)
	}
}

// uploadedFolder runs a folder job to its end against folderServer's
// server and returns the job as stored, its token and the folder.
func uploadedFolder(t *testing.T, d *Service, dir string) (*state.Job, token.Token, string) {
	t.Helper()
	root := makeFolder(t, dir, "Film", folderFiles())
	ctx, cancel := context.WithCancel(context.Background())
	start(t, d, ctx, false)
	t.Cleanup(cancel) // after start's own cleanup, so it runs before it
	a, err := d.Enqueue(root)
	if err != nil {
		t.Fatal(err)
	}
	done := waitFor(t, d, state.Done, a.ID)
	waitIdle(t, d)
	return done, tokenOf(t, done), root
}

// counting puts every post through a counter on its way into srv.
func counting(d *Service, srv *nntptest.Server) *gatedPoster {
	gate := &gatedPoster{next: postInto{srv}, hold: -1, release: make(chan struct{})}
	d.poster = func(config.ServerConfig) (upload.Articles, error) { return gate, nil }
	return gate
}

func autoRepost(d *Service) {
	cfg := d.Config()
	cfg.Aftercare.AutoRepost = true
	d.Apply(cfg)
}

func healthOptions(d *Service, tok token.Token) health.Options {
	return health.Options{Token: tok, Workers: 2, Dial: d.readConn(d.Config()), Sample: 1}
}

func bodyOf(t *testing.T, srv *nntptest.Server, id string) string {
	t.Helper()
	art, ok := srv.Article(id)
	if !ok {
		t.Fatalf("%s is not on the server", id)
	}
	_, b, _ := strings.Cut(art, "\r\n\r\n")
	return b
}

// A segment lost from a folder whose file has since grown is not reposted:
// the stream it would make is another one (Spec §6). The check says the
// source no longer carries the repair, and a repost that finds the change
// late refuses with the reason.
func TestRepostRefusesAChangedFolder(t *testing.T) {
	d, store, srv, dir := folderServer(t)
	a, tok, root := uploadedFolder(t, d, dir)
	gate := counting(d, srv)
	autoRepost(d)

	dirs := dirsOf(t, tok, root)
	lost := -1
	for i := 1; i < a.NSeg; i++ {
		if !slices.Contains(dirs, i) {
			lost = i
			break
		}
	}
	if lost < 1 {
		t.Fatalf("no data segment outside the directory segments %v", dirs)
	}
	srv.Remove(tok.SegmentID(uint64(lost), 0))
	f, err := os.OpenFile(filepath.Join(root, "film.mkv"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	f.Close()

	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if a.SegmentsMissing != 1 || a.Repairable == "source" {
		t.Errorf("%d missing, repairable %q; want 1 and not by the source", a.SegmentsMissing, a.Repairable)
	}
	if n := gate.count(); n != 0 {
		t.Errorf("%d articles posted from a changed folder", n)
	}

	// The check found the folder unchanged, and it changed before the repost.
	a.Repairable = "source"
	rep, err := d.check(context.Background(), healthOptions(d, tok))
	if err != nil {
		t.Fatal(err)
	}
	err = d.repost(context.Background(), a, tok, rep, d.Config(), true)
	if err == nil || !strings.Contains(err.Error(), root) {
		t.Errorf("repost from a changed folder: %v; want a refusal naming the folder", err)
	}
	if n := gate.count(); n != 0 {
		t.Errorf("%d articles posted from a changed folder", n)
	}
	if stored, _ := store.Read(a.ID); stored.Reposts != 0 {
		t.Errorf("Reposts = %d after a refused repost", stored.Reposts)
	}
}

// A directory segment down to one copy gets a second one from the copy still
// there, as the aftercare's repost: no source needed, one post, counted.
func TestAftercareCopiesAThinDirectory(t *testing.T) {
	d, _, srv, dir := folderServer(t)
	a, tok, root := uploadedFolder(t, d, dir)
	gate := counting(d, srv)
	autoRepost(d)

	srv.Remove(tok.SegmentID(0, 1))
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}

	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if n := gate.count(); n != 1 {
		t.Errorf("%d articles posted; want the one copy", n)
	}
	if got, want := bodyOf(t, srv, tok.SegmentID(0, 2)), bodyOf(t, srv, tok.SegmentID(0, 0)); got != want {
		t.Error("the copy under generation 2 differs from generation 0")
	}
	if a.Reposts != 1 || a.LastRepost.IsZero() || a.SegmentsMissing != 0 {
		t.Errorf("Reposts %d, LastRepost %v, missing %d; want one counted repost and nothing missing",
			a.Reposts, a.LastRepost, a.SegmentsMissing)
	}

	// Two copies again: the next check has nothing to do.
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("second CheckJob: %v", err)
	}
	if n := gate.count(); n != 1 {
		t.Errorf("%d articles posted after the second check; want still 1", n)
	}
}

// With AutoRepost off a thin directory is reported, not copied.
func TestAThinDirectoryWaitsForAutoRepost(t *testing.T) {
	d, _, srv, dir := folderServer(t)
	a, tok, _ := uploadedFolder(t, d, dir)
	gate := counting(d, srv)
	srv.Remove(tok.SegmentID(0, 1))
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if n := gate.count(); n != 0 || a.Reposts != 0 {
		t.Errorf("%d articles posted, %d reposts with AutoRepost off", n, a.Reposts)
	}
}

// A lost data segment and a thin directory segment in one finding: the
// repost from the source and the copy go out in the same round, as one
// repost.
func TestAftercareRepostsAndCopiesInOneRound(t *testing.T) {
	d, _, srv, dir := folderServer(t)
	a, tok, root := uploadedFolder(t, d, dir)
	gate := counting(d, srv)
	autoRepost(d)

	dirs := dirsOf(t, tok, root)
	lost := -1
	for i := 1; i < a.NSeg; i++ {
		if !slices.Contains(dirs, i) {
			lost = i
			break
		}
	}
	if lost < 0 {
		t.Fatalf("no data segment outside the directory segments %v", dirs)
	}
	last := dirs[len(dirs)-1]
	srv.Remove(tok.SegmentID(uint64(lost), 0), tok.SegmentID(uint64(last), 0))

	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if !srv.Has(tok.SegmentID(uint64(lost), 1)) {
		t.Errorf("segment %d was not reposted under generation 1", lost)
	}
	if !srv.Has(tok.SegmentID(uint64(last), 2)) {
		t.Errorf("directory segment %d got no copy under generation 2", last)
	}
	if n := gate.count(); n != 2 {
		t.Errorf("%d articles posted; want the repost and the copy", n)
	}
	if a.Reposts != 1 {
		t.Errorf("Reposts = %d; want one for the round", a.Reposts)
	}
}

// Hidden names stay out of the upload at every level, as the watcher leaves
// them out: leftovers of copy tools, counted as skipped.
func TestHiddenFilesAreNotUploaded(t *testing.T) {
	d, store, srv, dir := folderServer(t)
	files := folderFiles()
	withHidden := map[string][]byte{".DS_Store": []byte("x"), "Subs/._de.srt": []byte("xx"), ".cache/a.bin": []byte("xxx")}
	for p, b := range files {
		withHidden[p] = b
	}
	root := makeFolder(t, dir, "Film", withHidden)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	a, err := d.Enqueue(root)
	if err != nil {
		t.Fatal(err)
	}
	done := waitFor(t, d, state.Done, a.ID)
	// The link and the three hidden names.
	if done.Skipped != 4 || done.Files != len(files) || done.Size != sumOf(files) {
		t.Errorf("skipped %d, %d files, %d bytes; want 4, %d, %d",
			done.Skipped, done.Files, done.Size, len(files), sumOf(files))
	}
	if stored, _ := store.Read(a.ID); stored.Skipped != 4 {
		t.Errorf("stored Skipped = %d, want 4", stored.Skipped)
	}
	readBack(t, srv, tokenOf(t, done), files)
}

// A folder with a partial file is still arriving: adding it is refused with
// the file named, and no job is made.
func TestEnqueueRefusesAFolderWithAnUnfinishedFile(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	files := folderFiles()
	files["Subs/en.srt.part"] = []byte("half")
	root := makeFolder(t, dir, "Film", files)
	_, err := d.Enqueue(root)
	if err == nil {
		t.Fatal("a folder with an unfinished file was enqueued")
	}
	if !strings.Contains(err.Error(), filepath.Join(root, "Subs", "en.srt.part")) {
		t.Errorf("the refusal does not name the file: %v", err)
	}
	if all, _ := store.All(); len(all) != 0 {
		t.Errorf("%d jobs created", len(all))
	}
}

// postCounter counts POST calls per message ID.
type postCounter struct {
	mu   sync.Mutex
	byID map[string]int
}

func (p *postCounter) wrap(next upload.Articles) upload.Articles { return countedConn{next, p} }

func (p *postCounter) total() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, c := range p.byID {
		n += c
	}
	return n
}

type countedConn struct {
	upload.Articles
	p *postCounter
}

func (c countedConn) Post(article string) (string, error) {
	for _, l := range strings.Split(article, "\r\n") {
		if id, ok := strings.CutPrefix(l, "Message-ID: "); ok {
			c.p.mu.Lock()
			c.p.byID[id]++
			c.p.mu.Unlock()
			break
		}
	}
	return c.Articles.Post(article)
}

// stuckAt makes the server know segment i under the last generation without
// a body, so a repost has no generation left for it.
func stuckAt(srv *nntptest.Server, tok token.Token, i int) {
	srv.Remove(tok.SegmentID(uint64(i), 0))
	srv.Add(tok.SegmentID(uint64(i), source.MaxGen))
}

func dataSegment(t *testing.T, a *state.Job, dirs []int) int {
	t.Helper()
	for i := 1; i < a.NSeg; i++ {
		if !slices.Contains(dirs, i) {
			return i
		}
	}
	t.Fatalf("no data segment outside the directory segments %v", dirs)
	return -1
}

// Every lost article stuck in the last generation posts nothing, but the
// thin directory still gets its copy: losing the last one would make the
// upload unreadable. The stuck loss stays recorded.
func TestCopiesGoOutWhenEveryLostArticleIsStuck(t *testing.T) {
	d, _, srv, dir := folderServer(t)
	a, tok, root := uploadedFolder(t, d, dir)
	gate := counting(d, srv)
	autoRepost(d)
	stuckAt(srv, tok, dataSegment(t, a, dirsOf(t, tok, root)))
	srv.Remove(tok.SegmentID(0, 1))

	if err := d.CheckJob(context.Background(), a); err == nil {
		t.Error("CheckJob reported no error although a lost article could not be reposted")
	}
	if !srv.Has(tok.SegmentID(0, 2)) || gate.count() != 1 {
		t.Errorf("%d articles posted, copy under generation 2: %v; want the one copy",
			gate.count(), srv.Has(tok.SegmentID(0, 2)))
	}
	if a.RepostError == "" || a.Reposts != 1 {
		t.Errorf("RepostError %q, Reposts %d; want the stuck reason and one counted repost",
			a.RepostError, a.Reposts)
	}
}

// A round in which only copies went out is one repost, held to the 24 hours
// and the cap like any other.
func TestACopyOnlyRoundCountsAsOneRepost(t *testing.T) {
	d, _, srv, dir := folderServer(t)
	a, tok, root := uploadedFolder(t, d, dir)
	gate := counting(d, srv)
	cfg := d.Config()
	cfg.Aftercare.AutoRepost, cfg.Aftercare.MaxReposts = true, 1
	d.Apply(cfg)
	dirs := dirsOf(t, tok, root)
	last := dirs[len(dirs)-1]

	srv.Remove(tok.SegmentID(0, 1))
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if a.Reposts != 1 || gate.count() != 1 {
		t.Fatalf("Reposts %d, %d posted; want 1 and 1", a.Reposts, gate.count())
	}

	srv.Remove(tok.SegmentID(uint64(last), 1))
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if gate.count() != 1 {
		t.Errorf("a copy went out within 24 hours of the last repost")
	}
	a.LastRepost = a.LastRepost.Add(-25 * time.Hour)
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if gate.count() != 1 || a.Reposts != 1 {
		t.Errorf("%d posted, Reposts %d past the cap of 1; want no copy", gate.count(), a.Reposts)
	}
}

// A thin directory segment with no generation left for a copy, and nothing
// lost: the round has nothing to post and claims nothing.
func TestNothingToCopyIsNothingToDo(t *testing.T) {
	d, _, srv, dir := folderServer(t)
	a, tok, _ := uploadedFolder(t, d, dir)
	dialled := 0
	d.poster = func(config.ServerConfig) (upload.Articles, error) {
		dialled++
		return postInto{srv}, nil
	}
	autoRepost(d)
	srv.Remove(tok.SegmentID(0, 1))
	srv.Add(tok.SegmentID(0, source.MaxGen))
	// Paused, a round that tried to claim would defer and set RepostDue.
	if err := d.Pause(); err != nil {
		t.Fatal(err)
	}

	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if dialled != 0 || a.Reposts != 0 || a.RepostDue || a.RepostError != "" {
		t.Errorf("dialled %d, Reposts %d, RepostDue %v, RepostError %q; want nothing done",
			dialled, a.Reposts, a.RepostDue, a.RepostError)
	}
}

// A file with a partial name that appeared after the folder was enqueued
// stops the run before anything is posted, even an empty one, which changes
// no size.
func TestRunRefusesAFolderThatGainedAnUnfinishedFile(t *testing.T) {
	h := newFakeServer()
	d, _, dir := setup(t, h)
	root := makeFolder(t, dir, "Film", folderFiles())
	a, err := d.Enqueue(root)
	if err != nil {
		t.Fatal(err)
	}
	late := filepath.Join(root, "Subs", "en.srt.part")
	if err := os.WriteFile(late, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	failed := waitFor(t, d, state.Failed, a.ID)
	if !strings.Contains(failed.Error, late) {
		t.Errorf("the failure does not name the unfinished file: %q", failed.Error)
	}
	if h.count() != 0 {
		t.Errorf("%d articles posted", h.count())
	}
}

// The title comes from the job alone: it is the same while the source is
// there and after it is gone (Spec §11.3, §13.1).
func TestLinkTitleDoesNotChangeWhenTheSourceIsGone(t *testing.T) {
	d, _, dir := setup(t, newFakeServer())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	cfg := d.Config()
	cfg.Upload.Format = 2
	d.Apply(cfg)

	root := makeFolder(t, dir, "Holiday.2026", folderFiles())
	file := filepath.Join(dir, "clip.2026.mkv")
	if err := os.WriteFile(file, folderFiles()["film.mkv"], 0o600); err != nil {
		t.Fatal(err)
	}
	for src, want := range map[string]string{root: "Holiday.2026", file: "clip.2026"} {
		a, err := d.Enqueue(src)
		if err != nil {
			t.Fatal(err)
		}
		a = waitFor(t, d, state.Done, a.ID)
		if got := LinkTitle(a); got != want {
			t.Errorf("%s with the source there: %q, want %q", src, got, want)
		}
		if err := os.RemoveAll(src); err != nil {
			t.Fatal(err)
		}
		if got := LinkTitle(a); got != want {
			t.Errorf("%s with the source gone: %q, want %q", src, got, want)
		}
	}
}

// A version 2 job stored before Dir existed learns it once, at the start.
func TestAnOlderFolderJobIsMarkedAtTheStart(t *testing.T) {
	d, store, dir := setup(t, newFakeServer())
	root := makeFolder(t, dir, "Holiday.2026", folderFiles())
	a, err := store.Create(root, 1)
	if err != nil {
		t.Fatal(err)
	}
	a.Format, a.Status = 2, state.Done
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}
	if err := d.Resume(); err != nil {
		t.Fatal(err)
	}
	got, err := store.Read(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Dir || LinkTitle(got) != "Holiday.2026" {
		t.Errorf("Dir %v, title %q; want a folder titled Holiday.2026", got.Dir, LinkTitle(got))
	}
}

// Every check stores how many directory segments are down to one copy, and
// a check that finds none clears it.
func TestTheThinCountIsStoredAndCleared(t *testing.T) {
	d, store, srv, dir := folderServer(t)
	a, tok, _ := uploadedFolder(t, d, dir)
	counting(d, srv)
	second, ok := srv.Article(tok.SegmentID(0, 1))
	if !ok {
		t.Fatal("segment 0 has no second copy after the upload")
	}
	srv.Remove(tok.SegmentID(0, 1))
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if stored, _ := store.Read(a.ID); stored.DirThin != 1 {
		t.Fatalf("stored DirThin = %d after a check that found one thin segment; want 1", stored.DirThin)
	}

	srv.Put(tok.SegmentID(0, 1), second)
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("second CheckJob: %v", err)
	}
	if stored, _ := store.Read(a.ID); stored.DirThin != 0 {
		t.Errorf("stored DirThin = %d after a check with both copies there; want 0", stored.DirThin)
	}
}

// With the source gone and AutoRescue off a lost article may not come back,
// but the copy of a thin directory segment needs neither source nor PAR2 and
// goes out (Spec §13.7).
func TestCopiesGoOutAlthoughTheLostArticleMayNotBeRepaired(t *testing.T) {
	d, _, srv, dir := folderServer(t)
	d.cfg.Upload.Recovery = 20
	a, tok, root := uploadedFolder(t, d, dir)
	gate := counting(d, srv)
	autoRepost(d)
	lost := dataSegment(t, a, dirsOf(t, tok, root))
	srv.Remove(tok.SegmentID(uint64(lost), 0), tok.SegmentID(0, 1))
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}

	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if a.Repairable != "par2" {
		t.Fatalf("repairable %q; the test needs a loss PAR2 could carry", a.Repairable)
	}
	if !srv.Has(tok.SegmentID(0, 2)) || gate.count() != 1 {
		t.Errorf("%d articles posted, copy under generation 2: %v; want the one copy",
			gate.count(), srv.Has(tok.SegmentID(0, 2)))
	}
	if srv.Has(tok.SegmentID(uint64(lost), 1)) {
		t.Error("the lost segment was rescued with AutoRescue off")
	}
	if a.SegmentsMissing != 1 || a.DirThin != 0 || a.Reposts != 1 {
		t.Errorf("missing %d, DirThin %d, Reposts %d; want the loss kept, no thin segment, one repost",
			a.SegmentsMissing, a.DirThin, a.Reposts)
	}
}

// The page's Repost button posts the copy with AutoRepost off and the source
// gone: a person asked for it, and a copy needs neither.
func TestTheRepostButtonPostsTheCopy(t *testing.T) {
	d, store, srv, dir := folderServer(t)
	a, tok, root := uploadedFolder(t, d, dir)
	gate := counting(d, srv)
	srv.Remove(tok.SegmentID(0, 1))
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if gate.count() != 0 {
		t.Fatalf("%d articles posted with AutoRepost off", gate.count())
	}

	if err := d.RepostNow(a.ID); err != nil {
		t.Fatalf("RepostNow: %v", err)
	}
	d.WaitActions()
	if !srv.Has(tok.SegmentID(0, 2)) || gate.count() != 1 {
		t.Errorf("%d articles posted, copy under generation 2: %v; want the one copy",
			gate.count(), srv.Has(tok.SegmentID(0, 2)))
	}
	if stored, _ := store.Read(a.ID); stored.DirThin != 0 || stored.Reposts != 1 {
		t.Errorf("DirThin %d, Reposts %d after the button; want 0 and 1", stored.DirThin, stored.Reposts)
	}
}

// renameEqual renames the subtitle to a name of the same length: the stream
// keeps its size, but not its header (Spec §13.4).
func renameEqual(t *testing.T, root string) {
	t.Helper()
	if err := os.Rename(filepath.Join(root, "Subs", "de.srt"), filepath.Join(root, "Subs", "fr.srt")); err != nil {
		t.Fatal(err)
	}
}

// A resume after a rename of equal length would post another header under
// the old token: refused, nothing posted.
func TestResumeRefusesARenameOfEqualLength(t *testing.T) {
	h := newFakeServer()
	h.failAfter = 1
	d, store, dir := setup(t, h)
	root := makeFolder(t, dir, "Film", folderFiles())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start(t, d, ctx, false)
	a, err := d.Enqueue(root)
	if err != nil {
		t.Fatal(err)
	}
	failed := waitFor(t, d, state.Failed, a.ID)
	if failed.Tree == "" {
		t.Fatal("the job holds no fingerprint of its tree")
	}
	if stored, _ := store.Read(a.ID); stored.Tree != failed.Tree {
		t.Fatal("the fingerprint was not stored with the token")
	}
	renameEqual(t, root)
	before := h.count()
	h.mu.Lock()
	h.failAfter = 0
	h.mu.Unlock()
	if err := d.Retry(a.ID); err != nil {
		t.Fatal(err)
	}
	again := waitFor(t, d, state.Failed, a.ID)
	if !strings.Contains(again.Error, "no longer the same source") {
		t.Errorf("error %q; want the refusal of another source", again.Error)
	}
	if h.count() != before {
		t.Errorf("%d articles posted after the rename", h.count()-before)
	}
}

// The aftercare's repost refuses a folder renamed with equal length: the
// check does not count it as the source, and a repost that finds the change
// late refuses.
func TestAftercareRefusesARenameOfEqualLength(t *testing.T) {
	d, _, srv, dir := folderServer(t)
	a, tok, root := uploadedFolder(t, d, dir)
	gate := counting(d, srv)
	autoRepost(d)
	srv.Remove(tok.SegmentID(uint64(dataSegment(t, a, dirsOf(t, tok, root))), 0))
	renameEqual(t, root)

	if err := d.CheckJob(context.Background(), a); err != nil {
		t.Fatalf("CheckJob: %v", err)
	}
	if a.Repairable == "source" || gate.count() != 0 {
		t.Errorf("repairable %q, %d posted; want the source not counted and nothing posted", a.Repairable, gate.count())
	}

	a.Repairable = "source"
	rep, err := d.check(context.Background(), healthOptions(d, tok))
	if err != nil {
		t.Fatal(err)
	}
	err = d.repost(context.Background(), a, tok, rep, d.Config(), true)
	if err == nil || !strings.Contains(err.Error(), "no longer the same source") {
		t.Errorf("repost after the rename: %v; want the refusal", err)
	}
	if gate.count() != 0 {
		t.Errorf("%d articles posted from a renamed folder", gate.count())
	}
}
