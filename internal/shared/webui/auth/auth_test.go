package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

const testCookie = "test_session"

func testConfig() Config {
	return Config{
		Cookie: testCookie, Realm: "test",
		Public:     []string{"/_probe", "/login", "/logout", "/static/"},
		Ticketed:   []string{"/play/"},
		Basic:      []string{"/dav", "/dav/"},
		NoRedirect: []string{"/events"},
		LoginFailed: func(w http.ResponseWriter, r *http.Request, next string) {
			http.Error(w, "wrong", http.StatusUnauthorized)
		},
	}
}

func postLogin(a *Auth, password, next string) *http.Response {
	form := url.Values{"password": {password}, "next": {next}}
	r := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	a.Login(w, r)
	return w.Result()
}

func admittedWith(a *Auth, c *http.Cookie) bool {
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(c)
	return a.Admitted(r)
}

func TestAVerifiedPasswordIsNotHashedAgain(t *testing.T) {
	h, _ := Hash("pw")
	v := newVerifier(h)
	for range 3 {
		if !v.check("pw") {
			t.Fatal("the right password failed")
		}
	}
	if v.runs.Load() != 1 {
		t.Errorf("%d argon2id runs, want 1", v.runs.Load())
	}
	v.check("wrong")
	v.check("wrong")
	if v.runs.Load() != 3 {
		t.Errorf("%d runs, want every wrong attempt to cost one", v.runs.Load())
	}
}

// Each argon2id takes 64 MiB; a burst of guesses must not take the memory.
func TestWrongPasswordsAreCheckedOneAtATime(t *testing.T) {
	h, _ := Hash("pw")
	v := newVerifier(h)
	v.check("pw") // remembered: passes the queue
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v.check("wrong" + string(rune('a'+i)))
		}()
	}
	if !v.check("pw") {
		t.Error("the remembered password failed during the burst")
	}
	wg.Wait()
	if v.peak.Load() != 1 {
		t.Errorf("%d argon2id ran at once, want 1", v.peak.Load())
	}
}

// A login checked against the password before a change that lands right
// after must not still get a working session for it. loginRace lands the
// change deterministically at that point instead of relying on a real race.
func TestALoginRacingAPasswordChangeGetsNoSession(t *testing.T) {
	h1, _ := Hash("pw1")
	a := newAuth(t, testConfig(), h1)
	raced := false
	a.loginRace = func() {
		raced = true
		h2, err := Hash("pw2")
		if err != nil {
			t.Fatal(err)
		}
		a.verify.set(h2)
		a.sessions.clear()
	}
	resp := postLogin(a, "pw1", "/")
	if !raced {
		t.Fatal("the race seam never ran")
	}
	if resp.StatusCode == http.StatusSeeOther {
		t.Error("the login succeeded although the password changed mid-flight")
	}
	for _, c := range resp.Cookies() {
		if c.Name == testCookie && admittedWith(a, c) {
			t.Error("a session minted during a concurrent password change is still valid")
		}
	}
}

// Without a password there is nothing to log in to, and a session minted
// then would outlive a password set later.
func TestWithoutAPasswordLoginMakesNoSession(t *testing.T) {
	a := newAuth(t, testConfig(), "")
	resp := postLogin(a, "anything", "/status")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/status" {
		t.Errorf("%d → %q, want 303 to /status", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, c := range resp.Cookies() {
		if c.Name == testCookie {
			t.Error("a session was created without a password")
		}
	}
	a.sessions.mu.Lock()
	n := len(a.sessions.ids)
	a.sessions.mu.Unlock()
	if n != 0 {
		t.Errorf("%d sessions without a password, want none", n)
	}
}

// docs/shared-webui-design.md §3: the app names its paths; "/" at the end
// makes a prefix.
func TestThePathRulesDecideWhatNeedsTheLogin(t *testing.T) {
	h, _ := Hash("pw")
	g := newAuth(t, testConfig(), h).Guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/_probe", 200}, {"GET", "/_probe/x", 303},
		{"GET", "/static/", 200}, {"GET", "/static/a.css", 200},
		{"GET", "/login", 200}, {"POST", "/logout", 200},
		{"GET", "/play/abc/Film.mkv", 200},
		{"PROPFIND", "/dav", 401}, {"GET", "/dav/Film.mkv", 401}, {"GET", "/davx", 303},
		{"GET", "/events", 401}, {"GET", "/", 303}, {"POST", "/", 401},
	} {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest(c.method, c.path, nil))
		if w.Code != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.path, w.Code, c.want)
		}
		if c.want == 303 && w.Header().Get("Location") != "/login?next="+url.QueryEscape(c.path) {
			t.Errorf("%s %s: redirect to %q", c.method, c.path, w.Header().Get("Location"))
		}
	}
	for user, want := range map[string]int{"plex": 200, "": 200} {
		r := httptest.NewRequest("GET", "/dav/Film.mkv", nil)
		r.SetBasicAuth(user, "pw")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("Basic as %q: %d", user, w.Code)
		}
	}
	r := httptest.NewRequest("GET", "/dav", nil)
	r.SetBasicAuth("plex", "wrong")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != 401 || w.Header().Get("WWW-Authenticate") != `Basic realm="test"` {
		t.Errorf("wrong Basic password: %d, %q", w.Code, w.Header().Get("WWW-Authenticate"))
	}
}

// A new password ends every session; the browser that set it gets a fresh
// one, unless the password was removed.
func TestReplaceEndsEverySessionButAFreshOne(t *testing.T) {
	h1, _ := Hash("pw1")
	a := newAuth(t, testConfig(), h1)
	var old *http.Cookie
	for _, c := range postLogin(a, "pw1", "/").Cookies() {
		old = c
	}
	h2, _ := Hash("pw2")
	w := httptest.NewRecorder()
	a.Replace(w, h2)
	if admittedWith(a, old) {
		t.Error("a session from before the change is still admitted")
	}
	fresh := w.Result().Cookies()
	if len(fresh) != 1 || !admittedWith(a, fresh[0]) || !fresh[0].HttpOnly || fresh[0].SameSite != http.SameSiteStrictMode {
		t.Errorf("fresh cookie %+v, want one strict, HttpOnly, admitted session", fresh)
	}
	if !a.Check("pw2") || a.Check("pw1") {
		t.Error("the check still follows the old password")
	}
	w = httptest.NewRecorder()
	a.Replace(w, "")
	if a.Enabled() || len(w.Result().Cookies()) != 0 {
		t.Error("removing the password left protection on or set a cookie")
	}
}

func TestInsideKeepsALoginOnTheSite(t *testing.T) {
	for next, want := range map[string]string{
		"/status": "/status", "//evil.example/": "/", "https://evil.example": "/", "": "/",
		"/\t/evil.example/": "/", "/\\evil.example": "/", "javascript:alert(1)": "/", "/\nfoo": "/",
	} {
		if got := Inside(next); got != want {
			t.Errorf("Inside(%q) = %q, want %q", next, got, want)
		}
	}
}

func TestHomeName(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1:8765": true, "[::1]:8765": true, "[fe80::1%25en0]:8765": true, "localhost:8765": true,
		"LOCALHOST": true, "nas": true, "nas.local": true, "nas.lan:8765": true, "nas.home.arpa": true,
		"nas.internal": true, "nas.local.": true,
		"rebind.example.com": false, "evil.example.local.example.com": false, "nas.fritz.box": false,
	} {
		if got := HomeName(host); got != want {
			t.Errorf("HomeName(%q) = %v, want %v", host, got, want)
		}
	}
}

func newAuth(t *testing.T, c Config, hash string) *Auth {
	t.Helper()
	a, err := New(c, hash)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func sessionOf(t *testing.T, resp *http.Response) *http.Cookie {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name == testCookie && c.MaxAge >= 0 {
			return c
		}
	}
	t.Fatal("no session cookie")
	return nil
}

func TestNewRefusesAnIncompleteConfig(t *testing.T) {
	for name, change := range map[string]func(*Config){
		"Cookie":      func(c *Config) { c.Cookie = "" },
		"Realm":       func(c *Config) { c.Realm = "" },
		"LoginFailed": func(c *Config) { c.LoginFailed = nil },
	} {
		c := testConfig()
		change(&c)
		if _, err := New(c, ""); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("without %s: err %v, want one naming it", name, err)
		}
	}
}

func TestLogoutEndsOnlyItsOwnSession(t *testing.T) {
	hash, err := Hash("pw")
	if err != nil {
		t.Fatal(err)
	}
	a := newAuth(t, testConfig(), hash)
	one := sessionOf(t, postLogin(a, "pw", "/"))
	two := sessionOf(t, postLogin(a, "pw", "/"))

	r := httptest.NewRequest("POST", "/logout", nil)
	r.AddCookie(one)
	w := httptest.NewRecorder()
	a.Logout(w, r)
	resp := w.Result()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Errorf("logout answers %d to %q, want 303 to /login", resp.StatusCode, resp.Header.Get("Location"))
	}
	cleared := false
	for _, c := range resp.Cookies() {
		cleared = cleared || c.Name == testCookie && c.MaxAge < 0
	}
	if !cleared {
		t.Error("the browser keeps its cookie")
	}
	if admittedWith(a, one) {
		t.Error("the session that logged out still counts")
	}
	if !admittedWith(a, two) {
		t.Error("logging out ended another browser's session too")
	}
}

func TestHomeHostRefusesAPublicNameUntilAPasswordIsSet(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	refuse := func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "refused", http.StatusMisdirectedRequest)
	}
	code := func(a *Auth, host string) int {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		a.HomeHost(next, refuse).ServeHTTP(w, r)
		return w.Code
	}
	open := newAuth(t, testConfig(), "")
	if c := code(open, "rebind.example.com"); c != http.StatusMisdirectedRequest {
		t.Errorf("a public name without a password: %d, want 421", c)
	}
	if c := code(open, "nas.local:8666"); c != http.StatusNoContent {
		t.Errorf("a home name: %d, want it through", c)
	}
	hash, err := Hash("pw")
	if err != nil {
		t.Fatal(err)
	}
	if c := code(newAuth(t, testConfig(), hash), "rebind.example.com"); c != http.StatusNoContent {
		t.Errorf("a public name with a password: %d, want it through", c)
	}
}

// Config.TrustAnyName drops the home-name check for an app that runs where
// the owner trusts the network (the DSM package); a password still guards.
func TestTrustAnyNameAdmitsEveryName(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	refuse := func(w http.ResponseWriter, r *http.Request) { http.Error(w, "refused", http.StatusMisdirectedRequest) }
	c := testConfig()
	c.TrustAnyName = true
	a := newAuth(t, c, "")
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "nas.example.com"
	w := httptest.NewRecorder()
	a.HomeHost(next, refuse).ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Errorf("a public name with TrustAnyName: %d, want it through", w.Code)
	}
}
