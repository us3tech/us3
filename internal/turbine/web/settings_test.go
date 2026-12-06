package web

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/webui"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/settings"
	"github.com/us3tech/us3/internal/turbine/shelf"
	"github.com/us3tech/us3/internal/turbine/status"
)

// fakeSystem stands in for the desktop's System (web.go): it remembers
// every Set… call, its argument and the language of every call, and can be
// told to fail one named switch, without ever touching a real nzblnk:
// registration (docs/desktop-design.md §6).
type fakeSystem struct {
	mu     sync.Mutex
	state  SystemState
	calls  []string
	langs  []string
	states int
	fail   map[string]error
	// entered and release, when set, hold State() until the test lets it
	// return.
	entered, release chan struct{}
}

func (f *fakeSystem) State(lang string) SystemState {
	f.mu.Lock()
	f.langs = append(f.langs, lang)
	f.states++
	st := f.state
	entered, release := f.entered, f.release
	f.mu.Unlock()
	if entered != nil {
		entered <- struct{}{}
		<-release
	}
	return st
}

func (f *fakeSystem) States() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.states
}

func (f *fakeSystem) SetLinks(on bool, lang string) error {
	return f.set("links", on, lang, &f.state.Links)
}
func (f *fakeSystem) SetAutostart(on bool, lang string) error {
	return f.set("autostart", on, lang, &f.state.Autostart)
}
func (f *fakeSystem) SetStartMenu(on bool, lang string) error {
	return f.set("startmenu", on, lang, &f.state.StartMenu)
}

func (f *fakeSystem) set(name string, on bool, lang string, field *bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name+":"+strconv.FormatBool(on))
	f.langs = append(f.langs, lang)
	if err := f.fail[name]; err != nil {
		return err
	}
	*field = on
	return nil
}

func (f *fixture) newsForm(action string, change func(url.Values)) url.Values {
	host, port := f.news.HostPort()
	v := url.Values{"action": {action}, "host": {host}, "port": {itoa(port)},
		"user": {f.opts.Access.User}, "password": {""}, "connections": {"4"}}
	change(v)
	return v
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestTheNewsServerPasswordIsNeverSent(t *testing.T) {
	f := newFixture(t)
	f.opts.Access.User, f.opts.Access.Pass = "viewer", "s3cret-pw"
	f.opts.FileAccess = f.opts.Access
	f.start()
	_, body := f.get("/settings")
	if strings.Contains(body, "s3cret-pw") {
		t.Fatal("the settings page carries the news server password")
	}
	if !strings.Contains(body, `name="password"`) {
		t.Error("no password field to overwrite it with")
	}
}

func TestTestConnectionSaysWhatTheServerAnswered(t *testing.T) {
	f := newFixture(t)
	_, _, body := f.post("/settings/news", f.newsForm("test", func(v url.Values) {}))
	if !strings.Contains(body, `data-answer="ok"`) {
		t.Error("a working server is not reported as working")
	}
	f.news.RejectAuth(481, "Authentication failed")
	_, _, body = f.post("/settings/news", f.newsForm("test", func(v url.Values) {
		v.Set("user", "viewer")
		v.Set("password", "wrong")
	}))
	if !strings.Contains(body, `data-answer="login"`) {
		t.Error("a refused login is not reported as such")
	}
	if data, _ := os.ReadFile(f.opts.AccessPath); len(data) != 0 {
		t.Error("testing wrote the access file")
	}
}

// postResult posts form as the page's script does for a test: asking
// for the result alone.
func (f *fixture) postResult(path string, form url.Values) (int, webui.TestResult, string) {
	f.t.Helper()
	r, _ := http.NewRequest("POST", f.srv.URL+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	resp, err := noRedirect.Do(r)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		f.t.Fatalf("content type %q, want JSON:\n%s", ct, raw)
	}
	var res webui.TestResult
	if err := json.Unmarshal(raw, &res); err != nil {
		f.t.Fatalf("%v:\n%s", err, raw)
	}
	return resp.StatusCode, res, string(raw)
}

func TestTestConnectionAnswersWithTheResultAlone(t *testing.T) {
	f := newFixture(t)
	f.news.RejectAuth(481, "Authentication failed")
	code, res, raw := f.postResult("/settings/news", f.newsForm("test", func(v url.Values) {
		v.Set("user", "viewer")
		v.Set("password", "typed-secret")
	}))
	if code != http.StatusOK || res.Answer != "login" || res.Error != "" || res.Text == "" {
		t.Errorf("%d %+v", code, res)
	}
	if strings.Contains(raw, "typed-secret") {
		t.Error("the result carries the password")
	}
	f.news.RejectAuth(0, "")
	if _, res, _ := f.postResult("/settings/news", f.newsForm("test", func(v url.Values) {})); res.Answer != "ok" {
		t.Errorf("a working server: %+v", res)
	}
	// A refused form is the card's error, alone too.
	code, res, _ = f.postResult("/settings/news", f.newsForm("test", func(v url.Values) { v.Set("connections", "0") }))
	if code != http.StatusUnprocessableEntity || res.Error != "connections" || res.Answer != "" || res.Text == "" {
		t.Errorf("a refused form: %d %+v", code, res)
	}
	if data, _ := os.ReadFile(f.opts.AccessPath); len(data) != 0 {
		t.Error("testing wrote the access file")
	}
}

// Saving still answers with the page's redirect: only a test is sent alone.
func TestSavingIgnoresTheRequestForAResult(t *testing.T) {
	f := newFixture(t)
	r, _ := http.NewRequest("POST", f.srv.URL+"/settings/news", strings.NewReader(f.newsForm("save", func(v url.Values) {}).Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	resp, err := noRedirect.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("saving answered %d", resp.StatusCode)
	}
}

// docs/web-design.md §6.1: otherwise whoever reaches the interface could
// send the stored password to a server of their own.
func TestChangingTheHostWantsThePasswordAgain(t *testing.T) {
	f := newFixture(t)
	f.opts.Access.User, f.opts.Access.Pass = "viewer", "stored"
	f.opts.FileAccess = f.opts.Access
	f.start()
	for _, action := range []string{"test", "save"} {
		code, _, body := f.post("/settings/news", f.newsForm(action, func(v url.Values) {
			v.Set("host", "news.attacker.example")
			v.Set("user", "viewer")
		}))
		if code != http.StatusUnprocessableEntity || !strings.Contains(body, `data-error="password-again"`) {
			t.Errorf("%s: %d, want 422 asking for the password again", action, code)
		}
	}
	if _, err := os.Stat(f.opts.AccessPath); err == nil {
		t.Error("the access file was written")
	}
}

// docs/web-design.md §6.1: turning SSL off is as sensitive as changing the
// server or the user — the stored password would otherwise travel to the
// same server in the clear.
func TestTurningSSLOffWantsThePasswordAgain(t *testing.T) {
	f := newFixture(t)
	f.opts.Access.User, f.opts.Access.Pass = "viewer", "stored"
	f.opts.Access.Plain = false
	f.opts.FileAccess = f.opts.Access
	f.start()
	for _, action := range []string{"test", "save"} {
		// newsForm leaves "tls" unset, i.e. off — SSL was on, so this turns
		// it off with host and user unchanged.
		code, _, body := f.post("/settings/news", f.newsForm(action, func(v url.Values) {}))
		if code != http.StatusUnprocessableEntity || !strings.Contains(body, `data-error="password-again"`) {
			t.Errorf("%s: %d, want 422 asking for the password again", action, code)
		}
	}
	if _, err := os.Stat(f.opts.AccessPath); err == nil {
		t.Error("the access file was written")
	}
}

func TestSavingKeepsThePasswordAndSwapsThePool(t *testing.T) {
	f := newFixture(t)
	f.opts.Access.User, f.opts.Access.Pass = "viewer", "stored"
	f.opts.FileAccess = f.opts.Access
	f.start()
	code, loc, _ := f.post("/settings/news", f.newsForm("save", func(v url.Values) {
		v.Set("user", "viewer")
		v.Set("connections", "6")
	}))
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=news") {
		t.Fatalf("%d → %q", code, loc)
	}
	got, err := library.LoadAccess(f.opts.AccessPath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Pass != "stored" || got.Connections != 6 || !got.Plain {
		t.Errorf("access file %+v, want the old password, 6 connections, no TLS", got)
	}
	if f.s.conns.Stats().Size != 6 {
		t.Errorf("pool size %d, want the new 6 without a restart", f.s.conns.Stats().Size)
	}
}

// The password may come from the environment; saving the
// page must not write it to disk (web.Options).
func TestAPasswordFromTheEnvironmentStaysOffDisk(t *testing.T) {
	f := newFixture(t)
	f.opts.Access.User, f.opts.Access.Pass = "viewer", "from-env"
	f.opts.FileAccess = library.Access{Host: f.opts.Access.Host, Port: f.opts.Access.Port, Plain: true, Connections: 4}
	f.start()
	f.post("/settings/news", f.newsForm("save", func(v url.Values) { v.Set("user", "viewer") }))
	data, _ := os.ReadFile(f.opts.AccessPath)
	if strings.Contains(string(data), "from-env") {
		t.Fatal("the password from the environment was written to the access file")
	}
	if f.s.access.Pass != "from-env" {
		t.Error("the running service lost the password it dials with")
	}
}

func TestARefusingServerStandsUntilItAnswersAgain(t *testing.T) {
	f := newFixture(t, "Film")
	f.news.Greet(502, "Too many connections")
	f.get("/dav/Film.mkv")
	st := f.s.st.Standing()
	if len(st) != 1 || st[0].Kind != status.NewsServer || webui.Classify(st[0].Err) != "toomany" {
		t.Fatalf("standing %+v, want one news server notice", st)
	}
	f.news.Greet(0, "")
	f.get("/dav/Film.mkv")
	if len(f.s.st.Standing()) != 0 {
		t.Error("the notice stayed after the server answered again")
	}
}

func TestSharesSaveAndSayWhenARestartIsNeeded(t *testing.T) {
	f := newFixture(t)
	_, loc, _ := f.post("/settings/shares", url.Values{"webport": {"9000"}, "webdav": {"on"}})
	if !strings.Contains(loc, "done=restart") {
		t.Errorf("redirect %q, want the restart hint", loc)
	}
	set, _ := settings.Load(f.opts.SettingsPath)
	if set.Port != 9000 || !set.WebDAV {
		t.Errorf("settings file %+v", set)
	}
	f.post("/settings/shares", url.Values{"webport": {"9000"}})
	if code, _ := f.get("/dav/"); code != http.StatusNotFound {
		t.Errorf("WebDAV still answers after being switched off: %d", code)
	}
}

func TestAMountFolderMustExistAndBeEmpty(t *testing.T) {
	f := newFixture(t)
	mounted := make(chan string, 1)
	f.opts.Mount = func(dir string, _ *shelf.Shelf, stop <-chan struct{}) error {
		mounted <- dir
		<-stop
		return nil
	}
	f.start()
	full := t.TempDir()
	os.WriteFile(full+"/x", nil, 0o600)
	for dir, kind := range map[string]string{"/does/not/exist": "mount-missing", full: "mount-notempty"} {
		code, _, body := f.post("/settings/shares", url.Values{"webport": {"8765"}, "webdav": {"on"}, "mount": {dir}})
		if code != http.StatusUnprocessableEntity || !strings.Contains(body, `data-error="`+kind+`"`) {
			t.Errorf("%s: %d, want 422 %s", dir, code, kind)
		}
	}
	empty := t.TempDir()
	f.post("/settings/shares", url.Values{"webport": {"8765"}, "webdav": {"on"}, "mount": {empty}})
	if got := <-mounted; got != empty {
		t.Errorf("mounted %q, want %q", got, empty)
	}
}

func TestTheMountFieldIsHiddenWithoutFUSE(t *testing.T) {
	f := newFixture(t)
	_, body := f.get("/settings")
	if strings.Contains(body, `name="mount"`) {
		t.Error("a mount field on a system without FUSE")
	}
}

func TestTheLanguageIsSaved(t *testing.T) {
	f := newFixture(t)
	f.post("/settings/language", url.Values{"lang": {"de"}})
	_, body := f.get("/", "Accept-Language", "en")
	if !strings.Contains(body, `<html lang="de">`) {
		t.Error("the saved language does not win over the browser")
	}
	if set, _ := settings.Load(f.opts.SettingsPath); set.Lang != "de" {
		t.Errorf("settings file has %q", set.Lang)
	}
}

// Task 12 review finding 1: shares and language both read, then write,
// settings.Settings. Run concurrently and without a lock spanning the whole
// read-validate-write-publish sequence, the later save's write can land on
// a settings value read before the other save's write — reverting it, in
// the file and in memory.
func TestConcurrentSharesAndLanguageSavesKeepBothChanges(t *testing.T) {
	f := newFixture(t)
	for i := range 50 {
		webdav := i%2 == 0
		lang := "en"
		if i%2 == 0 {
			lang = "de"
		}
		shares := url.Values{"webport": {"8765"}}
		if webdav {
			shares.Set("webdav", "on")
		}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			f.post("/settings/shares", shares)
		}()
		go func() {
			defer wg.Done()
			f.post("/settings/language", url.Values{"lang": {lang}})
		}()
		wg.Wait()

		set, err := settings.Load(f.opts.SettingsPath)
		if err != nil {
			t.Fatal(err)
		}
		if set.WebDAV != webdav || set.Lang != lang {
			t.Fatalf("round %d: settings file has WebDAV=%v Lang=%q, want %v/%q — one save's change was lost",
				i, set.WebDAV, set.Lang, webdav, lang)
		}
		f.s.mu.Lock()
		mem := f.s.settings
		f.s.mu.Unlock()
		if mem.WebDAV != webdav || mem.Lang != lang {
			t.Fatalf("round %d: settings in memory have WebDAV=%v Lang=%q, want %v/%q — one save's change was lost",
				i, mem.WebDAV, mem.Lang, webdav, lang)
		}
	}
}

// Final review finding 1: the access and settings files are line based, so
// a line break in a form value would write a key of its own — an Auth or a
// Password line nobody chose.
func TestControlCharactersNeverReachTheFiles(t *testing.T) {
	f := newFixture(t)
	for field, value := range map[string]string{
		"host":     "news.example\nAuth = a:b",
		"user":     "viewer\rAuth = a:b",
		"password": "pw\nHost = evil.example",
	} {
		for _, action := range []string{"test", "save"} {
			code, _, body := f.post("/settings/news", f.newsForm(action, func(v url.Values) {
				v.Set("user", "viewer")
				v.Set("password", "pw")
				v.Set(field, value)
			}))
			if code != http.StatusUnprocessableEntity || !strings.Contains(body, `data-error="control"`) {
				t.Errorf("%s %s: %d, want 422 control", action, field, code)
			}
		}
	}
	if _, err := os.Stat(f.opts.AccessPath); err == nil {
		t.Error("the access file was written")
	}

	f.opts.Mount = func(_ string, _ *shelf.Shelf, stop <-chan struct{}) error { <-stop; return nil }
	f.start()
	dir := filepath.Join(t.TempDir(), "x\nPassword = y")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Skipf("this file system refuses a line break in a name: %v", err)
	}
	code, _, body := f.post("/settings/shares", url.Values{"webport": {"8765"}, "mount": {dir}})
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, `data-error="control"`) {
		t.Errorf("mount folder with a line break: %d, want 422 control", code)
	}
	if _, err := os.Stat(f.opts.SettingsPath); err == nil {
		t.Error("the settings file was written")
	}
}

func TestSavingTheNewsServerKeepsTheWebDAVLogin(t *testing.T) {
	f := newFixture(t)
	f.opts.FileAccess.Auth = "plex:secret"
	f.start()
	code, _, _ := f.post("/settings/news", f.newsForm("save", func(v url.Values) { v.Set("connections", "5") }))
	if code != http.StatusSeeOther {
		t.Fatalf("save: %d", code)
	}
	got, err := library.LoadAccess(f.opts.AccessPath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Auth != "plex:secret" {
		t.Errorf("Auth after a save %q, want it kept", got.Auth)
	}
}

// Final review finding 7: under a login from the environment the user on
// the page is not the file's, and an empty password field would write that
// user beside the file's password — a pair that never belonged together.
func TestSavingUnderAnEnvironmentLoginWantsThePasswordAgain(t *testing.T) {
	f := newFixture(t)
	f.opts.Access.User, f.opts.Access.Pass = "viewer", "from-env"
	f.opts.FileAccess.User, f.opts.FileAccess.Pass = "owner", "from-file"
	f.start()
	code, _, body := f.post("/settings/news", f.newsForm("save", func(v url.Values) { v.Set("user", "viewer") }))
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, `data-error="password-again"`) {
		t.Errorf("save: %d, want 422 asking for the password again", code)
	}
	if _, err := os.Stat(f.opts.AccessPath); err == nil {
		t.Error("the access file was written")
	}
	code, _, _ = f.post("/settings/news", f.newsForm("save", func(v url.Values) {
		v.Set("user", "viewer")
		v.Set("password", "typed")
	}))
	if code != http.StatusSeeOther {
		t.Fatalf("save with the password: %d", code)
	}
	if got, _ := library.LoadAccess(f.opts.AccessPath); got.User != "viewer" || got.Pass != "typed" {
		t.Errorf("access file has %q/%q, want viewer/typed", got.User, got.Pass)
	}
}

// A server's line is quoted as it gave it, but never the password it was
// sent, typed or stored, in the page or in the result alone.
func TestTestConnectionHidesThePasswordInTheServersAnswer(t *testing.T) {
	f := newFixture(t)
	f.opts.Access.User, f.opts.Access.Pass = "viewer", "stored-secret"
	f.opts.FileAccess = f.opts.Access
	f.start()
	for _, pass := range []string{"typed-secret", "stored-secret"} {
		f.news.RejectAuth(400, "Refused, "+pass+" is not welcome here")
		form := f.newsForm("test", func(v url.Values) {
			v.Set("user", "viewer")
			if pass == "typed-secret" {
				v.Set("password", pass)
			}
		})
		_, _, page := f.post("/settings/news", form)
		if !strings.Contains(page, `data-answer="other"`) || !strings.Contains(page, "is not welcome here") {
			t.Fatalf("%s: the server's line is not quoted:\n%s", pass, page)
		}
		if strings.Contains(page, pass) {
			t.Errorf("the page quotes %s", pass)
		}
		_, res, raw := f.postResult("/settings/news", form)
		if res.Answer != "other" || !strings.Contains(res.Text, "********") {
			t.Errorf("%s: result %+v", pass, res)
		}
		if strings.Contains(raw, pass) {
			t.Errorf("the result quotes %s", pass)
		}
	}
}

// Final review finding 3: "Test connection" must not become a way to read
// the banner of whatever else listens in the network.
func TestTestConnectionDoesNotQuoteOtherServices(t *testing.T) {
	f := newFixture(t)
	for _, banner := range []string{"SSH-2.0-OpenSSH_9.6 banner-secret\r\n", "220 banner-secret ESMTP\r\n", "HTTP/1.1 400 banner-secret\r\n"} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Write([]byte(banner))
			io.Copy(io.Discard, c)
			c.Close()
		}()
		_, port, _ := net.SplitHostPort(ln.Addr().String())
		_, _, body := f.post("/settings/news", f.newsForm("test", func(v url.Values) {
			v.Set("host", "127.0.0.1")
			v.Set("port", port)
		}))
		ln.Close()
		if !strings.Contains(body, `data-answer="notnews"`) {
			t.Errorf("%q: not reported as no news server", banner)
		}
		if strings.Contains(body, "banner-secret") {
			t.Errorf("%q: the page quotes the banner", banner)
		}
	}
}

// Final review finding 6: a news save that lands after Close must not
// install a fresh pool nobody will close.
func TestNoPoolIsSwappedInAfterClose(t *testing.T) {
	f := newFixture(t)
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	f.post("/settings/news", f.newsForm("save", func(v url.Values) { v.Set("connections", "6") }))
	if n := f.s.conns.Stats().Size; n != 4 {
		t.Errorf("pool size %d after Close, want the closed pool's 4 — a new one was swapped in", n)
	}
}

func TestTheTraySwitchIsSavedAndApplied(t *testing.T) {
	f := newFixture(t)
	var shown []bool
	f.opts.ShowTray = func(v bool) { shown = append(shown, v) }
	f.start()

	_, page := f.get("/settings")
	if !strings.Contains(page, `name="tray"`) {
		t.Fatal("no tray switch on the settings page")
	}
	code, loc, _ := f.post("/settings/desktop", url.Values{"action": {"save"}})
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=saved") {
		t.Fatalf("save: %d %q, want a redirect to done=saved", code, loc)
	}
	back, _ := settings.Load(f.opts.SettingsPath)
	if back.Tray {
		t.Error("an unchecked switch left Tray = yes in the file")
	}
	if len(shown) != 1 || shown[0] {
		t.Errorf("ShowTray calls %v, want one call with false", shown)
	}
}

func TestNoDesktopCardWithoutDesktopFunctions(t *testing.T) {
	f := newFixture(t)
	if _, page := f.get("/settings"); strings.Contains(page, `id="desktop"`) {
		t.Error("a desktop card without Quit or ShowTray")
	}
	if code, _, _ := f.post("/settings/desktop", url.Values{"action": {"quit"}}); code != http.StatusNotFound {
		t.Errorf("quit without a Quit function: %d, want 404", code)
	}
}

// Quit closes the server; the page saying so must arrive first.
func TestQuitAnswersBeforeItStops(t *testing.T) {
	f := newFixture(t)
	quit := make(chan struct{})
	f.opts.Quit = func() { close(quit) }
	f.start()

	code, _, body := f.post("/settings/desktop", url.Values{"action": {"quit"}})
	if code != http.StatusOK || !strings.Contains(body, `data-quit`) || !strings.Contains(body, "</html>") {
		t.Fatalf("quit: %d, body complete=%v, want the whole quit page", code, strings.Contains(body, "</html>"))
	}
	select {
	case <-quit:
	case <-time.After(2 * time.Second):
		t.Fatal("Quit was never called")
	}
}

func TestTheSwitchesShowTheSystemsState(t *testing.T) {
	f := newFixture(t)
	f.opts.System = &fakeSystem{state: SystemState{Links: true, CanLinks: true, CanAutostart: true, CanStartMenu: false}}
	f.start()

	_, body := f.get("/settings")
	if !strings.Contains(body, `name="links"`) || !strings.Contains(body, `name="links" checked`) {
		t.Error("Links=true is not shown as a checked checkbox")
	}
	if !strings.Contains(body, `name="autostart"`) {
		t.Error("CanAutostart=true does not show the switch")
	}
	if strings.Contains(body, `name="startmenu"`) {
		t.Error("CanStartMenu=false still shows the switch")
	}
}

func TestSavingTheCardSetsOnlyWhatChanged(t *testing.T) {
	f := newFixture(t)
	sys := &fakeSystem{state: SystemState{CanLinks: true, CanAutostart: true, CanStartMenu: true}}
	f.opts.System = sys
	f.start()

	code, loc, _ := f.post("/settings/desktop", url.Values{"action": {"save"}, "links": {"on"}})
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=saved") {
		t.Fatalf("save: %d %q, want a redirect to done=saved", code, loc)
	}
	if len(sys.calls) != 1 || sys.calls[0] != "links:true" {
		t.Errorf("calls %v, want only links:true", sys.calls)
	}
}

// A switch that fails must not hold the others hostage, and the page must
// show the failure (docs/desktop-design.md §4).
func TestOneFailingSwitchLeavesTheOthersApplied(t *testing.T) {
	f := newFixture(t)
	sys := &fakeSystem{
		state: SystemState{CanLinks: true, CanAutostart: true},
		fail:  map[string]error{"links": errors.New("boom")},
	}
	f.opts.System = sys
	f.start()

	code, _, body := f.post("/settings/desktop", url.Values{"action": {"save"}, "links": {"on"}, "autostart": {"on"}})
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, `data-error="system"`) {
		t.Fatalf("%d, want 422 with data-error=\"system\"", code)
	}
	foundLinks, foundAutostart := false, false
	for _, c := range sys.calls {
		switch c {
		case "links:true":
			foundLinks = true
		case "autostart:true":
			foundAutostart = true
		}
	}
	if !foundLinks {
		t.Error("SetLinks was never called")
	}
	if !foundAutostart {
		t.Error("SetAutostart was not called after SetLinks failed")
	}
	if !sys.state.Autostart {
		t.Error("autostart was not actually applied")
	}
	if sys.state.Links {
		t.Error("links reports applied although SetLinks failed")
	}
}

// A notice and an error on the page are for the viewer: the switches must
// hear the page's language, not the process's — an app started from Finder
// has no LANG at all.
func TestTheSwitchesHearThePagesLanguage(t *testing.T) {
	f := newFixture(t)
	f.opts.Settings.Lang = "de"
	sys := &fakeSystem{state: SystemState{CanLinks: true, CanAutostart: true}}
	f.opts.System = sys
	f.start()

	f.get("/settings")
	f.post("/settings/desktop", url.Values{"action": {"save"}, "links": {"on"}, "autostart": {"on"}})
	f.post("/settings/desktop", url.Values{"action": {"links"}})
	if len(sys.calls) == 0 {
		t.Fatal("no switch was set")
	}
	for _, lang := range sys.langs {
		if lang != "de" {
			t.Fatalf("languages %q, want the page's de throughout", sys.langs)
		}
	}
}

// The cached state is per language: a Note in one language must not reach
// a page in another.
func TestTheStateIsCachedPerLanguage(t *testing.T) {
	f := newFixture(t)
	sys := &fakeSystem{state: SystemState{CanLinks: true}}
	f.opts.System = sys
	f.start()

	f.s.systemState("de")
	f.s.systemState("en")
	f.s.systemState("de")
	if n := sys.States(); n != 2 {
		t.Errorf("State called %d times, want once per language", n)
	}
}

// A State() that started before a switch changed and returns after it must
// not be cached: it would show the old state for the whole cache lifetime.
func TestAStaleStateIsNotCached(t *testing.T) {
	f := newFixture(t)
	sys := &fakeSystem{state: SystemState{CanLinks: true},
		entered: make(chan struct{}), release: make(chan struct{})}
	f.opts.System = sys
	f.start()

	done := make(chan struct{})
	go func() {
		f.s.systemState("en")
		close(done)
	}()
	<-sys.entered
	f.s.clearSystemState()
	sys.mu.Lock()
	release := sys.release
	sys.entered, sys.release = nil, nil
	sys.mu.Unlock()
	close(release)
	<-done

	f.s.systemState("en")
	if n := sys.States(); n != 2 {
		t.Errorf("State called %d times, want a fresh read after the stale one", n)
	}
}

// Saving compares the posted switches against the system as it is now, not
// against a cached state that a change outside turbine has since overtaken.
func TestSavingComparesAgainstTheLiveState(t *testing.T) {
	f := newFixture(t)
	sys := &fakeSystem{state: SystemState{CanLinks: true}}
	f.opts.System = sys
	f.start()

	f.get("/settings") // caches Links = false
	sys.mu.Lock()
	sys.state.Links = true // the user picked turbine elsewhere meanwhile
	sys.mu.Unlock()

	f.post("/settings/desktop", url.Values{"action": {"save"}})
	if len(sys.calls) != 1 || sys.calls[0] != "links:false" {
		t.Errorf("calls %v, want links:false against the live state", sys.calls)
	}
}

// Without the tray switch and without a single system switch the card has
// nothing to save.
func TestNoSaveButtonWithoutASwitch(t *testing.T) {
	f := newFixture(t)
	f.opts.Quit = func() {}
	f.opts.System = &fakeSystem{}
	f.start()

	_, body := f.get("/settings")
	if !strings.Contains(body, `id="desktop"`) {
		t.Fatal("the quit button's card is gone")
	}
	if strings.Contains(body[strings.Index(body, `id="desktop"`):], `value="save"`) {
		t.Error("a Save button on a card without switches")
	}
}

// The note under the links switch already explains a failed switch-off;
// the same sentence must not stand in the banner as well.
func TestANotedFailureIsShownOnce(t *testing.T) {
	const why = "There is no earlier handler, so turbine stays."
	f := newFixture(t)
	sys := &fakeSystem{
		state: SystemState{CanLinks: true, Links: true, Note: why},
		fail:  map[string]error{"links": errors.New(why)},
	}
	f.opts.System = sys
	f.start()

	code, _, body := f.post("/settings/desktop", url.Values{"action": {"save"}})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("%d, want 422", code)
	}
	if n := strings.Count(body, why); n != 1 {
		t.Errorf("the explanation appears %d times, want once", n)
	}
}

func TestNoSystemNoSwitches(t *testing.T) {
	f := newFixture(t)
	f.opts.ShowTray = func(bool) {}
	f.start()

	_, body := f.get("/settings")
	if strings.Contains(body, `name="links"`) || strings.Contains(body, `name="autostart"`) || strings.Contains(body, `name="startmenu"`) {
		t.Error("a system switch shown without Options.System")
	}
	if !strings.Contains(body, `name="tray"`) {
		t.Error("the tray switch disappeared")
	}
}

// By the time the browser acts on the quit page, Quit has already closed
// the server — so the page must fetch nothing from it (manual acceptance
// finding: the page arrived unstyled, with a broken icon and dead links).
func TestQuitPageIsSelfContained(t *testing.T) {
	f := newFixture(t)
	f.opts.Quit = func() {}
	f.start()

	_, _, body := f.post("/settings/desktop", url.Values{"action": {"quit"}})
	if !strings.Contains(body, `data-quit`) {
		t.Fatal("quit page: no data-quit marker")
	}
	if !strings.Contains(body, "<style") {
		t.Error("quit page: no inlined stylesheet")
	}
	if strings.Contains(body, "/static/") {
		t.Error("quit page: still references /static/, which is gone once Quit runs")
	}
	if strings.Contains(body, `href="/`) || strings.Contains(body, `src="/`) {
		t.Error("quit page: a href or src attribute would still reach the (closed) server")
	}
}

func TestThePlaybackCardOffersThreeWays(t *testing.T) {
	f := newFixture(t)
	_, body := f.get("/settings")
	for _, want := range []string{
		`id="playback"`,
		`name="player" value="playlist" checked`,
		`name="player" value="iina"`,
		`name="player" value="browser"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the settings page lacks %s", want)
		}
	}
	for _, sel := range []string{`data-playback-choice`, `data-iina`} {
		if !regexp.MustCompile(`<[^>]*` + sel + `[^>]*\shidden[\s>]`).MatchString(body) {
			t.Errorf("%s is not hidden without script", sel)
		}
	}
	if !regexp.MustCompile(`<noscript><p class="muted">Choosing a player needs JavaScript`).MatchString(body) {
		t.Error("without script nothing says the choice needs it")
	}
	if strings.Contains(body, `action="/settings/playback"`) {
		t.Error("the card posts to the server; the choice belongs to the device")
	}
	_, body = f.get("/settings", "Accept-Language", "de")
	if !strings.Contains(body, "Wiedergabe auf diesem Gerät") {
		t.Error("the card has no German heading")
	}
}
