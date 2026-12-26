package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/source/sourcetest"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/settings"
	"github.com/us3tech/us3/internal/turbine/shelf"
	"github.com/us3tech/us3/internal/turbine/status"
)

type fixture struct {
	t    *testing.T
	s    *Server
	srv  *httptest.Server
	dir  string
	news *nntptest.Server
	toks []token.Token
	data []byte
	opts Options
}

// newFixture serves a library with one entry per title, all on one
// stand-in news server without TLS and without a login.
func newFixture(t *testing.T, titles ...string) *fixture {
	t.Helper()
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	f := &fixture{t: t, dir: t.TempDir(), news: news, data: sourcetest.Data(700_000, 5)}
	var lines []string
	for _, title := range titles {
		tok := sourcetest.Upload(t, news, f.data, "mkv")
		f.toks = append(f.toks, tok)
		lines = append(lines, library.Link{Title: title, Token: tok}.String())
	}
	libPath := filepath.Join(f.dir, "library")
	if len(lines) > 0 {
		os.WriteFile(libPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	}
	host, port := news.HostPort()
	acc := library.Access{Host: host, Port: port, Plain: true, Connections: 4}
	f.opts = Options{
		LibraryPath:  libPath,
		AccessPath:   filepath.Join(f.dir, "access"),
		SettingsPath: filepath.Join(f.dir, "settings"),
		Access:       acc,
		FileAccess:   acc,
		Settings:     settings.Default(),
		Port:         8765,
	}
	f.start()
	return f
}

// start restarts the server on the fixture's current opts. The new server
// and httptest.Server are snapshotted into the closure so a second start
// still closes the first one at t.Cleanup — reading f.s/f.srv there would
// find only the second, leaking the first's status.Run goroutine and pool.
func (f *fixture) start() {
	s := New(f.opts)
	srv := httptest.NewServer(s.Handler())
	f.s, f.srv = s, srv
	f.t.Cleanup(func() { srv.Close(); s.Close() })
}

func (f *fixture) get(path string, header ...string) (int, string) {
	f.t.Helper()
	req, _ := http.NewRequest("GET", f.srv.URL+path, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestThePagesAnswer(t *testing.T) {
	f := newFixture(t, "Film")
	for _, path := range []string{"/", "/status", "/settings", "/static/turbine.css", "/static/fonts/Manrope-Variable.woff2"} {
		if code, _ := f.get(path); code != http.StatusOK {
			t.Errorf("GET %s: %d", path, code)
		}
	}
	if code, _ := f.get("/nothing"); code != http.StatusNotFound {
		t.Errorf("GET /nothing: %d, want 404", code)
	}
}

// The favicon is an SVG that colours itself for light and dark tab bars.
func TestTheIconIsServedAndLinked(t *testing.T) {
	f := newFixture(t)
	resp, err := http.Get(f.srv.URL + "/static/icon.svg")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/svg+xml" {
		t.Errorf("GET /static/icon.svg: %d, %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	_, body := f.get("/")
	if !strings.Contains(body, `<link rel="icon" type="image/svg+xml" href="/static/icon.svg">`) {
		t.Error("the page does not link the icon")
	}
}

func TestTheLanguageFollowsTheBrowserUnlessSet(t *testing.T) {
	f := newFixture(t)
	_, body := f.get("/", "Accept-Language", "de-DE,de;q=0.9")
	if !strings.Contains(body, `<html lang="de">`) {
		t.Error("a German browser got another language")
	}
	f.opts.Settings.Lang = "en"
	f.start()
	_, body = f.get("/", "Accept-Language", "de-DE,de;q=0.9")
	if !strings.Contains(body, `<html lang="en">`) {
		t.Error("the language from the settings did not win")
	}
}

func TestAliveKnowsTurbineFromAnythingElse(t *testing.T) {
	f := newFixture(t)
	if !Alive(f.srv.URL + "/") {
		t.Error("turbine not recognised")
	}
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	if Alive(other.URL + "/") {
		t.Error("another server taken for turbine")
	}
	if Alive("http://127.0.0.1:1/") {
		t.Error("nobody taken for turbine")
	}
}

// docs/web-design.md §6.1: without a password, a page on another site must
// still not be able to post to the interface through the viewer's browser.
func TestAPostFromAnotherSiteIsRefused(t *testing.T) {
	f := newFixture(t)
	for _, h := range [][2]string{
		{"Origin", "http://evil.example"},
		{"Sec-Fetch-Site", "cross-site"},
	} {
		req, _ := http.NewRequest("POST", f.srv.URL+"/library/add", strings.NewReader("link=x"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set(h[0], h[1])
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %s → %d, want 403", h[0], h[1], resp.StatusCode)
		}
	}
}

// docs/web-design.md §6.1's other half: a request without Sec-Fetch-Site or
// Origin — a WebDAV client, a same-origin form submission from an old
// browser — must still go through; only a cross-origin browser POST is
// refused.
func TestARequestWithoutOriginOrSecFetchSitePasses(t *testing.T) {
	f := newFixture(t, "Film")

	req, _ := http.NewRequest("PROPFIND", f.srv.URL+"/dav/", nil)
	req.Header.Set("Depth", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		t.Errorf("PROPFIND /dav/ without Origin: %d, want %d", resp.StatusCode, http.StatusMultiStatus)
	}

	req, _ = http.NewRequest("POST", f.srv.URL+"/library/add", strings.NewReader("link=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		t.Errorf("POST with Sec-Fetch-Site: same-origin → %d, want anything but 403", resp.StatusCode)
	}
}

func TestWebDAVIsUnderDavAndCanBeSwitchedOff(t *testing.T) {
	f := newFixture(t, "Film")
	code, body := f.get("/dav/Film.mkv")
	if code != http.StatusOK || body != string(f.data) {
		t.Fatalf("GET /dav/Film.mkv: %d, %d bytes", code, len(body))
	}
	f.opts.Settings.WebDAV = false
	f.start()
	if code, _ := f.get("/dav/Film.mkv"); code != http.StatusNotFound {
		t.Errorf("WebDAV off: %d, want 404", code)
	}
}

func TestTitleAndPercent(t *testing.T) {
	if got := titleOf("Series/Sintel/S01E01.mkv"); got != "Series/Sintel/S01E01" {
		t.Errorf("titleOf = %q", got)
	}
	for _, tc := range [][3]int{{0, 10, 0}, {37, 100, 37}, {9, 10, 90}, {5, 0, 0}} {
		if got := percent(tc[0], tc[1]); got != tc[2] {
			t.Errorf("percent(%d, %d) = %d, want %d", tc[0], tc[1], got, tc[2])
		}
	}
}

func TestAMountThatFailsLeavesAStandingNotice(t *testing.T) {
	f := newFixture(t)
	f.opts.Settings.Mount = "/nowhere"
	f.opts.Mount = func(string, *shelf.Shelf, <-chan struct{}) error { return os.ErrNotExist }
	f.start()
	waitFor(t, "the standing notice", func() bool {
		st := f.s.st.Standing()
		return len(st) == 1 && st[0].Kind == status.Mount && st[0].Folder == "/nowhere"
	})
	// Final review finding 4: the status page must not claim a mount that
	// failed.
	if _, body := f.get("/status"); strings.Contains(body, "data-mounted") {
		t.Error("the status page says the library is mounted while the mount failed")
	}
}

func TestARunningMountIsShownOnTheStatusPage(t *testing.T) {
	f := newFixture(t)
	f.opts.Settings.Mount = "/volume1/us3"
	f.opts.Mount = func(_ string, _ *shelf.Shelf, stop <-chan struct{}) error { <-stop; return nil }
	f.start()
	if _, body := f.get("/status"); !strings.Contains(body, "data-mounted") {
		t.Error("a running mount is not shown")
	}
}

// Final review finding 6: a settings save still running when the service
// closes must not bring a mount back up behind Close.
func TestNoMountComesUpAfterClose(t *testing.T) {
	f := newFixture(t)
	var running atomic.Int32
	f.opts.Settings.Mount = "/volume1/us3"
	f.opts.Mount = func(_ string, _ *shelf.Shelf, stop <-chan struct{}) error {
		running.Add(1)
		defer running.Add(-1)
		<-stop
		return nil
	}
	f.start()
	waitFor(t, "the mount", func() bool { return running.Load() == 1 })
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	if running.Load() != 0 {
		t.Error("Close returned with the mount still up")
	}
	f.s.remount(t.TempDir())
	time.Sleep(50 * time.Millisecond)
	if n := running.Load(); n != 0 {
		t.Errorf("%d mounts running after Close, want none", n)
	}
	if st := f.s.st.Standing(); len(st) != 0 {
		t.Errorf("standing notices after Close: %+v", st)
	}
}

// The settings page calls remount from concurrent requests (docs/web-design.md
// §2.3, §6.1): two overlapping calls must still leave exactly one mount
// running, never two at once. Without remountMu this reproduces reliably: a
// closed start channel releases every goroutine at the same instant, so
// several see no mount running yet and each puts one up.
func TestConcurrentRemountsLeaveExactlyOneMountRunning(t *testing.T) {
	f := newFixture(t)
	var running, peak atomic.Int32
	f.opts.Mount = func(dir string, _ *shelf.Shelf, stop <-chan struct{}) error {
		n := running.Add(1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		<-stop
		running.Add(-1)
		return nil
	}
	f.start()

	for range 300 {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for range 8 {
			dir := t.TempDir()
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				f.s.remount(dir)
			}()
		}
		close(start)
		wg.Wait()
	}
	if peak.Load() > 1 {
		t.Fatalf("peak concurrent mounts %d, want at most 1", peak.Load())
	}

	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the mount to stop", func() bool { return running.Load() == 0 })
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTheLogIsServedWhenThereIsOne(t *testing.T) {
	f := newFixture(t)
	f.opts.LogPath = filepath.Join(f.dir, "turbine.log")
	os.WriteFile(f.opts.LogPath, []byte("time=… level=WARN msg=tray_failed\n"), 0o600)
	f.start()

	code, body := f.get("/log")
	if code != http.StatusOK || !strings.Contains(body, "tray_failed") {
		t.Errorf("GET /log: %d %q, want the file", code, body)
	}
	_, page := f.get("/status")
	if !strings.Contains(page, `href="/log"`) {
		t.Error("the status page does not link the log")
	}
}

func TestNoLogRouteWithoutALogFile(t *testing.T) {
	f := newFixture(t)
	if code, _ := f.get("/log"); code != http.StatusNotFound {
		t.Errorf("GET /log without a log file: %d, want 404", code)
	}
	if _, page := f.get("/status"); strings.Contains(page, `href="/log"`) {
		t.Error("the status page links a log that is not there")
	}
}
