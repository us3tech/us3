//go:build manual

package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/source/sourcetest"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/pool"
	"github.com/us3tech/us3/internal/turbine/settings"
	"github.com/us3tech/us3/internal/turbine/shelf"
	"github.com/us3tech/us3/internal/turbine/status"
	"github.com/us3tech/us3/internal/turbine/stream"
)

// The acceptance run of docs/spike-7z.md, "Reading in turbine". The articles
// come from TestExportV2ForDownloaders in internal/pumpwerk/upload, which
// this package may not import (internal/shared/layering); the export
// directory is the hand-over:
//
//	US3_EXPORT_DIR=/abs/export US3_EXPORT_SRC=/abs/folder go test -tags manual -run TestExportV2ForDownloaders ./internal/pumpwerk/upload
//	US3_ACCEPT_EXPORT=/abs/export US3_ACCEPT_SRC=/abs/folder go test -tags manual -v -run TestAcceptance ./internal/turbine/web
//
// US3_ACCEPT_HOLD=90s keeps the interface open that long after the WebDAV
// checks, on 127.0.0.1, for a WebDAV client outside the test;
// US3_ACCEPT_DAMAGED=/abs/file.mkv keeps the video as played with three
// segments lost, for a player to judge.

const acceptTitle = "Gipfel über Zermatt"

type acceptance struct {
	t       *testing.T
	news    *nntptest.Server
	tok     token.Token
	clip    token.Token
	clipSrc []byte
	dir     string
	libPath string
	src     map[string][]byte // path inside the folder → content
	dirs    []string
	video   string
	videoAt int64 // the video's offset in the stream
	removed map[string]string
}

func newAcceptance(t *testing.T) *acceptance {
	t.Helper()
	export, srcDir := os.Getenv("US3_ACCEPT_EXPORT"), os.Getenv("US3_ACCEPT_SRC")
	if export == "" || srcDir == "" {
		t.Skip("US3_ACCEPT_EXPORT and US3_ACCEPT_SRC not set")
	}
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	a := &acceptance{t: t, news: news, dir: t.TempDir(), src: map[string][]byte{}, removed: map[string]string{}}

	type entry struct {
		ID   string `json:"id"`
		File string `json:"file"`
	}
	var m struct {
		Token      string  `json:"token"`
		StreamSize int64   `json:"stream_size"`
		Data       []entry `json:"data"`
		DirCopies  []entry `json:"dir_copies"`
	}
	b, err := os.ReadFile(filepath.Join(export, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if a.tok, err = token.ParseToken(m.Token); err != nil {
		t.Fatal(err)
	}
	if m.StreamSize != a.tok.StreamSize() {
		t.Fatalf("manifest.json names a %d-byte stream, its token a %d-byte one: rerun TestExportV2ForDownloaders", m.StreamSize, a.tok.StreamSize())
	}
	// Exactly what the writer posted, PAR2 left out: turbine never reads it.
	for _, e := range append(m.Data, m.DirCopies...) {
		art, err := os.ReadFile(filepath.Join(export, "articles", e.File))
		if err != nil {
			t.Fatal(err)
		}
		news.Put("<"+e.ID+">", string(art))
	}
	t.Logf("stand-in news server holds %d data and %d directory copy articles", len(m.Data), len(m.DirCopies))

	tree, err := sevenz.ScanDir(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := sevenz.Arrange(tree.Entries)
	if err != nil {
		t.Fatal(err)
	}
	if size, err := sevenz.StreamSize(entries); err != nil || size != a.tok.StreamSize() {
		t.Fatalf("%s makes a %d-byte stream (%v), the export holds a %d-byte one: US3_ACCEPT_SRC is not the folder US3_ACCEPT_EXPORT was made from",
			srcDir, size, err, a.tok.StreamSize())
	}
	// Spec §13.4/§13.5: the files follow the 32-byte start header in this
	// order, each padded to 16.
	off := int64(32)
	for _, e := range entries {
		if e.Dir {
			a.dirs = append(a.dirs, e.Path)
			continue
		}
		d, err := os.ReadFile(filepath.Join(srcDir, filepath.FromSlash(e.Path)))
		if err != nil {
			t.Fatal(err)
		}
		a.src[e.Path] = d
		if len(d) > len(a.src[a.video]) {
			a.video, a.videoAt = e.Path, off
		}
		off += (e.Size + 15) &^ 15
	}

	a.clipSrc = sourcetest.Data(2_000_000, 9)
	a.clip = sourcetest.Upload(t, news, a.clipSrc, "mkv")
	a.libPath = filepath.Join(a.dir, "library")
	lib := library.Link{Title: "Clip", Token: a.clip}.String() + "\n" +
		library.Link{Title: acceptTitle, Token: a.tok}.String() + "\n"
	if err := os.WriteFile(a.libPath, []byte(lib), 0o600); err != nil {
		t.Fatal(err)
	}
	return a
}

// serve starts a turbine interface on the library, as cmd/turbine wires it;
// a second call is turbine started again.
func (a *acceptance) serve(mount func(string, *shelf.Shelf, <-chan struct{}) error, mountDir string) (*Server, string) {
	a.t.Helper()
	host, port := a.news.HostPort()
	acc := library.Access{Host: host, Port: port, Plain: true, Connections: 8}
	set := settings.Default()
	set.Mount = mountDir
	s := New(Options{
		LibraryPath: a.libPath, AccessPath: filepath.Join(a.dir, "access"),
		SettingsPath: filepath.Join(a.dir, "settings"),
		Access:       acc, FileAccess: acc, Settings: set, Port: 8765, Mount: mount,
	})
	srv := httptest.NewServer(s.Handler())
	a.t.Cleanup(func() { srv.Close(); s.Close() })
	return s, srv.URL
}

func (a *acceptance) fetches() int { return len(a.news.Fetched()) }

func (a *acceptance) fetchedSince(from int, ids ...string) int {
	n := 0
	for _, x := range a.news.Fetched()[from:] {
		if slices.Contains(ids, x) {
			n++
		}
	}
	return n
}

// asked tells, per generation, how often segment i was asked for since from.
func (a *acceptance) asked(from, i int) map[int]int {
	out := map[int]int{}
	for gen := range 256 {
		if n := a.fetchedSince(from, a.tok.SegmentID(uint64(i), uint8(gen))); n > 0 {
			out[gen] = n
		}
	}
	return out
}

func (a *acceptance) remove(ids ...string) {
	for _, id := range ids {
		art, ok := a.news.Article(id)
		if !ok {
			a.t.Fatalf("remove %s: not held", id)
		}
		a.removed[id] = art
		a.news.Remove(id)
	}
}

func (a *acceptance) restore() {
	for id, art := range a.removed {
		a.news.Put(id, art)
	}
	clear(a.removed)
}

// dirSegments are segment 0 and the segments from the header on (Spec §13.7).
func (a *acceptance) dirSegments() []int {
	bl := int64(a.tok.BlockLen())
	var data int64
	for _, d := range a.src {
		data += (int64(len(d)) + 15) &^ 15
	}
	out := []int{0}
	for i := int((32 + data) / bl); i < int(a.tok.NSeg()); i++ {
		if i > 0 {
			out = append(out, i)
		}
	}
	return out
}

func (a *acceptance) dirIDs() []string {
	var ids []string
	for _, i := range a.dirSegments() {
		ids = append(ids, a.tok.SegmentID(uint64(i), 0), a.tok.SegmentID(uint64(i), 1))
	}
	return ids
}

func do(t *testing.T, method, u string, body io.Reader, header ...string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, u, body)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, b
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:8])
}

func davPath(p string) string {
	levels := strings.Split(p, "/")
	for i, l := range levels {
		levels[i] = url.PathEscape(l)
	}
	return "/dav/" + strings.Join(levels, "/")
}

type multistatus struct {
	Responses []struct {
		Href   string    `xml:"href"`
		Length string    `xml:"propstat>prop>getcontentlength"`
		Coll   *struct{} `xml:"propstat>prop>resourcetype>collection"`
	} `xml:"response"`
}

// propfind returns path → size (-1 for a folder) of what a Depth 1 PROPFIND
// lists below p. It reports failures as an error rather than through a
// testing.T: f) calls it from goroutines of its own.
func propfind(base, p string) (int, map[string]int64, error) {
	req, err := http.NewRequest("PROPFIND", base+davPath(p)+"/", nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Depth", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, err
	}
	code := resp.StatusCode
	if code != http.StatusMultiStatus {
		return code, nil, nil
	}
	var ms multistatus
	if err := xml.Unmarshal(body, &ms); err != nil {
		return code, nil, fmt.Errorf("PROPFIND %s: %w", p, err)
	}
	out := map[string]int64{}
	for _, r := range ms.Responses {
		h, err := url.PathUnescape(r.Href)
		if err != nil {
			return code, nil, err
		}
		h = strings.Trim(strings.TrimPrefix(h, "/dav/"), "/")
		if h == p {
			continue
		}
		h = strings.TrimPrefix(h, p+"/")
		if r.Coll != nil {
			out[h] = -1
			continue
		}
		n, err := strconv.ParseInt(r.Length, 10, 64)
		if err != nil {
			return code, nil, fmt.Errorf("PROPFIND %s: %s has length %q", p, h, r.Length)
		}
		out[h] = n
	}
	return code, out, nil
}

// mustPropfind is propfind on the test's own goroutine.
func mustPropfind(t *testing.T, base, p string) (int, map[string]int64) {
	t.Helper()
	code, list, err := propfind(base, p)
	if err != nil {
		t.Fatal(err)
	}
	return code, list
}

// members are the names directly below folder p ("" for the root) that the
// source and its empty folders imply, and the subfolders among them.
func (a *acceptance) members(p string) (names, folders []string) {
	add := func(path string, dir bool) {
		rest, ok := path, p == ""
		if !ok {
			rest, ok = strings.CutPrefix(path, p+"/")
		}
		if !ok {
			return
		}
		name, _, sub := strings.Cut(rest, "/")
		if !slices.Contains(names, name) {
			names = append(names, name)
			if sub || dir {
				folders = append(folders, name)
			}
		}
	}
	for path := range a.src {
		add(path, false)
	}
	for _, d := range a.dirs {
		add(d, true)
	}
	slices.Sort(names)
	slices.Sort(folders)
	return names, folders
}

// dirFetchedOnce fails unless every generation 0 directory article was
// fetched exactly once since from, and no other directory article at all.
func (a *acceptance) dirFetchedOnce(from int) error {
	per := map[string]int{}
	for _, id := range a.news.Fetched()[from:] {
		if slices.Contains(a.dirIDs(), id) {
			per[id]++
		}
	}
	if len(per) == 0 {
		return fmt.Errorf("no directory article fetched")
	}
	for _, i := range a.dirSegments() {
		if n := per[a.tok.SegmentID(uint64(i), 0)]; n != 1 {
			return fmt.Errorf("segment %d, generation 0, fetched %d times, want once", i, n)
		}
	}
	if len(per) != len(a.dirSegments()) {
		return fmt.Errorf("directory articles fetched %v, want generation 0 of %v", per, a.dirSegments())
	}
	return nil
}

var browseLink = regexp.MustCompile(`href="/library/browse\?path=([^"]*)"`)

// browseLinks are the folders a page links to.
func browseLinks(t *testing.T, body []byte) []string {
	t.Helper()
	var out []string
	for _, m := range browseLink.FindAllSubmatch(body, -1) {
		p, err := url.QueryUnescape(html.UnescapeString(string(m[1])))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// gaps records turbine's own log line for every filled segment.
type gaps struct {
	slog.Handler
	mu    sync.Mutex
	names []string
	segs  []int
}

func (g *gaps) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == "segment_missing_filled" {
		var name string
		var seg int
		r.Attrs(func(at slog.Attr) bool {
			switch at.Key {
			case "entry":
				name = at.Value.String()
			case "segment":
				seg = int(at.Value.Int64())
			}
			return true
		})
		g.mu.Lock()
		g.names, g.segs = append(g.names, name), append(g.segs, seg)
		g.mu.Unlock()
	}
	return g.Handler.Handle(ctx, r)
}

func TestAcceptance(t *testing.T) {
	a := newAcceptance(t)
	g := &gaps{Handler: slog.NewTextHandler(io.Discard, nil)}
	old := slog.Default()
	slog.SetDefault(slog.New(g))
	t.Cleanup(func() { slog.SetDefault(old) })

	// a) the source
	var total int64
	for _, p := range slices.Sorted(func(yield func(string) bool) {
		for p := range a.src {
			if !yield(p) {
				return
			}
		}
	}) {
		total += int64(len(a.src[p]))
		t.Logf("a) source %q: %d bytes, sha256 %s…", p, len(a.src[p]), sum(a.src[p]))
	}
	t.Logf("a) empty folders %q; video %q at stream offset %d; stream %d bytes, %d segments of %d, directory segments %v",
		a.dirs, a.video, a.videoAt, a.tok.StreamSize(), a.tok.NSeg(), a.tok.BlockLen(), a.dirSegments())

	s, base := a.serve(nil, "")

	// b) web interface
	before := a.fetches()
	code, _, body := do(t, "GET", base+"/", nil)
	browse := "/library/browse?path=" + url.QueryEscape(acceptTitle)
	folders := browseLinks(t, body)
	// The version 1 entry carries the attribute; without it the check below
	// would pass on a page that has no play buttons at all.
	if !strings.Contains(string(body), `data-play="Clip.mkv"`) {
		t.Error("b) library page: the version 1 entry has no play button")
	}
	if code != http.StatusOK || !slices.Contains(folders, acceptTitle) ||
		strings.Contains(string(body), `data-play="`+html.EscapeString(acceptTitle)+`"`) {
		t.Errorf("b) library page: %d, entry not a folder or playable", code)
	}
	t.Logf("b) library page %d, folders linked %q, %d articles fetched", code, folders, a.fetches()-before)
	if a.fetches() != before {
		t.Error("b) listing the library fetched articles")
	}
	before = a.fetches()
	code, _, body = do(t, "GET", base+browse, nil)
	if code != http.StatusOK {
		t.Errorf("b) folder page: %d, want 200", code)
	}
	if err := a.dirFetchedOnce(before); err != nil || a.fetches()-before != len(a.dirSegments()) {
		t.Errorf("b) folder page: %v; %d articles fetched, want the %d directory articles", err, a.fetches()-before, len(a.dirSegments()))
	}
	videoPath := acceptTitle + "/" + a.video
	if !strings.Contains(string(body), `data-play="`+html.EscapeString(videoPath)+`"`) {
		t.Errorf("b) folder page: the video %q has no play button", a.video)
	}
	for p := range a.src {
		if strings.Contains(p, "/") {
			continue
		}
		if !strings.Contains(string(body), `<span class="name">`+html.EscapeString(p)+`</span>`) {
			t.Errorf("b) folder page lacks %q", p)
		}
		if p != a.video && strings.Contains(string(body), `data-play="`+html.EscapeString(acceptTitle+"/"+p)+`"`) {
			t.Errorf("b) folder page: %q has a play button", p)
		}
	}
	t.Logf("b) folder page %d, %d articles fetched (directory segments %d)", code, a.fetches()-before,
		a.fetchedSince(before, a.dirIDs()...))
	_, subs := a.members("")
	for _, d := range subs {
		files, _ := a.members(d)
		code, _, body := do(t, "GET", base+"/library/browse?path="+url.QueryEscape(acceptTitle+"/"+d), nil)
		for _, f := range files {
			if code != http.StatusOK || !strings.Contains(string(body), `<span class="name">`+html.EscapeString(f)+`</span>`) &&
				!slices.Contains(browseLinks(t, body), acceptTitle+"/"+d+"/"+f) {
				t.Errorf("b) subfolder page %q: %d, lacks %q", d, code, f)
			}
		}
		t.Logf("b) subfolder page %q: %d, lists %q", d, code, files)
	}
	code, _, body = do(t, "POST", base+"/library/play", strings.NewReader(url.Values{"path": {videoPath}}.Encode()),
		"Content-Type", "application/x-www-form-urlencoded")
	if code != http.StatusOK {
		t.Fatalf("b) play ticket: %d %s", code, body)
	}
	play := strings.TrimSpace(string(body))
	video := a.src[a.video]
	bl := int64(a.tok.BlockLen())
	boundary := (a.videoAt/bl+40)*bl - a.videoAt // a segment boundary inside the video
	for _, r := range [][2]int64{{0, 65535}, {boundary - 1000, boundary + 999}, {int64(len(video)) - 4096, int64(len(video)) - 1}} {
		before = a.fetches()
		code, h, got := do(t, "GET", play, nil, "Range", fmt.Sprintf("bytes=%d-%d", r[0], r[1]))
		ok := code == http.StatusPartialContent && string(got) == string(video[r[0]:r[1]+1])
		t.Logf("b) play range %d-%d: %d %s, %d bytes, equal %v, %d articles fetched", r[0], r[1], code,
			h.Get("Content-Range"), len(got), ok, a.fetches()-before)
		if !ok {
			t.Errorf("b) range %d-%d wrong", r[0], r[1])
		}
	}
	before = a.fetches()
	start := time.Now()
	code, h, got := do(t, "GET", play, nil)
	t.Logf("b) play whole: %d, %s, %d bytes in %v, sha256 %s… (source %s…), %d articles fetched", code,
		h.Get("Content-Type"), len(got), time.Since(start).Round(time.Millisecond), sum(got), sum(video), a.fetches()-before)
	if code != http.StatusOK || h.Get("Content-Type") != stream.MIME(strings.ToLower(strings.TrimPrefix(filepath.Ext(a.video), "."))) || string(got) != string(video) {
		t.Error("b) the whole video differs from the source or has the wrong type")
	}

	// c) WebDAV
	code, list := mustPropfind(t, base, acceptTitle)
	t.Logf("c) PROPFIND Depth 1 %q: %d, %v", acceptTitle, code, list)
	names, subdirs := a.members("")
	if code != http.StatusMultiStatus || len(list) != len(names) {
		t.Errorf("c) PROPFIND %q: %d with %d members, want 207 with %d", acceptTitle, code, len(list), len(names))
	}
	for _, d := range subdirs {
		if v, ok := list[d]; !ok || v != -1 {
			t.Errorf("c) %q is not listed as a collection", d)
		}
	}
	sub := map[string]int64{}
	for _, d := range subdirs {
		c, l := mustPropfind(t, base, acceptTitle+"/"+d)
		t.Logf("c) PROPFIND Depth 1 %q: %d, %v", acceptTitle+"/"+d, c, l)
		want, _ := a.members(d)
		if c != http.StatusMultiStatus || len(l) != len(want) {
			t.Errorf("c) PROPFIND %q: %d with %d members, want 207 with %d", d, c, len(l), len(want))
		}
		for k, v := range l {
			sub[d+"/"+k] = v
		}
	}
	for p, d := range a.src {
		size, ok := list[p]
		if !ok {
			size, ok = sub[p]
		}
		if !ok || size != int64(len(d)) {
			t.Errorf("c) PROPFIND lists %q as %d (%v), want %d", p, size, ok, len(d))
		}
		code, _, got := do(t, "GET", base+davPath(acceptTitle+"/"+p), nil)
		t.Logf("c) GET %q: %d, %d bytes, equal %v", p, code, len(got), string(got) == string(d))
		if code != http.StatusOK || string(got) != string(d) {
			t.Errorf("c) GET %q differs", p)
		}
	}
	for _, d := range a.dirs {
		if v, ok := list[d]; !ok || v != -1 {
			t.Errorf("c) the empty folder %q is not listed as a folder", d)
		}
	}
	if hold, err := time.ParseDuration(os.Getenv("US3_ACCEPT_HOLD")); err == nil {
		t.Logf("c) holding the interface at %s for %v; WebDAV at %s%s/", base, hold, base, davPath(acceptTitle))
		fmt.Fprintf(os.Stderr, "ACCEPT_ADDRESS %s\n", base)
		time.Sleep(hold)
	}

	// e) turbine stream
	p := pool.New(a.news.Dial, 8, time.Minute)
	t.Cleanup(func() { p.Close() })
	before = a.fetches()
	sh, err := stream.Handler(a.tok, source.NewPooled(a.tok, p), 8)
	if err != nil {
		t.Fatalf("e) stream: %v", err)
	}
	folder, ok := sh.(*stream.Folder)
	media, one := "", false
	if ok {
		media, one = folder.Media()
	}
	if err := a.dirFetchedOnce(before); err != nil {
		t.Errorf("e) opening the stream: %v", err)
	}
	ss := httptest.NewServer(sh)
	t.Cleanup(ss.Close)
	code, _, body = do(t, "GET", ss.URL+"/", nil)
	listed := 0
	for p := range a.src {
		if strings.Contains(string(body), html.EscapeString(strings.Split(p, "/")[0])) {
			listed++
		}
	}
	t.Logf("e) stream: folder %v, list %d (%d of %d paths' first level named), media %q (%v), %d articles fetched to open",
		ok, code, listed, len(a.src), media, one, a.fetchedSince(before, a.dirIDs()...))
	if !ok || !one || media != a.video || code != http.StatusOK || listed != len(a.src) {
		t.Error("e) stream does not offer the folder and its one media file")
	}
	r0 := boundary - 1000
	code, h, got = do(t, "GET", ss.URL+stream.URLPath(media), nil, "Range", fmt.Sprintf("bytes=%d-%d", r0, r0+99_999))
	t.Logf("e) stream %s range %d-%d: %d %s %s, equal %v", stream.URLPath(media), r0, r0+99_999, code,
		h.Get("Content-Type"), h.Get("Content-Range"), string(got) == string(video[r0:r0+100_000]))
	if code != http.StatusPartialContent || string(got) != string(video[r0:r0+100_000]) {
		t.Error("e) stream range wrong")
	}

	// f) 20 concurrent PROPFINDs on a freshly started turbine
	_, fresh := a.serve(nil, "")
	before = a.fetches()
	var wg sync.WaitGroup
	codes := make([]int, 20)
	errs := make([]error, 20)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _, errs[i] = propfind(fresh, acceptTitle)
		}()
	}
	wg.Wait()
	per := map[string]int{}
	for _, id := range a.news.Fetched()[before:] {
		if slices.Contains(a.dirIDs(), id) {
			per[id]++
		}
	}
	t.Logf("f) 20 concurrent PROPFINDs: codes %v; directory articles fetched %v; %d articles in all", slices.Compact(slices.Sorted(slices.Values(codes))), per, a.fetches()-before)
	for i, c := range codes {
		if c != http.StatusMultiStatus || errs[i] != nil {
			t.Errorf("f) PROPFIND %d: %d, %v; want 207", i, c, errs[i])
		}
	}
	if err := a.dirFetchedOnce(before); err != nil {
		t.Errorf("f) %v", err)
	}

	// g) three data segments of the video lost
	first := int(a.videoAt/bl) + 1
	lost := []int{first + 9, first + 39, first + 69}
	for _, i := range lost {
		if slices.Contains(a.dirSegments(), i) {
			t.Fatalf("g) segment %d is a directory segment", i)
		}
		a.remove(a.tok.SegmentID(uint64(i), 0))
	}
	notices := len(s.st.Notices())
	before = a.fetches()
	code, _, got = do(t, "GET", play, nil)
	if out := os.Getenv("US3_ACCEPT_DAMAGED"); out != "" {
		if err := os.WriteFile(out, got, 0o644); err != nil {
			t.Error(err)
		}
	}
	var outside, inside int
	var spans []string
	for _, i := range lost {
		lo, hi := int64(i)*bl-a.videoAt, int64(i+1)*bl-a.videoAt+16 // CBC carries one block on (Spec §13.9)
		d0, d1, n := int64(-1), int64(-1), 0
		for o := lo; o < hi && o < int64(len(got)); o++ {
			if got[o] != video[o] {
				if d0 < 0 {
					d0 = o
				}
				d1, n = o, n+1
			}
		}
		inside += n
		spans = append(spans, fmt.Sprintf("segment %d: video bytes %d-%d, %d differ, first %d last %d", i, lo, hi-1, n, d0, d1))
	}
	for o := range got {
		if got[o] != video[o] {
			in := false
			for _, i := range lost {
				if int64(o) >= int64(i)*bl-a.videoAt && int64(o) < int64(i+1)*bl-a.videoAt+16 {
					in = true
				}
			}
			if !in {
				outside++
			}
		}
	}
	var gapNotices []status.Notice
	for _, n := range s.st.Notices()[:len(s.st.Notices())-notices] {
		if n.Kind == status.Gap {
			gapNotices = append(gapNotices, n)
		}
	}
	g.mu.Lock()
	t.Logf("g) lost %v: play whole %d, %d bytes (source %d), %d bytes differ inside the lost segments (+16), %d outside; %d articles fetched",
		lost, code, len(got), len(video), inside, outside, a.fetches()-before)
	for _, s := range spans {
		t.Logf("g)   %s", s)
	}
	for _, i := range lost {
		t.Logf("g)   segment %d asked per generation: %v", i, a.asked(before, i))
	}
	t.Logf("g) gap log lines %d: segments %v, entries %q; status notices %d: %+v", len(g.names), g.segs, g.names, len(gapNotices), gapNotices)
	if code != http.StatusOK || len(got) != len(video) || inside == 0 || outside != 0 {
		t.Error("g) the gap is not as specified")
	}
	if !slices.Equal(slices.Sorted(slices.Values(g.segs)), lost) {
		t.Errorf("g) gap log lines for segments %v, want %v", g.segs, lost)
	}
	if len(gapNotices) != 3 {
		t.Errorf("g) %d gap notices, want 3", len(gapNotices))
	}
	for _, i := range lost {
		if asked := a.asked(before, i); !slices.Equal(slices.Sorted(maps.Keys(asked)), []int{0, 1, 2, 3, 4, 5, 6, 7, 8}) {
			t.Errorf("g) segment %d asked in generations %v, want 0 to 8", i, asked)
		}
	}
	for _, n := range g.names {
		if n != videoPath {
			t.Errorf("g) gap names %q, want %q", n, videoPath)
		}
	}
	g.mu.Unlock()
	a.restore()

	// h) directory segment lost in both generations; i) restored
	for _, v := range []struct {
		name string
		seg  int
	}{{"segment 0", 0}, {"last segment", int(a.tok.NSeg()) - 1}} {
		a.remove(a.tok.SegmentID(uint64(v.seg), 0), a.tok.SegmentID(uint64(v.seg), 1))
		before = a.fetches()
		code, _, _ = do(t, "GET", base+browse, nil)
		t.Logf("h) %s lost, turbine that opened the folder before: folder page %d, %d articles fetched", v.name, code, a.fetches()-before)
		if code != http.StatusOK || a.fetches() != before {
			t.Errorf("h) %s lost: the turbine that opened the folder answered %d and fetched %d articles, want 200 and none", v.name, code, a.fetches()-before)
		}

		_, again := a.serve(nil, "")
		before = a.fetches()
		code, _, body = do(t, "GET", again+"/", nil)
		lib := code == http.StatusOK && slices.Contains(browseLinks(t, body), acceptTitle)
		cf, _, body := do(t, "GET", again+browse, nil)
		sentence := strings.Contains(string(body), html.EscapeString("The contents of this folder could not be fetched from the news server. Try again in a moment."))
		cp, _ := mustPropfind(t, again, acceptTitle)
		cg, _, _ := do(t, "GET", again+davPath(videoPath), nil)
		_, _, tk := do(t, "POST", again+"/library/play", strings.NewReader(url.Values{"path": {"Clip.mkv"}}.Encode()),
			"Content-Type", "application/x-www-form-urlencoded")
		dirAsked := a.asked(before, v.seg)
		cc, _, clip := do(t, "GET", strings.TrimSpace(string(tk)), nil)
		t.Logf("h) %s lost, turbine started again: library %d (folder listed %v); folder page %d (sentence %v); PROPFIND %d; WebDAV GET video %d; lost segment asked per generation %v; Clip plays %d, equal %v; %d articles fetched in all",
			v.name, code, lib, cf, sentence, cp, cg, dirAsked, cc, string(clip) == string(a.clipSrc), a.fetches()-before)
		if !lib || cf != http.StatusBadGateway || !sentence || cp != http.StatusBadGateway || cg != http.StatusBadGateway ||
			cc != http.StatusOK || string(clip) != string(a.clipSrc) {
			t.Errorf("h) %s: not as specified", v.name)
		}

		a.restore()
		before = a.fetches()
		cf, _, _ = do(t, "GET", again+browse, nil)
		cp, _ = mustPropfind(t, again, acceptTitle)
		cg, _, got = do(t, "GET", again+davPath(videoPath), nil)
		t.Logf("i) %s restored, same turbine: folder page %d, PROPFIND %d, WebDAV GET video %d equal %v, %d articles fetched",
			v.name, cf, cp, cg, string(got) == string(video), a.fetches()-before)
		if cf != http.StatusOK || cp != http.StatusMultiStatus || string(got) != string(video) {
			t.Errorf("i) %s: the folder does not open again", v.name)
		}
	}
	for gen := range 2 {
		id := a.tok.SegmentID(0, uint8(gen))
		a.remove(id)
		_, again := a.serve(nil, "")
		before = a.fetches()
		cf, _, _ := do(t, "GET", again+browse, nil)
		var asked []string
		for _, x := range a.news.Fetched()[before:] {
			if slices.Contains(a.dirIDs(), x) {
				asked = append(asked, x)
			}
		}
		seg0 := a.asked(before, 0)
		t.Logf("h) only generation %d of segment 0 lost, turbine started again: folder page %d, %d articles fetched, segment 0 asked per generation %v, directory articles asked %d", gen, cf, a.fetches()-before, seg0, len(asked))
		if cf != http.StatusOK {
			t.Errorf("h) one copy of segment 0 should do, generation %d lost", gen)
		}
		// Generation 0 is always tried first; generation 1 only when it fails.
		if other := 1 - gen; seg0[other] == 0 || gen == 0 && seg0[0] == 0 || gen == 1 && seg0[1] != 0 {
			t.Errorf("h) generation %d of segment 0 lost: asked %v, want generation %d to serve", gen, seg0, other)
		}
		a.restore()
	}
}
