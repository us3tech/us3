package dav

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/source/sourcetest"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/zipaes"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/pool"
)

const release = "Mountain.Hike.2026.1080p"

type fixture struct {
	srv     *httptest.Server
	libPath string
	tok     token.Token
	data    []byte
	dials   *atomic.Int32
	news    *nntptest.Server
}

func newFixture(t *testing.T, auth string) *fixture {
	t.Helper()
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	data := sourcetest.Data(700_000, 1)
	tok := sourcetest.Upload(t, news, data, "mkv")

	libPath := filepath.Join(t.TempDir(), "library")
	lines := []string{"# test library",
		library.Link{Title: release, Token: tok}.String(),
		library.Link{Title: "Series/Sintel/S01E01", Token: tok}.String()}
	if err := os.WriteFile(libPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	dials := &atomic.Int32{}
	p := pool.New(func() (*nntp.Conn, error) {
		dials.Add(1)
		return news.Dial()
	}, 4, time.Minute)
	t.Cleanup(func() { p.Close() })

	srv := httptest.NewServer(Handler(NewFS(library.Open(libPath), Pooled(p, 4)), auth))
	t.Cleanup(srv.Close)
	return &fixture{srv, libPath, tok, data, dials, news}
}

type multistatus struct {
	Responses []struct {
		Href     string `xml:"href"`
		Propstat []struct {
			Length     string    `xml:"prop>getcontentlength"`
			Type       string    `xml:"prop>getcontenttype"`
			Collection *struct{} `xml:"prop>resourcetype>collection"`
		} `xml:"propstat"`
	} `xml:"response"`
}

func (f *fixture) propfind(t *testing.T, path, depth string) multistatus {
	t.Helper()
	req, _ := http.NewRequest("PROPFIND", f.srv.URL+path, nil)
	req.Header.Set("Depth", depth)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusMultiStatus {
		t.Fatalf("PROPFIND %s: %d\n%s", path, resp.StatusCode, body)
	}
	var ms multistatus
	if err := xml.Unmarshal(body, &ms); err != nil {
		t.Fatalf("PROPFIND %s: %v\n%s", path, err, body)
	}
	return ms
}

func (m multistatus) find(t *testing.T, suffix string) (length, ctype string, dir bool) {
	t.Helper()
	for _, r := range m.Responses {
		if strings.HasSuffix(r.Href, suffix) {
			for _, ps := range r.Propstat {
				if ps.Length != "" {
					length = ps.Length
				}
				if ps.Type != "" {
					ctype = ps.Type
				}
				dir = dir || ps.Collection != nil
			}
			return length, ctype, dir
		}
	}
	t.Fatalf("no response for %s", suffix)
	return
}

// Plex rescans a library regularly; a scan that fetched articles would be
// unusable (docs/webdav-design.md §3).
func TestPropfindListsTheLibraryWithoutTouchingUsenet(t *testing.T) {
	f := newFixture(t, "")

	root := f.propfind(t, "/", "1")
	length, ctype, _ := root.find(t, "/"+release+".mkv")
	if length != "700000" || ctype != "video/x-matroska" {
		t.Errorf("entry: length %q, type %q", length, ctype)
	}
	if _, _, dir := root.find(t, "/Series/"); !dir {
		t.Error("Series is not a collection")
	}
	f.propfind(t, "/Series/Sintel/", "1").find(t, "/S01E01.mkv")

	if n := f.dials.Load(); n != 0 {
		t.Errorf("PROPFIND dialled %d connections, want none", n)
	}
}

func TestGetServesTheVideoWithRanges(t *testing.T) {
	f := newFixture(t, "")
	req, _ := http.NewRequest("GET", f.srv.URL+"/"+release+".mkv", nil)
	req.Header.Set("Range", "bytes=131000-400000")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if !bytes.Equal(body, f.data[131000:400001]) {
		t.Error("range bytes differ")
	}
	if ct := resp.Header.Get("Content-Type"); ct != "video/x-matroska" {
		t.Errorf("Content-Type %q", ct)
	}
}

func TestWritesAreRefused(t *testing.T) {
	f := newFixture(t, "")
	before, _ := os.ReadFile(f.libPath)
	for _, c := range []struct{ method, path, dest string }{
		{"PUT", "/new.mkv", ""},
		{"MKCOL", "/Movies/", ""},
		{"DELETE", "/Series/", ""},
		{"MOVE", "/" + release + ".mkv", "/moved.mkv"},
	} {
		req, _ := http.NewRequest(c.method, f.srv.URL+c.path, strings.NewReader("x"))
		if c.dest != "" {
			req.Header.Set("Destination", f.srv.URL+c.dest)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Errorf("%s %s: %d, want a refusal", c.method, c.path, resp.StatusCode)
		}
	}
	after, _ := os.ReadFile(f.libPath)
	if !bytes.Equal(before, after) {
		t.Error("the library file changed")
	}
	f.propfind(t, "/", "1").find(t, "/"+release+".mkv")
}

// appendLink adds a line to the library and moves its mtime a minute into the
// future, so Library.Refresh sees a change on its next stat even when the
// write lands within the file system's timestamp resolution.
func appendLink(t *testing.T, path string, link library.Link) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(link.String() + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

func TestLibraryChangesShowWithoutRestart(t *testing.T) {
	f := newFixture(t, "")
	f.propfind(t, "/", "1")

	appendLink(t, f.libPath, library.Link{Title: "Late Addition", Token: f.tok})

	f.propfind(t, "/", "1").find(t, "/Late%20Addition.mkv")
}

// A client can stay inside one subfolder for as long as it runs — a media
// server pointed at a series, a Finder window left open — and never touch
// "/" again. It must still see a new entry there without a restart.
func TestLibraryChangesShowInASubfolder(t *testing.T) {
	f := newFixture(t, "")
	f.propfind(t, "/Series/Sintel/", "1")

	appendLink(t, f.libPath, library.Link{Title: "Series/Sintel/S01E02", Token: f.tok})

	f.propfind(t, "/Series/Sintel/", "1").find(t, "/S01E02.mkv")
}

func TestBasicAuth(t *testing.T) {
	f := newFixture(t, "u:p")
	for _, c := range []struct {
		user, pass string
		set        bool
		want       int
	}{
		{"", "", false, http.StatusUnauthorized},
		{"u", "wrong", true, http.StatusUnauthorized},
		{"u", "p", true, http.StatusOK},
	} {
		req, _ := http.NewRequest("HEAD", f.srv.URL+"/"+release+".mkv", nil)
		if c.set {
			req.SetBasicAuth(c.user, c.pass)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s:%s → %d, want %d", c.user, c.pass, resp.StatusCode, c.want)
		}
		if c.want == http.StatusUnauthorized && resp.Header.Get("WWW-Authenticate") == "" {
			t.Error("401 without WWW-Authenticate: clients will not ask for credentials")
		}
	}
}

func TestParallelRangesOnOneEntry(t *testing.T) {
	f := newFixture(t, "")
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			from := i * 80_000
			to := from + 60_000
			req, _ := http.NewRequest("GET", f.srv.URL+"/Series/Sintel/S01E01.mkv", nil)
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, to))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if !bytes.Equal(body, f.data[from:to+1]) {
				t.Errorf("range %d-%d differs", from, to)
			}
		}()
	}
	wg.Wait()
}

// RFC 4918 §9.1: a server may refuse Depth: infinity. A title can nest
// folders arbitrarily, and a single request walking all of them is what a
// malformed library would turn into an endless answer.
func TestPropfindWithInfiniteDepthIsRefused(t *testing.T) {
	f := newFixture(t, "")
	for _, depth := range []string{"", "infinity", "Infinity"} {
		req, _ := http.NewRequest("PROPFIND", f.srv.URL+"/", nil)
		if depth != "" {
			req.Header.Set("Depth", depth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("Depth %q: %d, want 403", depth, resp.StatusCode)
		}
	}
	f.propfind(t, "/", "1")
	f.propfind(t, "/", "0")
}

// Players and Finder send HEAD before reading; answering it must not fetch
// anything either.
func TestHeadDoesNotTouchUsenet(t *testing.T) {
	f := newFixture(t, "")
	for _, p := range []string{"/" + release + ".mkv", "/Series/Sintel/S01E01.mkv"} {
		resp, err := http.Head(f.srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ContentLength != 700_000 {
			t.Errorf("HEAD %s: %d, length %d", p, resp.StatusCode, resp.ContentLength)
		}
	}
	if n := f.dials.Load(); n != 0 {
		t.Errorf("HEAD dialled %d connections, want none", n)
	}
}

// Finder probes ._* and .DS_Store for every folder it opens; each miss at
// Warn would bury the failures that matter.
func TestMissingFilesAreLoggedAtDebug(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	req := httptest.NewRequest("PROPFIND", "/._Mountain%20Hike.mkv", nil)
	for _, c := range []struct {
		err  error
		want string
	}{
		{os.ErrNotExist, "level=DEBUG"},
		{&os.PathError{Op: "open", Path: "/.DS_Store", Err: fs.ErrNotExist}, "level=DEBUG"},
		{errors.New("boom"), "level=WARN"},
	} {
		buf.Reset()
		logFailures(req, c.err)
		if !strings.Contains(buf.String(), c.want) {
			t.Errorf("%v logged as %q, want %s", c.err, buf.String(), c.want)
		}
	}
}

// Spec §8.1: a lost segment becomes zeros instead of a dead connection — a
// player that retries a failed range otherwise takes it for the end of the
// film (docs/spike-fehlstellen.md).
func TestLostSegmentBecomesZeros(t *testing.T) {
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer news.Close()

	data := sourcetest.Data(500_000, 1)
	tok := sourcetest.Upload(t, news, data, "mkv")

	const lostSeg = 2
	// Removed from generation 0 and never posted under any other: a real,
	// definitive loss, not a stand-in error value.
	news.Remove(tok.SegmentID(lostSeg, 0))

	bl := int64(tok.BlockLen())
	zipSize := zipaes.ZipSize(int64(len(data)))
	segStart := int64(lostSeg) * bl
	segEnd := min(segStart+bl, zipSize)
	from := max(int64(0), segStart-zipaes.DataStart)
	to := min(int64(len(data)), segEnd-zipaes.DataStart)

	libPath := filepath.Join(t.TempDir(), "library")
	if err := os.WriteFile(libPath, []byte(library.Link{Title: release, Token: tok}.String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := pool.New(func() (*nntp.Conn, error) { return news.Dial() }, 4, time.Minute)
	defer p.Close()

	srv := httptest.NewServer(Handler(NewFS(library.Open(libPath), Pooled(p, 4)), ""))
	defer srv.Close()

	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	req, _ := http.NewRequest("GET", srv.URL+"/"+release+".mkv", nil)
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", len(data)-1))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading body: %v", err)
	}
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if len(body) != len(data) {
		t.Fatalf("got %d bytes, want %d", len(body), len(data))
	}
	want := append([]byte(nil), data...)
	for i := from; i < to; i++ {
		want[i] = 0
	}
	if !bytes.Equal(body, want) {
		t.Error("the lost segment's bytes are not all zero, or the rest of the stream was altered")
	}

	// Spec §8.1 requires every fill to be logged; the operator needs the
	// entry, not just the segment, to know what to repost.
	wantEntry := release + ".mkv"
	found := false
	dec := json.NewDecoder(&logs)
	for dec.More() {
		var rec struct {
			Msg     string `json:"msg"`
			Entry   string `json:"entry"`
			Segment int    `json:"segment"`
		}
		if err := dec.Decode(&rec); err != nil {
			t.Fatalf("decoding a log line: %v", err)
		}
		if rec.Msg != "segment_missing_filled" {
			continue
		}
		if rec.Entry != wantEntry {
			t.Errorf("entry = %q, want %q", rec.Entry, wantEntry)
		}
		if rec.Segment != lostSeg {
			t.Errorf("segment = %d, want %d", rec.Segment, lostSeg)
		}
		found = true
	}
	if !found {
		t.Fatal("no segment_missing_filled log line found")
	}
}

// Spec §8.6: a read pulls the segments behind it in, so a player walking the
// film forward waits on the network once instead of once per segment
// (docs/spike-readahead.md).
func TestReadPullsTheFollowingSegmentsIn(t *testing.T) {
	f := newFixture(t, "")

	req, _ := http.NewRequest("GET", f.srv.URL+"/"+release+".mkv", nil)
	req.Header.Set("Range", "bytes=0-99")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.ReadAll(resp.Body)
	resp.Body.Close()

	// The prefetches run in the background; wait for them to land.
	deadline := time.Now().Add(3 * time.Second)
	for {
		if distinct(f.news.Fetched()) > 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := distinct(f.news.Fetched()); n < 2 {
		t.Errorf("a 100-byte read asked for %d segment(s); read-ahead should pull in more", n)
	}
}

func distinct(ids []string) int {
	seen := map[string]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	return len(seen)
}

// A prefetch that runs into a lost segment must not report a filled gap:
// nobody was served those bytes. The operator would otherwise read a hole in
// a film that no viewer ever reached (Spec §8.1).
func TestPrefetchingALostSegmentReportsNoGap(t *testing.T) {
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer news.Close()

	data := sourcetest.Data(700_000, 1)
	tok := sourcetest.Upload(t, news, data, "mkv")
	// Segment 3 is within reach of the read-ahead window but far past the
	// 100 bytes the client asks for.
	news.Remove(tok.SegmentID(3, 0))

	libPath := filepath.Join(t.TempDir(), "library")
	if err := os.WriteFile(libPath, []byte(library.Link{Title: release, Token: tok}.String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := pool.New(func() (*nntp.Conn, error) { return news.Dial() }, 4, time.Minute)
	defer p.Close()

	srv := httptest.NewServer(Handler(NewFS(library.Open(libPath), Pooled(p, 4)), ""))
	defer srv.Close()

	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	req, _ := http.NewRequest("GET", srv.URL+"/"+release+".mkv", nil)
	req.Header.Set("Range", "bytes=0-99")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.ReadAll(resp.Body)
	resp.Body.Close()

	// Give the prefetches time to run into the gap.
	time.Sleep(300 * time.Millisecond)

	if strings.Contains(logs.String(), "segment_missing_filled") {
		t.Errorf("a prefetch reported a filled gap although nothing was served:\n%s", logs.String())
	}
}

// turbine serve hangs the share under /dav/ beside the interface
// (docs/web-design.md §2.1); every href of a listing must carry the prefix,
// or a client would follow it into the interface.
func TestPrefixedListingLinksUnderThePrefix(t *testing.T) {
	f := newFixture(t, "")
	srv := httptest.NewServer(Prefixed(NewFS(library.Open(f.libPath), nil), "/dav"))
	defer srv.Close()

	req, _ := http.NewRequest("PROPFIND", srv.URL+"/dav/", nil)
	req.Header.Set("Depth", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var ms multistatus
	if err := xml.NewDecoder(resp.Body).Decode(&ms); err != nil {
		t.Fatalf("status %d: %v", resp.StatusCode, err)
	}
	found := false
	for _, r := range ms.Responses {
		if !strings.HasPrefix(r.Href, "/dav/") {
			t.Errorf("href %q outside /dav/", r.Href)
		}
		found = found || r.Href == "/dav/"+release+".mkv"
	}
	if !found {
		t.Errorf("no href for the film among %+v", ms.Responses)
	}
}

// /play/ serves single entries through ServeEntry, so it must answer as the
// share does: ranges, the type from the token, and no folders
// (docs/playback-design.md §1.3).
func TestServeEntryAnswersLikeTheShare(t *testing.T) {
	f := newFixture(t, "")
	p := pool.New(func() (*nntp.Conn, error) { return f.news.Dial() }, 4, time.Minute)
	defer p.Close()
	fs := NewFS(library.Open(f.libPath), Pooled(p, 4))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := ServeEntry(w, r, fs, strings.TrimPrefix(r.URL.Path, "/")); err != nil {
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	req, _ := http.NewRequest("GET", srv.URL+"/"+release+".mkv", nil)
	req.Header.Set("Range", "bytes=131000-400000")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, f.data[131000:400001]) {
		t.Errorf("range: %d, %d bytes", resp.StatusCode, len(body))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "video/x-matroska" {
		t.Errorf("Content-Type %q", ct)
	}

	resp, err = http.Head(srv.URL + "/Series/Sintel/S01E01.mkv")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength != 700_000 {
		t.Errorf("HEAD: %d, length %d", resp.StatusCode, resp.ContentLength)
	}

	for _, p := range []string{"/Series", "/nothing.mkv"} {
		resp, err := http.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", p, resp.StatusCode)
		}
	}
}
