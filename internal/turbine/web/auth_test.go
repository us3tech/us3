package web

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/webui/auth"
	"github.com/us3tech/us3/internal/turbine/settings"
)

func protectedFixture(t *testing.T, password string, titles ...string) *fixture {
	t.Helper()
	f := newFixture(t, titles...)
	h, err := auth.Hash(password)
	if err != nil {
		t.Fatal(err)
	}
	f.opts.Settings.Password = h
	f.start()
	return f
}

func (f *fixture) login(password string) *http.Cookie {
	f.t.Helper()
	resp, err := noRedirect.PostForm(f.srv.URL+"/login", url.Values{"password": {password}, "next": {"/"}})
	if err != nil {
		f.t.Fatal(err)
	}
	resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	return nil
}

func (f *fixture) getWith(path string, c *http.Cookie) int {
	f.t.Helper()
	req, _ := http.NewRequest("GET", f.srv.URL+path, nil)
	if c != nil {
		req.AddCookie(c)
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// postWithCookie is (*fixture).post with a session cookie attached, and it
// hands back what the response set, for a test that follows a change of
// its own session (review finding 5).
func (f *fixture) postWithCookie(path string, form url.Values, c *http.Cookie) (int, string, []*http.Cookie) {
	f.t.Helper()
	r, _ := http.NewRequest("POST", f.srv.URL+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if c != nil {
		r.AddCookie(c)
	}
	resp, err := noRedirect.Do(r)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	io.Copy(&b, resp.Body)
	return resp.StatusCode, b.String(), resp.Cookies()
}

func TestWithAPasswordEveryPageWantsALogin(t *testing.T) {
	f := protectedFixture(t, "pw", "Film")
	for path, want := range map[string]int{
		"/":                   http.StatusSeeOther,
		"/status":             http.StatusSeeOther,
		"/settings":           http.StatusSeeOther,
		"/status/events":      http.StatusUnauthorized,
		"/dav/Film.mkv":       http.StatusUnauthorized,
		"/login":              http.StatusOK,
		"/static/turbine.css": http.StatusOK,
		"/_turbine":           http.StatusNoContent,
	} {
		if got := f.getWith(path, nil); got != want {
			t.Errorf("GET %s without login: %d, want %d", path, got, want)
		}
	}
	code, loc, _ := f.post("/library/add", url.Values{"link": {"x"}})
	if code != http.StatusUnauthorized || loc != "" {
		t.Errorf("POST without login: %d → %q, want 401", code, loc)
	}
}

func TestLoginOpensThePagesWithAStrictCookie(t *testing.T) {
	f := protectedFixture(t, "pw")
	c := f.login("pw")
	if c == nil {
		t.Fatal("no session cookie after the right password")
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Errorf("cookie %+v, want HttpOnly, SameSite=Strict, Path=/", c)
	}
	if got := f.getWith("/", c); got != http.StatusOK {
		t.Errorf("GET / with the cookie: %d", got)
	}
	if f.login("wrong") != nil {
		t.Error("a wrong password got a session")
	}
}

func TestLoginRedirectsOnlyInside(t *testing.T) {
	f := protectedFixture(t, "pw")
	for next, want := range map[string]string{
		"/status":              "/status",
		"//evil.example/":      "/",
		"https://evil.example": "/",
		"":                     "/",
		// Review finding 1: a browser strips or rewrites these before it
		// navigates, so a check on the raw bytes must reject them here.
		"/\t/evil.example/":   "/",
		"/\\evil.example":     "/",
		"javascript:alert(1)": "/",
		"/\nfoo":              "/",
	} {
		resp, err := noRedirect.PostForm(f.srv.URL+"/login", url.Values{"password": {"pw"}, "next": {next}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := resp.Header.Get("Location"); got != want {
			t.Errorf("next %q → %q, want %q", next, got, want)
		}
	}
}

func TestLogoutEndsTheSession(t *testing.T) {
	f := protectedFixture(t, "pw")
	c := f.login("pw")
	req, _ := http.NewRequest("POST", f.srv.URL+"/logout", nil)
	req.AddCookie(c)
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := f.getWith("/", c); got != http.StatusSeeOther {
		t.Errorf("GET / after logout: %d, want 303", got)
	}
}

// Review finding 4: the bar's log-out button must work from every page it
// is drawn on, including one where the visitor turns out to have no session
// at all — that must not answer with a bare 401.
func TestLogoutWithoutASessionIsNotRefused(t *testing.T) {
	f := protectedFixture(t, "pw")
	req, _ := http.NewRequest("POST", f.srv.URL+"/logout", nil)
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		t.Error("logging out without a session was refused")
	}
}

// Plex, Finder, Explorer: any user name, the one password.
func TestDAVTakesThePasswordWithAnyUserName(t *testing.T) {
	f := protectedFixture(t, "pw", "Film")
	for user, want := range map[string]int{"plex": http.StatusOK, "": http.StatusOK} {
		req, _ := http.NewRequest("HEAD", f.srv.URL+"/dav/Film.mkv", nil)
		req.SetBasicAuth(user, "pw")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("user %q: %d", user, resp.StatusCode)
		}
	}
	req, _ := http.NewRequest("HEAD", f.srv.URL+"/dav/Film.mkv", nil)
	req.SetBasicAuth("plex", "wrong")
	resp, _ := http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "Basic") {
		t.Errorf("wrong password: %d, %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
}

func TestSettingChangingAndRemovingThePassword(t *testing.T) {
	f := newFixture(t)
	code, loc, _ := f.post("/settings/password", url.Values{"action": {"set"}, "new": {"pw1"}, "again": {"pw1"}})
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=password") {
		t.Fatalf("set: %d → %q", code, loc)
	}
	set, _ := settings.Load(f.opts.SettingsPath)
	if !strings.HasPrefix(set.Password, "$argon2id$") || !auth.Matches(set.Password, "pw1") {
		t.Fatalf("settings file holds %q", set.Password)
	}

	old := f.login("pw1")
	req := func(form url.Values, c *http.Cookie) (int, string) {
		code, body, _ := f.postWithCookie("/settings/password", form, c)
		return code, body
	}
	if code, body := req(url.Values{"action": {"change"}, "current": {"wrong"}, "new": {"pw2"}, "again": {"pw2"}}, old); code != http.StatusUnprocessableEntity || !strings.Contains(body, `data-error="current"`) {
		t.Errorf("change with a wrong current password: %d", code)
	}
	if code, _ := req(url.Values{"action": {"change"}, "current": {"pw1"}, "new": {"pw2"}, "again": {"pw3"}}, old); code != http.StatusUnprocessableEntity {
		t.Errorf("two different new passwords: %d", code)
	}
	if code, _ := req(url.Values{"action": {"change"}, "current": {"pw1"}, "new": {"pw2"}, "again": {"pw2"}}, old); code != http.StatusSeeOther {
		t.Fatalf("change: %d", code)
	}
	if f.getWith("/", old) != http.StatusSeeOther {
		t.Error("a session from before the change still opens the pages")
	}
	fresh := f.login("pw2")
	if code, _ := req(url.Values{"action": {"remove"}, "current": {"pw2"}}, fresh); code != http.StatusSeeOther {
		t.Fatalf("remove: %d", code)
	}
	if f.getWith("/", nil) != http.StatusOK {
		t.Error("the pages still want a login after the password was removed")
	}
}

// Review finding 5: the browser that submits the change gets a working
// session of its own back, without having to log in again.
func TestChangingThePasswordGivesTheChangingBrowserAFreshCookie(t *testing.T) {
	f := protectedFixture(t, "pw1")
	old := f.login("pw1")
	code, _, cookies := f.postWithCookie("/settings/password",
		url.Values{"action": {"change"}, "current": {"pw1"}, "new": {"pw2"}, "again": {"pw2"}}, old)
	if code != http.StatusSeeOther {
		t.Fatalf("change: %d", code)
	}
	var fresh *http.Cookie
	for _, c := range cookies {
		if c.Name == sessionCookie {
			fresh = c
		}
	}
	if fresh == nil {
		t.Fatal("no fresh session cookie in the change response")
	}
	if got := f.getWith("/", fresh); got != http.StatusOK {
		t.Errorf("GET / with the fresh cookie: %d", got)
	}
}

// Review finding 5: removing wants the current password too, like changing.
func TestRemovingWithAWrongCurrentPasswordIsRefused(t *testing.T) {
	f := protectedFixture(t, "pw1")
	c := f.login("pw1")
	code, body, _ := f.postWithCookie("/settings/password", url.Values{"action": {"remove"}, "current": {"wrong"}}, c)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, `data-error="current"`) {
		t.Errorf("remove with a wrong current password: %d", code)
	}
	// protectedFixture never wrote the password to the settings file — it
	// only handed it to New in memory — so the check that matters is the
	// running protection, not the file.
	if f.getWith("/", nil) != http.StatusSeeOther {
		t.Error("the password was removed despite the wrong current password")
	}
}

// Review finding 5: a changed password must stop opening WebDAV under the
// old one.
func TestChangingThePasswordForgetsTheOldOneForDAV(t *testing.T) {
	f := protectedFixture(t, "pw1", "Film")
	c := f.login("pw1")
	if code, _, _ := f.postWithCookie("/settings/password",
		url.Values{"action": {"change"}, "current": {"pw1"}, "new": {"pw2"}, "again": {"pw2"}}, c); code != http.StatusSeeOther {
		t.Fatalf("change: %d", code)
	}

	req, _ := http.NewRequest("HEAD", f.srv.URL+"/dav/Film.mkv", nil)
	req.SetBasicAuth("plex", "pw1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("dav with the old password: %d, want 401", resp.StatusCode)
	}

	req, _ = http.NewRequest("HEAD", f.srv.URL+"/dav/Film.mkv", nil)
	req.SetBasicAuth("plex", "pw2")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("dav with the new password: %d, want 200", resp.StatusCode)
	}
}

func (f *fixture) statusFor(method, path, host string) int {
	f.t.Helper()
	req, _ := http.NewRequest(method, f.srv.URL+path, nil)
	req.Host = host
	resp, err := noRedirect.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// Final review finding 2 (docs/web-design.md §6.1): a page on another site
// can point its own name at this machine (DNS rebinding) and then talk to
// turbine as its own origin, past the cross-origin check. Without a
// password only names a home network uses are answered.
func TestWithoutAPasswordOnlyHomeNetworkNamesAreAnswered(t *testing.T) {
	f := newFixture(t, "Film")
	for _, host := range []string{"rebind.example.com", "rebind.example.com:8765", "evil.example.local.example.com", "nas.fritz.box", "fritz.box:8765"} {
		for _, rq := range [][2]string{{"GET", "/"}, {"GET", "/status/events"}, {"POST", "/library/add"}, {"PROPFIND", "/dav/"}, {"GET", "/dav/Film.mkv"}} {
			if code := f.statusFor(rq[0], rq[1], host); code != http.StatusMisdirectedRequest {
				t.Errorf("%s %s with Host %s: %d, want 421", rq[0], rq[1], host, code)
			}
		}
	}
	for _, host := range []string{
		"127.0.0.1:8765", "192.168.1.20", "[::1]:8765", "[fe80::1%25en0]:8765", "localhost:8765", "LOCALHOST",
		"nas", "nas:8765", "nas.local", "nas.lan:8765", "nas.home.arpa", "nas.internal", "nas.local.",
	} {
		if code := f.statusFor("GET", "/", host); code != http.StatusOK {
			t.Errorf("GET / with Host %s: %d, want 200", host, code)
		}
	}
}

func TestWithAPasswordAnyHostIsAnswered(t *testing.T) {
	f := protectedFixture(t, "pw", "Film")
	if code := f.statusFor("GET", "/", "turbine.example.com"); code != http.StatusSeeOther {
		t.Errorf("GET / with a public name: %d, want the login redirect", code)
	}
}

// The DSM package sets TrustAnyName: the home network is trusted, so a name
// of the owner's own is answered without a password; with one, the password
// still guards (docs/synology-package-design.md §5.2).
func TestTrustAnyNameAnswersEveryNameWithoutAPassword(t *testing.T) {
	trusting := newFixture(t, "Film")
	trusting.opts.TrustAnyName = true
	trusting.start()
	plain := newFixture(t, "Film")
	for _, host := range []string{"nas.example.com:8765", "rebind.example.com"} {
		if code := trusting.statusFor("GET", "/", host); code != http.StatusOK {
			t.Errorf("TrustAnyName, GET / with Host %s: %d, want 200", host, code)
		}
		if code := trusting.statusFor("GET", "/dav/Film.mkv", host); code != http.StatusOK {
			t.Errorf("TrustAnyName, GET /dav/Film.mkv with Host %s: %d, want 200", host, code)
		}
		if code := plain.statusFor("GET", "/", host); code != http.StatusMisdirectedRequest {
			t.Errorf("without TrustAnyName, GET / with Host %s: %d, want 421", host, code)
		}
	}

	for _, trust := range []bool{false, true} {
		f := newFixture(t, "Film")
		h, err := auth.Hash("pw")
		if err != nil {
			t.Fatal(err)
		}
		f.opts.Settings.Password = h
		f.opts.TrustAnyName = trust
		f.start()
		if code := f.statusFor("GET", "/", "nas.example.com"); code != http.StatusSeeOther {
			t.Errorf("TrustAnyName %v with a password, GET /: %d, want the login redirect", trust, code)
		}
		if code := f.statusFor("GET", "/dav/Film.mkv", "nas.example.com"); code != http.StatusUnauthorized {
			t.Errorf("TrustAnyName %v with a password, GET /dav/Film.mkv: %d, want 401", trust, code)
		}
	}
}

// Final review finding 5: WebDAV clients start at the share's root, often
// without the slash, and need the challenge to know to send the password.
func TestDAVWithoutTheSlashAsksForThePassword(t *testing.T) {
	f := protectedFixture(t, "pw")
	for _, method := range []string{"PROPFIND", "GET"} {
		req, _ := http.NewRequest(method, f.srv.URL+"/dav", nil)
		resp, err := noRedirect.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "Basic") {
			t.Errorf("%s /dav: %d, %q, want 401 with a Basic challenge", method, resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
		}
	}
}

// Final review finding 10: logging out, or a new password, ends the
// session — an open status stream on it too.
func TestTheStatusStreamEndsWithItsSession(t *testing.T) {
	f := protectedFixture(t, "pw")
	c := f.login("pw")
	req, _ := http.NewRequest("GET", f.srv.URL+"/status/events", nil)
	req.AddCookie(c)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream: %d", resp.StatusCode)
	}
	if code, _, _ := f.postWithCookie("/logout", nil, c); code != http.StatusSeeOther {
		t.Fatalf("logout: %d", code)
	}
	ended := make(chan struct{})
	go func() {
		io.Copy(io.Discard, resp.Body)
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the stream still runs after its session ended")
	}
}
