package web

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// ticketURL mints a ticket directly, for the handler's own tests.
func (f *fixture) ticketURL(p string) string {
	f.t.Helper()
	return f.srv.URL + "/play/" + f.s.tickets.issue(p) + "/" + escapePath(p)
}

// fetch asks for a full URL: a play address names its host itself.
func (f *fixture) fetch(method, u string, header ...string) (int, http.Header, []byte) {
	f.t.Helper()
	req, err := http.NewRequest(method, u, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, body
}

// logBuffer takes slog output from server goroutines while the test reads.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestAFreshTicketServesItsFilm(t *testing.T) {
	f := newFixture(t, "Filme/Tears of Steel")
	code, h, body := f.fetch("GET", f.ticketURL("Filme/Tears of Steel.mkv"))
	if code != http.StatusOK || !bytes.Equal(body, f.data) {
		t.Fatalf("%d, %d bytes", code, len(body))
	}
	if ct := h.Get("Content-Type"); ct != "video/x-matroska" {
		t.Errorf("Content-Type %q", ct)
	}
}

func TestPlayServesRanges(t *testing.T) {
	f := newFixture(t, "Film")
	code, _, body := f.fetch("GET", f.ticketURL("Film.mkv"), "Range", "bytes=131000-400000")
	if code != http.StatusPartialContent || !bytes.Equal(body, f.data[131000:400001]) {
		t.Errorf("%d, %d bytes", code, len(body))
	}
}

// Players send HEAD before reading; answering it must not fetch anything.
func TestPlayAnswersHeadWithoutTouchingUsenet(t *testing.T) {
	f := newFixture(t, "Film")
	code, h, _ := f.fetch("HEAD", f.ticketURL("Film.mkv"))
	if code != http.StatusOK || h.Get("Content-Length") != "700000" {
		t.Errorf("HEAD: %d, length %q", code, h.Get("Content-Length"))
	}
	if n := len(f.news.Fetched()); n != 0 {
		t.Errorf("HEAD fetched %d articles, want none", n)
	}
}

func TestPlayRefusesEverythingButGetAndHead(t *testing.T) {
	f := newFixture(t, "Film")
	u := f.ticketURL("Film.mkv")
	for _, m := range []string{"PROPFIND", "PUT", "DELETE", "POST", "MKCOL"} {
		if code, _, _ := f.fetch(m, u); code != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d, want 405", m, code)
		}
	}
	if code, _, _ := f.fetch("PROPFIND", f.srv.URL+"/play/"); code < 400 {
		t.Errorf("PROPFIND /play/: %d, want a refusal", code)
	}
}

func TestPlayRefusesAnUnknownOrExpiredTicketAndAnotherFilm(t *testing.T) {
	f := newFixture(t, "Alpha", "Beta")
	clock := newFakeClock()
	f.s.tickets.setClock(clock.now)
	id := f.s.tickets.issue("Alpha.mkv")
	for _, u := range []string{
		"/play/AAAAAAAAAAAAAAAAAAAAAA/Alpha.mkv",
		"/play/" + id + "/Beta.mkv",
		"/play/" + id + "/Nothing.mkv",
		"/play/" + id,
	} {
		if code, _, _ := f.fetch("GET", f.srv.URL+u); code != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", u, code)
		}
	}
	if code, _, _ := f.fetch("HEAD", f.srv.URL+"/play/"+id+"/Alpha.mkv"); code != http.StatusOK {
		t.Fatalf("the right film: %d", code)
	}
	clock.advance(ticketLife)
	if code, _, _ := f.fetch("HEAD", f.srv.URL+"/play/"+id+"/Alpha.mkv"); code != http.StatusNotFound {
		t.Errorf("an expired ticket: %d, want 404", code)
	}
}

func TestPlayNeedsNoPasswordButTheTicket(t *testing.T) {
	f := protectedFixture(t, "pw", "Film")
	code, _, body := f.fetch("GET", f.ticketURL("Film.mkv"))
	if code != http.StatusOK || !bytes.Equal(body, f.data) {
		t.Errorf("with a ticket, no session: %d, %d bytes", code, len(body))
	}
	if code, _, _ := f.fetch("GET", f.srv.URL+"/play/AAAAAAAAAAAAAAAAAAAAAA/Film.mkv"); code != http.StatusNotFound {
		t.Errorf("an unknown ticket under a password: %d, want 404", code)
	}
	if code, _, _ := f.fetch("GET", f.srv.URL+"/dav/Film.mkv"); code != http.StatusUnauthorized {
		t.Errorf("/dav/ lost its password: %d", code)
	}
}

// WebDAV switched off on the settings page while a ticket is live: the
// switch gates every request, it does not reset the tickets.
func TestPlayIsGoneWhileWebDAVIsOff(t *testing.T) {
	f := newFixture(t, "Film")
	u := f.ticketURL("Film.mkv")
	if code, _, _ := f.fetch("HEAD", u); code != http.StatusOK {
		t.Fatalf("before: %d", code)
	}
	if code, _, _ := f.post("/settings/shares", url.Values{"webport": {"8765"}}); code != http.StatusSeeOther {
		t.Fatalf("switching WebDAV off: %d", code)
	}
	if code, _, _ := f.fetch("HEAD", u); code != http.StatusNotFound {
		t.Errorf("WebDAV off: %d, want 404", code)
	}
	f.post("/settings/shares", url.Values{"webport": {"8765"}, "webdav": {"on"}})
	if code, _, _ := f.fetch("HEAD", u); code != http.StatusOK {
		t.Errorf("WebDAV on again: %d, want the ticket to work", code)
	}
}

// A new password invalidates every ticket handed out under the old one.
func TestANewPasswordEndsEveryTicket(t *testing.T) {
	f := newFixture(t, "Film")
	u := f.ticketURL("Film.mkv")
	if code, _, _ := f.fetch("HEAD", u); code != http.StatusOK {
		t.Fatalf("before: %d", code)
	}
	if code, _, _ := f.post("/settings/password", url.Values{"action": {"set"}, "new": {"pw1"}, "again": {"pw1"}}); code != http.StatusSeeOther {
		t.Fatalf("set: %d", code)
	}
	if code, _, _ := f.fetch("HEAD", u); code != http.StatusNotFound {
		t.Errorf("a ticket from before the password still plays: %d", code)
	}
	u = f.ticketURL("Film.mkv")
	c := f.login("pw1")
	if code, _, _ := f.postWithCookie("/settings/password", url.Values{"action": {"change"}, "current": {"pw1"}, "new": {"pw2"}, "again": {"pw2"}}, c); code != http.StatusSeeOther {
		t.Fatalf("change: %d", code)
	}
	if code, _, _ := f.fetch("HEAD", u); code != http.StatusNotFound {
		t.Errorf("a ticket from before the change still plays: %d", code)
	}
}

// A player that seeks opens many ranges at once on one
// ticket while other presses issue tickets beside it.
func TestATicketTakesManyParallelRanges(t *testing.T) {
	f := newFixture(t, "Film")
	u := f.ticketURL("Film.mkv")
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			from := i * 40_000
			to := from + 30_000
			req, _ := http.NewRequest("GET", u, nil)
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, to))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, f.data[from:to+1]) {
				t.Errorf("range %d-%d: %d, %d bytes", from, to, resp.StatusCode, len(body))
			}
			f.s.tickets.issue("Film.mkv")
		}()
	}
	wg.Wait()
	if code, _, _ := f.fetch("HEAD", u); code != http.StatusOK {
		t.Errorf("the ticket after the burst: %d", code)
	}
}

// docs/playback-design.md §4: a ticket is a capability like a token.
func TestPlayLogsNoTicket(t *testing.T) {
	var logs logBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	f := newFixture(t, "Film")
	id := f.s.tickets.issue("Film.mkv")
	const unknown = "AAAAAAAAAAAAAAAAAAAAAA"
	for _, u := range []string{"/play/" + id + "/Film.mkv", "/play/" + id + "/Other.mkv", "/play/" + unknown + "/Film.mkv"} {
		f.fetch("GET", f.srv.URL+u)
	}
	got := logs.String()
	if !strings.Contains(got, "play_refused") {
		t.Fatalf("refusals are not logged, so this test proves nothing:\n%s", got)
	}
	if strings.Contains(got, id) || strings.Contains(got, unknown) || strings.Contains(got, "/play/") {
		t.Errorf("a ticket or a request path reached the log:\n%s", got)
	}
}

func TestEscapePath(t *testing.T) {
	for in, want := range map[string]string{
		"Film.mkv":                     "Film.mkv",
		"Filme/Tears of Steel.mkv":     "Filme/Tears%20of%20Steel.mkv",
		"Akte #1/100% & mehr; a+b.mkv": "Akte%20%231/100%25%20&%20mehr%3B%20a+b.mkv",
	} {
		if got := escapePath(in); got != want {
			t.Errorf("escapePath(%q) = %q, want %q", in, got, want)
		}
	}
}

// postPlay asks for a play address as the script does; a "Host" pair sets
// the request's host instead of a header.
func (f *fixture) postPlay(p string, header ...string) (int, http.Header, string) {
	f.t.Helper()
	req, _ := http.NewRequest("POST", f.srv.URL+"/library/play", strings.NewReader(url.Values{"path": {p}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(header); i += 2 {
		if header[i] == "Host" {
			req.Host = header[i+1]
			continue
		}
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(body)
}

func (f *fixture) playlistURL(p string) string {
	return f.srv.URL + "/library/play.m3u?path=" + url.QueryEscape(p)
}

func TestPlayHandsOutAnAddressWithAFreshTicket(t *testing.T) {
	f := newFixture(t, "Filme/Tears of Steel")
	code, h, first := f.postPlay("Filme/Tears of Steel.mkv")
	if code != http.StatusOK || !strings.HasPrefix(h.Get("Content-Type"), "text/plain") || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d, %q, %q", code, h.Get("Content-Type"), h.Get("Cache-Control"))
	}
	if !strings.HasPrefix(first, f.srv.URL+"/play/") || !strings.HasSuffix(first, "/Filme/Tears%20of%20Steel.mkv") {
		t.Errorf("address %q", first)
	}
	if _, _, second := f.postPlay("Filme/Tears of Steel.mkv"); second == first {
		t.Error("two presses got the same ticket")
	}
	if code, _, body := f.fetch("GET", first); code != http.StatusOK || !bytes.Equal(body, f.data) {
		t.Errorf("GET the address: %d, %d bytes", code, len(body))
	}
}

func TestThePlayAddressUsesTheRequestHost(t *testing.T) {
	f := newFixture(t, "Film")
	for _, host := range []string{"synology.local:8765", "192.168.1.20:8765", "[fe80::1]:8765", "localhost:8765", "nas"} {
		if _, _, a := f.postPlay("Film.mkv", "Host", host); !strings.HasPrefix(a, "http://"+host+"/play/") {
			t.Errorf("Host %s: address %q", host, a)
		}
	}
}

func TestPlayAndPlaylistRefuseWhatCannotPlay(t *testing.T) {
	f := newFixture(t, "Filme/Tears of Steel")
	for _, p := range []string{"Filme/Nothing.mkv", "Filme", "", "Filme/Tears of Steel.mkv/.."} {
		if code, _, _ := f.postPlay(p); code != http.StatusNotFound {
			t.Errorf("POST %q: %d, want 404", p, code)
		}
		if code, _, _ := f.fetch("GET", f.playlistURL(p)); code != http.StatusNotFound {
			t.Errorf("playlist %q: %d, want 404", p, code)
		}
	}
	f.post("/settings/shares", url.Values{"webport": {"8765"}}) // WebDAV off, live
	if code, _, _ := f.postPlay("Filme/Tears of Steel.mkv"); code != http.StatusNotFound {
		t.Errorf("POST with WebDAV off: %d, want 404", code)
	}
	if code, _, _ := f.fetch("GET", f.playlistURL("Filme/Tears of Steel.mkv")); code != http.StatusNotFound {
		t.Errorf("playlist with WebDAV off: %d, want 404", code)
	}
}

func TestThePlaylistCarriesTitleAndAddress(t *testing.T) {
	f := newFixture(t, "Filme/Tears of Steel")
	code, h, body := f.fetch("GET", f.playlistURL("Filme/Tears of Steel.mkv"))
	if code != http.StatusOK || h.Get("Content-Type") != "audio/x-mpegurl" || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d, %q, %q", code, h.Get("Content-Type"), h.Get("Cache-Control"))
	}
	if want := `attachment; filename="Tears of Steel.m3u"; filename*=UTF-8''Tears%20of%20Steel.m3u`; h.Get("Content-Disposition") != want {
		t.Errorf("Content-Disposition %q, want %q", h.Get("Content-Disposition"), want)
	}
	lines := strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")
	if len(lines) != 3 || lines[0] != "#EXTM3U" || lines[1] != "#EXTINF:-1,Tears of Steel" || !strings.HasPrefix(lines[2], f.srv.URL+"/play/") {
		t.Fatalf("playlist:\n%s", body)
	}
	if code, _, data := f.fetch("GET", lines[2]); code != http.StatusOK || !bytes.Equal(data, f.data) {
		t.Errorf("the playlist's address: %d, %d bytes", code, len(data))
	}
}

// The playlist name keeps umlauts and punctuation intact.
func TestThePlaylistNameSurvivesUmlautsAndPunctuation(t *testing.T) {
	f := newFixture(t, "Filme/Die Brücke; am Fluss")
	code, h, body := f.fetch("GET", f.playlistURL("Filme/Die Brücke; am Fluss.mkv"))
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	cd := h.Get("Content-Disposition")
	if want := `attachment; filename="Die Br_cke; am Fluss.m3u"; filename*=UTF-8''Die%20Br%C3%BCcke%3B%20am%20Fluss.m3u`; cd != want {
		t.Errorf("Content-Disposition %q, want %q", cd, want)
	}
	if _, params, err := mime.ParseMediaType(cd); err != nil || params["filename"] != "Die Brücke; am Fluss.m3u" {
		t.Errorf("parsed back as %q, %v", params["filename"], err)
	}
	if !strings.Contains(string(body), "\n#EXTINF:-1,Die Brücke; am Fluss\n") {
		t.Errorf("playlist:\n%s", body)
	}
}

// What a title can never hold today (library.safeRune) must still not break
// the quoted fallback if that rule ever changes.
func TestDispositionKeepsTheFallbackPlain(t *testing.T) {
	got := disposition("a\"b\\c%dé.m3u")
	if want := `attachment; filename="a_b_c_d_.m3u"; filename*=UTF-8''a%22b%5Cc%25d%C3%A9.m3u`; got != want {
		t.Errorf("disposition = %q, want %q", got, want)
	}
}

// Play addresses escape what a URL cannot carry raw.
func TestPlayAddressesSurviveCharactersThatNeedEscaping(t *testing.T) {
	const title = "Filme/Akte #1 – 100% & mehr; Teil+2"
	f := newFixture(t, title)
	p := title + ".mkv"
	_, _, a := f.postPlay(p)
	if !strings.HasSuffix(a, "/Filme/Akte%20%231%20%E2%80%93%20100%25%20&%20mehr%3B%20Teil+2.mkv") {
		t.Errorf("address %q", a)
	}
	if code, _, body := f.fetch("GET", a); code != http.StatusOK || !bytes.Equal(body, f.data) {
		t.Errorf("GET the address: %d, %d bytes", code, len(body))
	}
	_, _, m3u := f.fetch("GET", f.playlistURL(p))
	lines := strings.Split(strings.TrimSuffix(string(m3u), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("playlist:\n%s", m3u)
	}
	if code, _, body := f.fetch("GET", lines[2]); code != http.StatusOK || !bytes.Equal(body, f.data) {
		t.Errorf("GET the playlist's address: %d, %d bytes", code, len(body))
	}
}

func TestPlayEndpointsNeedTheSessionWithAPassword(t *testing.T) {
	f := protectedFixture(t, "pw", "Film")
	if code, _, body := f.postPlay("Film.mkv"); code != http.StatusUnauthorized || strings.Contains(body, "/play/") {
		t.Errorf("POST without a session: %d %q", code, body)
	}
	if code := f.getWith("/library/play.m3u?path=Film.mkv", nil); code != http.StatusSeeOther {
		t.Errorf("playlist without a session: %d, want the login redirect", code)
	}
	c := f.login("pw")
	if c == nil {
		t.Fatal("no session")
	}
	if code, _, _ := f.postPlay("Film.mkv", "Cookie", c.String()); code != http.StatusOK {
		t.Errorf("POST with a session: %d", code)
	}
	if code := f.getWith("/library/play.m3u?path=Film.mkv", c); code != http.StatusOK {
		t.Errorf("playlist with a session: %d", code)
	}
	if code, _, body := f.postPlay("Film.mkv", "Cookie", c.String(), "Sec-Fetch-Site", "cross-site"); code != http.StatusForbidden || strings.Contains(body, "/play/") {
		t.Errorf("cross-site POST: %d", code)
	}
	g := newFixture(t, "Film")
	if code, _, _ := g.postPlay("Film.mkv", "Origin", "http://evil.example"); code != http.StatusForbidden {
		t.Errorf("foreign origin without a password: %d, want 403", code)
	}
}

func TestRemovingThePasswordEndsEveryTicket(t *testing.T) {
	f := protectedFixture(t, "pw", "Film")
	u := f.ticketURL("Film.mkv")
	if code, _, _ := f.fetch("HEAD", u); code != http.StatusOK {
		t.Fatalf("before: %d", code)
	}
	c := f.login("pw")
	if c == nil {
		t.Fatal("no session")
	}
	if code, _, _ := f.postWithCookie("/settings/password", url.Values{"action": {"remove"}, "current": {"pw"}}, c); code != http.StatusSeeOther {
		t.Fatalf("remove: %d", code)
	}
	if code, _, _ := f.fetch("HEAD", u); code != http.StatusNotFound {
		t.Errorf("a ticket from before the removal still plays: %d", code)
	}
}

// rawGet sends the request target byte for byte: Go's client would clean it.
func (f *fixture) rawGet(target string) (int, string) {
	f.t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(f.srv.URL, "http://"))
	if err != nil {
		f.t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n", target)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		f.t.Fatalf("%s: %v", target, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// A ticket opens its film and nothing else, however the path is bent.
func TestPlayPathTricksReachNothingProtected(t *testing.T) {
	f := protectedFixture(t, "pw", "Film")
	id := f.s.tickets.issue("Film.mkv")
	for _, target := range []string{
		"/play/" + id + "/../../settings",
		"/play/" + id + "/..%2F..%2Fsettings",
		"/play/" + id + "/%2e%2e/%2e%2e/settings",
		"/play/x/..%2F..%2Fsettings",
		"/play/x/../../settings",
		"//play/" + id + "/Film.mkv",
		"//play/" + id + "/../settings",
		"/play/" + id + "/Film.mkv/../../settings",
		"/play/" + id + "//..//settings",
		"/play/" + id + "/..\\settings",
		"/play%2F..%2Fsettings",
		"/pl%61y/" + id + "/Film.mkv",
	} {
		code, body := f.rawGet(target)
		if code >= 500 || (code == http.StatusOK && body != string(f.data)) {
			t.Errorf("GET %s: %d with %d bytes, want an error below 500 or the film", target, code, len(body))
		}
	}
}
