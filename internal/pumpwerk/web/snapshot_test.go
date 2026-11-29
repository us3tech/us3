package web

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/webui/auth"
)

// update rewrites the snapshots instead of comparing against them:
//
//	go test ./internal/pumpwerk/web/ -run TestPagesMatchTheirSnapshots -update
//
// A rewrite is for a difference that is meant and named, never to make an
// unexplained one go away (docs/shared-webui-design.md §5).
var update = flag.Bool("update", false, "rewrite the page snapshots in testdata/pages")

// normalize replaces the fixture's directory, a fresh t.TempDir() in
// every run, with $DIR, and the news server's port in the settings' port
// field with $PORT.
func normalize(f *fixture, b []byte) []byte {
	b = bytes.ReplaceAll(b, []byte(f.dir), []byte("$DIR"))
	return bytes.ReplaceAll(b, []byte(`value="`+f.port+`"`), []byte(`value="$PORT"`))
}

// snapshotPassword protects the fixture of the login pages; its hash is
// made once per test, as argon2id takes its time.
const snapshotPassword = "pw"

// shoot renders the pages through the real handlers and returns them by
// file name; index.txt holds each one's status and content type. hash is
// snapshotPassword's.
func shoot(t *testing.T, hash string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	var index strings.Builder
	keep := func(f *fixture, name string, resp *http.Response) {
		t.Helper()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = normalize(f, b)
		fmt.Fprintf(&index, "%s %d %s\n", name, resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	de := []string{"Accept-Language", "de-DE,de;q=0.9"}

	b := newFixture(t, busy(t))
	b.running(3)
	b.settled(7)
	keep(b, "jobs.html", call(t, b.h, "GET", "/", nil, en...))
	keep(b, "jobs-de.html", call(t, b.h, "GET", "/", nil, de...))
	keep(b, "jobs-notice.html", call(t, b.h, "GET", "/?job="+idCosmos+"&notice=queued", nil, en...))
	keep(b, "jobs-gone.html", call(t, b.h, "GET", "/?job=x&notice=gone", nil, en...))
	keep(b, "parts.html", call(t, b.h, "GET", "/jobs/parts", nil, en...))
	keep(b, "source.html", call(t, b.h, "GET", "/source", nil, en...))
	keep(b, "source-de.html", call(t, b.h, "GET", "/source", nil, de...))
	keep(b, "source-notice.html", call(t, b.h, "GET", "/source?file="+url.QueryEscape("Spring (2019).mkv")+"&notice=taken", nil, en...))
	keep(b, "files.html", call(t, b.h, "GET", "/source/files", nil, en...))
	keep(b, "strip.html", call(t, b.h, "GET", "/strip?from=/", nil, en...))
	keep(b, "strip-de.html", call(t, b.h, "GET", "/strip?from=/", nil, de...))
	if err := b.d.Pause(); err != nil {
		t.Fatal(err)
	}
	keep(b, "strip-paused.html", call(t, b.h, "GET", "/strip?from=/", nil, en...))
	keep(b, "strip-paused-de.html", call(t, b.h, "GET", "/strip?from=/", nil, de...))
	if err := b.d.Continue(); err != nil {
		t.Fatal(err)
	}
	keep(b, "not-found.txt", call(t, b.h, "GET", "/nothing", nil, en...))
	keep(b, "misdirected.txt", call(t, b.h, "GET", "/", nil, "Accept-Language", "en", "Host", "rebind.example.com"))
	keep(b, "settings.html", call(t, b.h, "GET", "/settings", nil, en...))
	keep(b, "settings-de.html", call(t, b.h, "GET", "/settings", nil, de...))
	keep(b, "settings-saved.html", call(t, b.h, "GET", "/settings?done=saved", nil, en...))
	keep(b, "settings-error.html", call(t, b.h, "POST", "/settings/server", with(b.serverForm(), "port", "0"), en...))
	b.news.RejectAuth(481, "Authentication failed")
	keep(b, "settings-answer.html", call(t, b.h, "POST", "/settings/server", with(b.serverForm(), "action", "test"), en...))
	b.news.RejectAuth(0, "")

	keep(b, "aftercare.html", call(t, b.h, "GET", "/aftercare", nil, en...))
	keep(b, "aftercare-de.html", call(t, b.h, "GET", "/aftercare", nil, de...))
	keep(b, "aftercare-all.html", call(t, b.h, "GET", "/aftercare/all", nil, en...))
	keep(b, "aftercare-upload.html", call(t, b.h, "GET", "/aftercare/"+idSintel, nil, en...))
	keep(b, "aftercare-upload-de.html", call(t, b.h, "GET", "/aftercare/"+idSintel, nil, de...))
	keep(b, "aftercare-notice.html", call(t, b.h, "GET", "/aftercare/"+idSintel+"?notice=busy", nil, en...))

	emptyConf := strings.ReplaceAll(strings.ReplaceAll(baseConf, "Server.User = poster\n", ""), "Server.Pass = secret\n", "")
	empty := newFixture(t, scene{conf: emptyConf, quit: true})
	keep(empty, "jobs-empty.html", call(t, empty.h, "GET", "/", nil, en...))
	keep(empty, "strip-ready.html", call(t, empty.h, "GET", "/strip?from=/", nil, en...))
	keep(empty, "strip-ready-de.html", call(t, empty.h, "GET", "/strip?from=/", nil, de...))
	keep(empty, "settings-desktop.html", call(t, empty.h, "GET", "/settings", nil, en...))
	start := newFixture(t, scene{conf: emptyConf, quit: true, start: true})
	keep(start, "settings-autostart.html", call(t, start.h, "GET", "/settings", nil, en...))
	keep(empty, "quit.html", call(t, empty.h, "POST", "/settings/desktop", url.Values{"action": {"quit"}}, en...))

	t.Setenv("US3_ACCESS", "reader:topsecret")
	t.Setenv("PMPWRK_TOKEN", "token-from-the-environment")
	locked := newFixture(t, scene{conf: strings.NewReplacer(
		"Server.User = poster\nServer.Pass = secret\n", "Server.Access = ${US3_ACCESS}\n",
		"Api.Token = test-api-token", "Api.Token = ${PMPWRK_TOKEN}").Replace(baseConf)})
	keep(locked, "settings-locked.html", call(t, locked.h, "GET", "/settings", nil, en...))

	prot := newFixture(t, scene{conf: baseConf + "Web.Password = " + hash + "\n"})
	keep(prot, "login-redirect.html", call(t, prot.h, "GET", "/settings", nil, en...))
	keep(prot, "login.html", call(t, prot.h, "GET", "/login?next=/settings", nil, en...))
	keep(prot, "login-failed.html", call(t, prot.h, "POST", "/login", url.Values{"password": {"wrong"}, "next": {"/settings"}}, en...))
	var session *http.Cookie
	for _, c := range call(t, prot.h, "POST", "/login", url.Values{"password": {snapshotPassword}, "next": {"/settings"}}).Cookies() {
		if c.Name == "pmpwrk_session" {
			session = c
		}
	}
	if session == nil {
		t.Fatal("logging in gave no session")
	}
	keep(prot, "settings-protected.html", call(t, prot.h, "GET", "/settings", nil, "Accept-Language", "en", "Cookie", "pmpwrk_session="+session.Value))

	auto := newFixture(t, scene{conf: strings.Replace(baseConf, "Watch.Mode          = manual", "Watch.Mode          = auto", 1)})
	auto.settled(0)
	keep(auto, "source-auto.html", call(t, auto.h, "GET", "/source", nil, en...))
	none := newFixture(t, scene{conf: strings.Replace(baseConf, "InDir    = ${MainDir}/in\n", "InDir    =\n", 1)})
	keep(none, "source-none.html", call(t, none.h, "GET", "/source", nil, en...))

	out["index.txt"] = []byte(index.String())
	return out
}

// docs/shared-webui-design.md §5: every change keeps the pages byte for
// byte or names the difference.
func TestPagesMatchTheirSnapshots(t *testing.T) {
	hash, err := auth.Hash(snapshotPassword)
	if err != nil {
		t.Fatal(err)
	}
	got := shoot(t, hash)
	if again := shoot(t, hash); !maps.EqualFunc(got, again, bytes.Equal) {
		for name := range got {
			if d := firstDifference(got[name], again[name]); d != "" {
				t.Errorf("%s differs between two fixtures: %s", name, d)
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
// snapshots.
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
