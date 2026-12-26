package shelf

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/source/sourcetest"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/pool"
)

// folder is what the version 2 entry "Film" holds: a film larger than two
// segments, so segment 1 carries nothing but film data.
func folder() map[string][]byte {
	return map[string][]byte{
		"film.mkv":    sourcetest.Data(300_000, 7),
		"film.nfo":    []byte("A film.\n"),
		"Subs/de.srt": []byte("1\n00:00:01,000 --> 00:00:02,000\nHallo\n"),
		"Subs/en.srt": []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"),
		"leer.txt":    nil,
	}
}

type archiveFixture struct {
	news  *nntptest.Server
	clip  token.Token // v1, "Clip.mkv"
	film  token.Token // v2, "Film"
	files map[string][]byte
	clips map[string][]byte // v1 entry path -> content
	s     *Shelf

	opens atomic.Int32
	known []*Known // what each open was handed
	mu    sync.Mutex
}

// newArchiveFixture builds a library of a v1 entry "Clip" and a v2 entry
// "Film", served from a stand-in news server; more links go behind them.
// Every open is counted.
func newArchiveFixture(t *testing.T, h Hooks, more func(news *nntptest.Server) []library.Link) *archiveFixture {
	t.Helper()
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	f := &archiveFixture{news: news, files: folder(), clips: map[string][]byte{}}
	clip := sourcetest.Data(50_000, 5)
	f.clip = sourcetest.Upload(t, news, clip, "mkv")
	f.clips["Clip.mkv"] = clip
	f.film = sourcetest.UploadV2(t, news, f.files, []string{"Extras"})
	links := []library.Link{{Title: "Clip", Token: f.clip}, {Title: "Film", Token: f.film}}
	if more != nil {
		links = append(links, more(news)...)
	}
	p := pool.New(news.Dial, 4, time.Minute)
	t.Cleanup(func() { p.Close() })
	open := PooledWith(p, func() int { return 0 }, h)
	f.s = New(library.Open(writeLibrary(t, links...)), func(tok token.Token, name string, known *Known) (Volume, error) {
		f.opens.Add(1)
		f.mu.Lock()
		f.known = append(f.known, known)
		f.mu.Unlock()
		return open(tok, name, known)
	})
	return f
}

func (f *archiveFixture) fetched(tok token.Token, i int) int {
	return count(f.news.Fetched(), tok.SegmentID(uint64(i), 0))
}

func count(ids []string, id string) int {
	n := 0
	for _, x := range ids {
		if x == id {
			n++
		}
	}
	return n
}

func resolve(t *testing.T, s *Shelf, name string) Item {
	t.Helper()
	it, err := s.Resolve(name)
	if err != nil {
		t.Fatalf("Resolve(%q): %v", name, err)
	}
	return it
}

func names(infos []Info) []string {
	var out []string
	for _, i := range infos {
		out = append(out, i.Name)
	}
	return out
}

func readAll(t *testing.T, s *Shelf, it Item) []byte {
	t.Helper()
	r, err := s.ReaderAt(it)
	if err != nil {
		t.Fatalf("ReaderAt(%s): %v", it.Info.Name, err)
	}
	got := make([]byte, it.Info.Size)
	if n, err := r.ReadAt(got, 0); n != len(got) || (err != nil && err != io.EOF) {
		t.Fatalf("ReadAt(%s) = %d, %v", it.Info.Name, n, err)
	}
	return got
}

func TestResolveAV2EntryIsADirectoryWithoutNetwork(t *testing.T) {
	f := newArchiveFixture(t, Hooks{}, nil)
	it := resolve(t, f.s, "Film")
	want := Info{Name: "Film", Dir: true, Size: f.film.StreamSize(), Mod: time.Unix(int64(f.film.Created), 0)}
	if it.Info != want || it.Node == nil || it.Token.String() != f.film.String() || it.Inner != "" {
		t.Errorf("Resolve(Film) = %+v, want %+v on the library node with the film's token", it, want)
	}
	root, err := f.s.Children(resolve(t, f.s, "/"))
	if err != nil {
		t.Fatal(err)
	}
	if got := names(root); !slices.Equal(got, []string{"Clip.mkv", "Film"}) || !root[1].Dir {
		t.Errorf("root lists %v, want Clip.mkv and the folder Film", root)
	}
	if f.opens.Load() != 0 || len(f.news.Fetched()) != 0 {
		t.Errorf("listing opened %d volumes and fetched %v", f.opens.Load(), f.news.Fetched())
	}
}

func TestChildrenOfAV2EntryListTheTopLevel(t *testing.T) {
	f := newArchiveFixture(t, Hooks{}, nil)
	got, err := f.s.Children(resolve(t, f.s, "Film"))
	if err != nil {
		t.Fatal(err)
	}
	mod := time.Unix(int64(f.film.Created), 0)
	want := []Info{
		{Name: "Extras", Dir: true, Mod: mod},
		{Name: "Subs", Dir: true, Mod: mod},
		{Name: "film.mkv", Size: 300_000, Mod: mod, Ext: "mkv"},
		{Name: "film.nfo", Size: int64(len(f.files["film.nfo"])), Mod: mod, Ext: "nfo"},
		{Name: "leer.txt", Size: 0, Mod: mod, Ext: "txt"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Children(Film) =\n%+v\nwant\n%+v", got, want)
	}
}

func TestResolveInsideAnArchive(t *testing.T) {
	f := newArchiveFixture(t, Hooks{}, nil)
	it := resolve(t, f.s, "Film/Subs/de.srt")
	want := Info{Name: "de.srt", Size: int64(len(f.files["Subs/de.srt"])), Mod: time.Unix(int64(f.film.Created), 0), Ext: "srt"}
	if it.Info != want || it.Node != nil || it.Token.String() != f.film.String() || it.Inner != "Subs/de.srt" {
		t.Errorf("Resolve = %+v, want %+v at Subs/de.srt below no library node", it, want)
	}

	subs := resolve(t, f.s, "/Film/Subs/")
	if !subs.Info.Dir || subs.Info.Name != "Subs" || subs.Inner != "Subs" {
		t.Errorf("Resolve(Film/Subs) = %+v, want the folder Subs", subs)
	}
	inSubs, err := f.s.Children(subs)
	if err != nil || !slices.Equal(names(inSubs), []string{"de.srt", "en.srt"}) {
		t.Errorf("Children(Film/Subs) = %v, %v; want de.srt, en.srt", inSubs, err)
	}
	extras := resolve(t, f.s, "Film/Extras")
	inExtras, err := f.s.Children(extras)
	if !extras.Info.Dir || err != nil || len(inExtras) != 0 {
		t.Errorf("Film/Extras: %+v holds %v, %v; want an empty folder", extras, inExtras, err)
	}
	if f.opens.Load() != 1 {
		t.Errorf("opened %d times, want once for the whole archive", f.opens.Load())
	}
}

func TestReadAtInsideAnArchive(t *testing.T) {
	f := newArchiveFixture(t, Hooks{}, nil)
	for _, p := range []string{"film.mkv", "Subs/en.srt", "leer.txt"} {
		if got := readAll(t, f.s, resolve(t, f.s, "Film/"+p)); !bytes.Equal(got, f.files[p]) {
			t.Errorf("%s: content differs from the source", p)
		}
	}
	if _, err := f.s.ReaderAt(resolve(t, f.s, "Film/Subs")); err == nil {
		t.Error("a folder inside the archive gave a reader")
	}
	if _, err := f.s.ReaderAt(resolve(t, f.s, "Film")); err == nil {
		t.Error("a v2 entry gave a reader")
	}
}

func TestUnknownInnerPathDoesNotExist(t *testing.T) {
	f := newArchiveFixture(t, Hooks{}, nil)
	for _, p := range []string{"Film/nope.txt", "Film/subs/de.srt", "Film/Subs/de.srt/x", "Film/leer.txt/x", "Nope/film.mkv"} {
		_, err := f.s.Resolve(p)
		var pe *os.PathError
		if !errors.Is(err, os.ErrNotExist) || !errors.As(err, &pe) {
			t.Errorf("Resolve(%q): %v, want *os.PathError wrapping ErrNotExist", p, err)
		}
	}
}

func TestDirectoryIsFetchedOnce(t *testing.T) {
	f := newArchiveFixture(t, Hooks{}, nil)
	it := resolve(t, f.s, "Film")
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if got, err := f.s.Children(it); err != nil || len(got) != 5 {
				t.Errorf("Children = %v, %v", names(got), err)
			}
		})
	}
	wg.Wait()
	if f.opens.Load() != 1 || f.fetched(f.film, 0) != 1 {
		t.Errorf("20 looks opened %d times and fetched segment 0 %d times, want once each",
			f.opens.Load(), f.fetched(f.film, 0))
	}
}

func TestFailedOpenIsRetried(t *testing.T) {
	f := newArchiveFixture(t, Hooks{}, nil)
	id := f.film.SegmentID(0, 0)
	art, _ := f.news.Article(id)
	f.news.Remove(id)
	it := resolve(t, f.s, "Film")
	if _, err := f.s.Children(it); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Children without segment 0: %v, want a fetch error", err)
	}
	if again := resolve(t, f.s, "Film"); !again.Info.Dir {
		t.Error("the library no longer shows the entry as a folder")
	}

	f.news.Put(id, art)
	got, err := f.s.Children(it)
	if err != nil || len(got) != 5 {
		t.Fatalf("Children after the repair = %v, %v", names(got), err)
	}
	if f.opens.Load() != 2 {
		t.Errorf("opened %d times, want the failure not remembered", f.opens.Load())
	}
}

func TestDirectorySurvivesReaderEviction(t *testing.T) {
	more := func(news *nntptest.Server) []library.Link {
		var links []library.Link
		for i, title := range []string{"A", "B", "C", "D", "E"} {
			links = append(links, library.Link{Title: title,
				Token: sourcetest.Upload(t, news, sourcetest.Data(1000+i, int64(i)), "mkv")})
		}
		return links
	}
	f := newArchiveFixture(t, Hooks{}, more)
	film := resolve(t, f.s, "Film")
	if _, err := f.s.Children(film); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"A.mkv", "B.mkv", "C.mkv", "D.mkv", "E.mkv"} {
		readAll(t, f.s, resolve(t, f.s, n))
	}
	opens, seg0, last := f.opens.Load(), f.fetched(f.film, 0), f.fetched(f.film, int(f.film.NSeg())-1)

	if got, err := f.s.Children(film); err != nil || len(got) != 5 {
		t.Fatalf("Children after eviction = %v, %v", names(got), err)
	}
	if f.opens.Load() != opens || f.fetched(f.film, 0) != seg0 {
		t.Errorf("Children after eviction opened %d and fetched segment 0 %d more times, want none",
			f.opens.Load()-opens, f.fetched(f.film, 0)-seg0)
	}

	// Reading reopens the archive, but from the kept directory.
	if got := readAll(t, f.s, resolve(t, f.s, "Film/Subs/de.srt")); !bytes.Equal(got, f.files["Subs/de.srt"]) {
		t.Error("de.srt differs after the reopen")
	}
	f.mu.Lock()
	handed := f.known[len(f.known)-1]
	f.mu.Unlock()
	if f.opens.Load() != opens+1 || handed == nil || len(handed.Entries) != 6 {
		t.Fatalf("the reopen was handed %+v, want the 6 kept entries", handed)
	}
	// The kept keys are the ones the first open derived; a copy shares the
	// derived AES key (sevenz.KeysOf), so the reopen skips the 2^19 rounds.
	if !bytes.Equal(handed.Keys.Salt, f.film.Salt()) || handed.Keys.Password != f.film.Password() {
		t.Error("the reopen was not handed the film's keys")
	}
	if f.fetched(f.film, int(f.film.NSeg())-1) != last {
		t.Error("the reopen fetched the last segment again")
	}
}

// Review focus 4 of the plan: of two lines on one path the library keeps
// the first, as for any clash, and an archive never covers a library entry.
func TestALibraryEntryWinsOverAnArchivePath(t *testing.T) {
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	subs := sourcetest.Upload(t, news, []byte("from the library\n"), "srt")
	film := sourcetest.UploadV2(t, news, folder(), nil)
	p := pool.New(news.Dial, 2, time.Minute)
	t.Cleanup(func() { p.Close() })
	opens := 0
	counted := func(tok token.Token, name string, known *Known) (Volume, error) {
		opens++
		return Pooled(p, 0)(tok, name, known)
	}
	libFirst := library.Link{Title: "Film/Subs/de", Token: subs}
	archive := library.Link{Title: "Film", Token: film}

	s := New(library.Open(writeLibrary(t, libFirst, archive)), counted)
	it := resolve(t, s, "Film/Subs/de.srt")
	if it.Node == nil || it.Inner != "" || it.Token.String() != subs.String() {
		t.Errorf("the v1 line came first, but Resolve gave %+v", it)
	}
	if dir := resolve(t, s, "Film"); dir.Node == nil || !dir.Node.IsDir() || dir.Token.Blob != nil {
		t.Errorf("Film is %+v, want the library folder", dir)
	}
	if opens != 0 {
		t.Errorf("opened %d archives, want none", opens)
	}

	s = New(library.Open(writeLibrary(t, archive, libFirst)), counted)
	it = resolve(t, s, "Film/Subs/de.srt")
	if it.Node != nil || it.Inner != "Subs/de.srt" || it.Token.String() != film.String() {
		t.Errorf("the v2 line came first, but Resolve gave %+v", it)
	}
}

func TestV1EntriesAreUnchanged(t *testing.T) {
	f := newArchiveFixture(t, Hooks{}, nil)
	n, err := f.s.Lookup("Clip.mkv")
	if err != nil {
		t.Fatal(err)
	}
	it := resolve(t, f.s, "Clip.mkv")
	want := Info{Name: "Clip.mkv", Size: 50_000, Mod: time.Unix(int64(f.clip.Created), 0), Ext: "mkv"}
	if it.Info != want || f.s.Info(n) != want || it.Node != n || it.Inner != "" || it.Token.String() != f.clip.String() {
		t.Errorf("Resolve(Clip.mkv) = %+v, want %+v on its node", it, want)
	}
	if got := readAll(t, f.s, it); !bytes.Equal(got, f.clips["Clip.mkv"]) {
		t.Error("content differs")
	}
	readAll(t, f.s, it)
	if f.opens.Load() != 1 || f.known[0] != nil {
		t.Errorf("opened %d times, handed %v; want once, with no directory", f.opens.Load(), f.known)
	}
	if _, err := f.s.Children(it); err == nil {
		t.Error("a v1 entry has children")
	}
	if _, err := f.s.Resolve("Clip.mkv/x"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("below a v1 entry: %v, want ErrNotExist", err)
	}
}

// Review focus 5 of the plan: a lost data segment is filled and reported
// under the file it belongs to.
func TestAGapInsideAnArchiveIsNamedByItsFile(t *testing.T) {
	h := &heard{}
	var fetchedBytes atomic.Int64
	f := newArchiveFixture(t, hooksFor(h, &fetchedBytes), nil)
	f.news.Remove(f.film.SegmentID(1, 0))
	got := readAll(t, f.s, resolve(t, f.s, "Film/film.mkv"))
	if bytes.Equal(got, f.files["film.mkv"]) {
		t.Error("the film is whole although segment 1 is gone")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	// The film starts in segment 0, behind the start header, and is the
	// last file: it spans every segment but those of the header alone.
	a, err := f.s.volume(f.film, "Film")
	if err != nil {
		t.Fatal(err)
	}
	span := a.Archive.DirFrom() + 1
	if !slices.Equal(h.gaps, []int{1}) || h.total != span || !slices.Equal(h.names, []string{"Film/film.mkv"}) {
		t.Errorf("gaps %v of %d named %v, want [1] of %d named Film/film.mkv", h.gaps, h.total, h.names, span)
	}
}

// A gap named by a file is placed within that file, not within the stream:
// "film.mkv: a short stretch at 75 %" would send a viewer to the wrong place.
func TestAGapInsideAnArchiveIsPlacedInItsFile(t *testing.T) {
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer news.Close()
	files := map[string][]byte{"a.mkv": sourcetest.Data(1_000_000, 1), "b.mkv": sourcetest.Data(1_000_016, 2)}
	film := sourcetest.UploadV2(t, news, files, nil)
	// Spec §13.4: data starts behind the 32-byte start header; a.mkv comes
	// first (smaller), padded to 16 bytes, which 1,000,000 already is.
	bl := int64(film.BlockLen())
	bOff := int64(32 + 1_000_000)
	first, last := bOff/bl, (bOff+1_000_016-1)/bl
	lost := (bOff + 500_000) / bl
	news.Remove(film.SegmentID(uint64(lost), 0))

	h := &heard{}
	var fetched atomic.Int64
	p := pool.New(news.Dial, 4, time.Minute)
	defer p.Close()
	s := New(library.Open(writeLibrary(t, library.Link{Title: "Film", Token: film})), PooledWith(p, func() int { return 0 }, hooksFor(h, &fetched)))
	readAll(t, s, resolve(t, s, "Film/b.mkv"))
	h.mu.Lock()
	defer h.mu.Unlock()
	if want := []int{int(lost - first)}; !slices.Equal(h.gaps, want) || h.total != int(last-first+1) || !slices.Equal(h.names, []string{"Film/b.mkv"}) {
		t.Fatalf("gaps %v of %d named %v, want %v of %d named Film/b.mkv", h.gaps, h.total, h.names, want, last-first+1)
	}
	if pct := h.gaps[0] * 100 / h.total; pct < 40 || pct > 60 {
		t.Errorf("the middle of b.mkv is reported at %d %%, want about 50", pct)
	}
}

func entriesOf(n int) []sevenz.Entry {
	out := make([]sevenz.Entry, n)
	for i := range out {
		out[i] = sevenz.Entry{Path: fmt.Sprintf("f%04d", i), Size: int64(i + 1)}
	}
	return out
}

func TestTheDirectoryBudgetEvictsTheOldest(t *testing.T) {
	s := New(library.Open(writeLibrary(t)), nil)
	s.dirBudget = 10
	keep := func(key string, n int) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.keepDir(key, newDirectory(entriesOf(n), sevenz.Keys{}))
	}
	held := func() []string {
		s.mu.Lock()
		defer s.mu.Unlock()
		return slices.Sorted(maps.Keys(s.dirs))
	}
	keep("a", 4)
	keep("b", 4)
	s.mu.Lock()
	s.touch(s.dirs["a"]) // a is now newer than b
	s.mu.Unlock()
	keep("c", 4)
	if got := held(); !slices.Equal(got, []string{"a", "c"}) {
		t.Errorf("12 entries over a budget of 10 hold %v, want b evicted", got)
	}
	keep("big", 25)
	if got := held(); !slices.Equal(got, []string{"big"}) || s.kept != 25 {
		t.Errorf("a directory over the budget holds %v (%d entries), want it alone", got, s.kept)
	}
	keep("d", 1)
	if got := held(); !slices.Equal(got, []string{"d"}) || s.kept != 1 {
		t.Errorf("after the big one hold %v (%d entries), want only the newest", got, s.kept)
	}

	s.dirBudget, s.dirLimit = 1000, 2
	keep("e", 1)
	keep("f", 1)
	if got := held(); !slices.Equal(got, []string{"e", "f"}) {
		t.Errorf("a count limit of 2 holds %v, want the newest two", got)
	}
}

// Spec §13.3: the archive holds names in NFC; a client may ask in NFD.
func TestAnInnerPathIsLookedUpInNFC(t *testing.T) {
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	nfc := "Übersicht/Ärger.txt"
	tok := sourcetest.UploadV2(t, news, map[string][]byte{nfc: []byte("ä")}, nil)
	p := pool.New(news.Dial, 2, time.Minute)
	t.Cleanup(func() { p.Close() })
	s := New(library.Open(writeLibrary(t, library.Link{Title: "Mappe", Token: tok})), Pooled(p, 0))

	asked := "Mappe/" + norm.NFD.String(nfc)
	if asked == "Mappe/"+nfc {
		t.Fatal("the NFD form equals the NFC form")
	}
	it, err := s.Resolve(asked)
	if err != nil || it.Inner != nfc || it.Info.Name != "Ärger.txt" {
		t.Errorf("Resolve(NFD) = %+v, %v; want %q", it, err, nfc)
	}
}

// Review focus 2 of the plan: more directories stay known than volumes.
func TestMoreDirectoriesStayKnownThanVolumes(t *testing.T) {
	titles := []string{"V1", "V2", "V3", "V4", "V5"}
	more := func(news *nntptest.Server) []library.Link {
		var links []library.Link
		for i, title := range titles {
			links = append(links, library.Link{Title: title, Token: sourcetest.UploadV2(t, news,
				map[string][]byte{"a.mkv": sourcetest.Data(100+i, int64(i))}, nil)})
		}
		return links
	}
	f := newArchiveFixture(t, Hooks{}, more)
	titles = append(titles, "Film")
	for range 2 {
		for _, title := range titles {
			if _, err := f.s.Children(resolve(t, f.s, title)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if f.opens.Load() != int32(len(titles)) {
		t.Errorf("listing %d folders twice opened %d times, want once each", len(titles), f.opens.Load())
	}
}

func TestAFailedDirectoryFetchThroughResolveIsRetried(t *testing.T) {
	f := newArchiveFixture(t, Hooks{}, nil)
	id := f.film.SegmentID(0, 0)
	art, _ := f.news.Article(id)
	f.news.Remove(id)
	if _, err := f.s.Resolve("Film/x"); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Resolve without segment 0: %v, want a fetch error", err)
	}
	f.news.Put(id, art)
	if it := resolve(t, f.s, "Film/film.mkv"); it.Info.Size != 300_000 {
		t.Errorf("after the repair: %+v", it)
	}
	if f.opens.Load() != 2 {
		t.Errorf("opened %d times, want the failure not remembered", f.opens.Load())
	}
}

// A path below a known v2 entry is answered from memory, but an entry
// added to the file since is still found.
func TestResolveFindsANewEntry(t *testing.T) {
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	film := sourcetest.UploadV2(t, news, folder(), nil)
	clip := sourcetest.Upload(t, news, []byte("clip"), "mkv")
	p := pool.New(news.Dial, 2, time.Minute)
	t.Cleanup(func() { p.Close() })
	path := writeLibrary(t, library.Link{Title: "Film", Token: film})
	s := New(library.Open(path), Pooled(p, 0))
	resolve(t, s, "Film/Subs/de.srt")

	lines := library.Link{Title: "Film", Token: film}.String() + "\n" +
		library.Link{Title: "Neu/Clip", Token: clip}.String() + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	if it := resolve(t, s, "Neu/Clip.mkv"); it.Token.String() != clip.String() {
		t.Errorf("the new entry resolved to %+v", it)
	}
	resolve(t, s, "Film/film.mkv")
}

// changedLibrary serves a v2 entry "Film" from a library file the test then
// rewrites; each rewrite changes the file's size, which the library sees
// whatever the mtime granularity.
func changedLibrary(t *testing.T) (s *Shelf, path string, film token.Token, news *nntptest.Server) {
	t.Helper()
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	film = sourcetest.UploadV2(t, news, folder(), nil)
	p := pool.New(news.Dial, 2, time.Minute)
	t.Cleanup(func() { p.Close() })
	path = writeLibrary(t, library.Link{Title: "Film", Token: film})
	s = New(library.Open(path), Pooled(p, 0))
	if it := resolve(t, s, "Film/Subs/de.srt"); it.Inner != "Subs/de.srt" {
		t.Fatalf("before the change: %+v", it)
	}
	return s, path, film, news
}

func rewrite(t *testing.T, path string, links ...library.Link) {
	t.Helper()
	var text string
	for _, l := range links {
		text += l.String() + "\n"
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The library line goes in front: behind the v2 line it would clash with
// it, and the library keeps the first of two lines on one path.
func TestALibraryEntryAddedBelowAKnownV2EntryWins(t *testing.T) {
	s, path, film, news := changedLibrary(t)
	subs := sourcetest.Upload(t, news, []byte("from the library\n"), "srt")
	rewrite(t, path, library.Link{Title: "Film/Subs/de", Token: subs}, library.Link{Title: "Film", Token: film})
	it := resolve(t, s, "Film/Subs/de.srt")
	if it.Node == nil || it.Inner != "" || it.Token.String() != subs.String() {
		t.Errorf("after the library line was added: %+v, want the library entry", it)
	}
}

func TestARemovedV2EntryStopsResolving(t *testing.T) {
	s, path, _, news := changedLibrary(t)
	other := sourcetest.Upload(t, news, []byte("other"), "mkv")
	rewrite(t, path, library.Link{Title: "Other", Token: other})
	if _, err := s.Resolve("Film/Subs/de.srt"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("after the removal: %v, want ErrNotExist", err)
	}
}

// An opener that panics must not leave its token marked as opening: every
// later call would wait on it forever.
func TestAPanickingOpenerReleasesItsToken(t *testing.T) {
	f := newArchiveFixture(t, Hooks{}, nil)
	open := f.s.open
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	f.s.open = func(tok token.Token, name string, known *Known) (Volume, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			panic("opener broke")
		}
		return open(tok, name, known)
	}
	it := resolve(t, f.s, "Clip.mkv")

	panicked := make(chan any, 1)
	go func() {
		defer func() { panicked <- recover() }()
		f.s.ReaderAt(it)
	}()
	<-started
	waiter := make(chan error, 1)
	go func() {
		_, err := f.s.ReaderAt(it)
		waiter <- err
	}()
	// Time for the waiter to park on the running open; should it come
	// late, it opens on its own and the test still holds.
	time.Sleep(20 * time.Millisecond)
	close(release)

	if p := <-panicked; p != "opener broke" {
		t.Fatalf("the caller saw %v, want the opener's panic", p)
	}
	select {
	case err := <-waiter:
		if err == nil && calls.Load() == 1 {
			t.Error("the waiter got a volume from an open that panicked")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiter is still blocked")
	}
	if got := readAll(t, f.s, it); !bytes.Equal(got, f.clips["Clip.mkv"]) {
		t.Error("the next open does not serve the entry")
	}
}
