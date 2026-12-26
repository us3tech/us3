package web

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/webui/auth"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/settings"
	"github.com/us3tech/us3/internal/turbine/status"
)

// update rewrites the snapshots instead of comparing against them:
//
//	go test ./internal/turbine/web/ -run TestPagesMatchTheirSnapshots -update
//
// A rewrite is for a difference that is meant and named, never to make an
// unexplained one go away (docs/shared-webui-design.md §5).
var update = flag.Bool("update", false, "rewrite the page snapshots in testdata/pages")

// snapshotHost is the address every snapshot request names: the status
// page prints it, and a test server's port would differ from run to run.
const snapshotHost = "127.0.0.1:8765"

const snapshotPassword = "pw"

// snapshotServer serves a fixed library and a news server that is never
// dialled: nothing on a page may differ between two runs or two machines.
func snapshotServer(t *testing.T, change func(*Options)) *Server {
	t.Helper()
	dir := t.TempDir()
	var lines []string
	for _, e := range []struct {
		title string
		size  uint64
	}{
		{"Filme/Mountain Hike", 1_843_200_000}, {"Filme/Sintel", 700_000}, {"Tears of Steel", 365_000_000},
	} {
		tok, err := token.New(e.size, 128, "mkv", 0)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, library.Link{Title: e.title, Token: tok}.String())
	}
	libPath := filepath.Join(dir, "library")
	if err := os.WriteFile(libPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	acc := library.Access{Host: "news.example.invalid", Port: 563, User: "reader", Pass: "secret", Connections: 8}
	o := Options{
		LibraryPath:  libPath,
		AccessPath:   filepath.Join(dir, "access"),
		SettingsPath: filepath.Join(dir, "settings"),
		Access:       acc,
		FileAccess:   acc,
		Settings:     settings.Default(),
		Port:         8765,
	}
	if change != nil {
		change(&o)
	}
	s := New(o)
	t.Cleanup(func() { s.Close() })
	return s
}

// call sends one request through h without a network. A "Host" pair in
// header sets the request's host instead of a header.
func call(t *testing.T, h http.Handler, method, target string, form url.Values, header ...string) *http.Response {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	r := httptest.NewRequest(method, "http://"+snapshotHost+target, body)
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(header); i += 2 {
		if header[i] == "Host" {
			r.Host = header[i+1]
			continue
		}
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result()
}

// shoot renders every page of docs/shared-webui-design.md §5 through the
// real handlers and returns them by file name; index.txt holds each one's
// status and content type, and the status of each static file.
func shoot(t *testing.T, hash string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	var index strings.Builder
	keep := func(name string, resp *http.Response) {
		t.Helper()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = body
		fmt.Fprintf(&index, "%s %d %s\n", name, resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	en := []string{"Accept-Language", "en"}
	de := []string{"Accept-Language", "de-DE,de;q=0.9"}

	plain := snapshotServer(t, nil)
	plain.st.Stand("mount", status.Notice{Kind: status.Mount, Folder: "/volume1/us3", Err: errors.New("gone")})
	h := plain.Handler()
	keep("library.html", call(t, h, "GET", "/", nil, en...))
	keep("library-de.html", call(t, h, "GET", "/", nil, de...))
	keep("library-done.html", call(t, h, "GET", "/?done=added&title=Sintel", nil, en...))
	keep("library-error.html", call(t, h, "POST", "/library/add", url.Values{"link": {"nzblnk:?t=Something&h=abc&p=secret"}}, en...))
	keep("rename.html", call(t, h, "GET", "/library/rename?path=Filme/Sintel.mkv", nil, en...))
	keep("remove.html", call(t, h, "GET", "/library/remove?path=Tears%20of%20Steel.mkv", nil, en...))
	keep("entry-gone.html", call(t, h, "GET", "/library/rename?path=Nothing.mkv", nil, en...))
	keep("status.html", call(t, h, "GET", "/status", nil, en...))
	keep("status-de.html", call(t, h, "GET", "/status", nil, de...))
	keep("settings.html", call(t, h, "GET", "/settings", nil, en...))
	keep("settings-de.html", call(t, h, "GET", "/settings", nil, de...))
	keep("settings-saved.html", call(t, h, "GET", "/settings?done=saved", nil, en...))
	keep("settings-error.html", call(t, h, "POST", "/settings/shares", url.Values{"webport": {"0"}}, en...))
	keep("not-found.txt", call(t, h, "GET", "/nothing", nil, en...))
	keep("misdirected.txt", call(t, h, "GET", "/", nil, "Accept-Language", "en", "Host", "rebind.example.com"))
	keep("static.html", call(t, h, "GET", "/static/", nil))
	keep("static-fonts.html", call(t, h, "GET", "/static/fonts/", nil))
	for _, p := range []string{"turbine.css", "turbine.js", "icon.svg", "fonts/Manrope-Variable.woff2", "fonts/OFL.txt", "icons-LICENSE.txt", "ui.css", "ui.js"} {
		// Status only: the content type of a static file comes from the
		// system's MIME table on Unix and differs between machines.
		resp := call(t, h, "GET", "/static/"+p, nil)
		resp.Body.Close()
		fmt.Fprintf(&index, "/static/%s %d\n", p, resp.StatusCode)
	}

	desk := snapshotServer(t, func(o *Options) {
		o.Quit = func() {}
		o.ShowTray = func(bool) {}
		o.System = &fakeSystem{state: SystemState{CanLinks: true, CanAutostart: true, Autostart: true,
			Note: "Links open with another program now."}}
	}).Handler()
	keep("library-desktop.html", call(t, desk, "GET", "/", nil, en...))
	keep("settings-desktop.html", call(t, desk, "GET", "/settings", nil, en...))
	keep("settings-desktop-de.html", call(t, desk, "GET", "/settings", nil, de...))
	keep("quit.html", call(t, desk, "POST", "/settings/desktop", url.Values{"action": {"quit"}}, en...))

	few := snapshotServer(t, func(o *Options) {
		o.Quit = func() {}
		o.ShowTray = func(bool) {}
		o.System = &fakeSystem{state: SystemState{}}
	}).Handler()
	keep("settings-desktop-partial.html", call(t, few, "GET", "/settings", nil, en...))

	prot := snapshotServer(t, func(o *Options) { o.Settings.Password = hash }).Handler()
	keep("login-redirect.html", call(t, prot, "GET", "/status", nil, en...))
	keep("login.html", call(t, prot, "GET", "/login?next=/status", nil, en...))
	keep("login-failed.html", call(t, prot, "POST", "/login", url.Values{"password": {"wrong"}, "next": {"/status"}}, en...))
	var session *http.Cookie
	for _, c := range call(t, prot, "POST", "/login", url.Values{"password": {snapshotPassword}, "next": {"/"}}).Cookies() {
		if c.Name == sessionCookie {
			session = c
		}
	}
	if session == nil {
		t.Fatal("logging in gave no session")
	}
	in := []string{"Accept-Language", "en", "Cookie", sessionCookie + "=" + session.Value}
	keep("library-protected.html", call(t, prot, "GET", "/", nil, in...))
	keep("settings-protected.html", call(t, prot, "GET", "/settings", nil, in...))

	out["index.txt"] = []byte(index.String())
	return out
}

// docs/shared-webui-design.md §5: the pages as they were before anything
// moved; every step keeps them byte for byte or names the difference.
func TestPagesMatchTheirSnapshots(t *testing.T) {
	hash, err := auth.Hash(snapshotPassword)
	if err != nil {
		t.Fatal(err)
	}
	got := shoot(t, hash)
	if again := shoot(t, hash); !maps.EqualFunc(got, again, bytes.Equal) {
		for name := range got {
			if d := firstDifference(got[name], again[name]); d != "" {
				t.Errorf("%s differs between two servers: %s", name, d)
			}
		}
		t.Fatal("the pages are not deterministic; a snapshot would differ from run to run")
	}
	dir := filepath.Join("testdata", "pages")
	if *update {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, b := range got {
			if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("no snapshots; write them once with -update: %v", err)
	}
	for _, f := range files {
		if _, ok := got[f.Name()]; !ok {
			t.Errorf("%s: a snapshot of a page that is no longer rendered", f.Name())
		}
	}
	for _, name := range slices.Sorted(maps.Keys(got)) {
		want, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if d := firstDifference(lf(want), lf(got[name])); d != "" {
			t.Errorf("%s differs from its snapshot: %s", name, d)
		}
	}
}

// lf undoes what a Windows checkout with core.autocrlf does to the
// snapshots and to the stylesheet the quit page inlines.
func lf(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }

// firstDifference names the first line that differs, or "" for none.
func firstDifference(want, got []byte) string {
	if bytes.Equal(want, got) {
		return ""
	}
	w, g := strings.Split(string(want), "\n"), strings.Split(string(got), "\n")
	for i := range max(len(w), len(g)) {
		var a, b string
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			b = g[i]
		}
		if a != b {
			return fmt.Sprintf("line %d\nwant %q\n got %q", i+1, a, b)
		}
	}
	return "they differ in their last line ending"
}
