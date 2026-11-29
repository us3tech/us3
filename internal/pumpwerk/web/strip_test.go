package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/shared/webui/auth"
)

func TestDurationsReadAsTheStripShowsThem(t *testing.T) {
	for _, c := range []struct {
		d    time.Duration
		want string
	}{
		{42 * time.Second, "42 s"},
		{4*time.Minute + 12*time.Second, "4 min 12 s"},
		{9*time.Minute + 59*time.Second, "9 min 59 s"},
		{10 * time.Minute, "10 min"},
		{98 * time.Minute, "1 h 38 min"},
		{2 * time.Hour, "2 h 0 min"},
	} {
		if got := span(c.d); got != c.want {
			t.Errorf("span(%v) = %q, want %q", c.d, got, c.want)
		}
	}
	if got := left("de", 252*time.Second); got != "noch 4 min 12 s" {
		t.Errorf("left de = %q", got)
	}
	if got := about("en", 0); got != "–" {
		t.Errorf("about(0) = %q, want –", got)
	}
}

func TestTheStripNamesItsState(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	if v := f.s.strip("en", "/"); v.State != "uploading" || v.Title != "Uploading · Tears of Steel (2012).mkv" {
		t.Errorf("%+v", v)
	}
	if err := f.d.Pause(); err != nil {
		t.Fatal(err)
	}
	if v := f.s.strip("en", "/"); v.State != "paused" || !v.Paused || v.File != "paused" ||
		v.Since != "Since 09:30" || v.Running != "paused since 09:30" {
		t.Errorf("%+v", v)
	}
	st := daemon.Status{Repost: &daemon.Repost{Name: "Sintel (2010).mkv", Posted: 3, Total: 40}}
	if v := stripOf("en", st, nil, nil, 0, time.UTC, "/"); v.State != "reposting" ||
		v.Title != "Reposting · Sintel (2010).mkv" || v.Line != "Article 3 of 40" {
		t.Errorf("%+v", v)
	}
}

func TestPauseWithoutScriptGoesBackWhereItCameFrom(t *testing.T) {
	f := newFixture(t, scene{})
	resp := call(t, f.h, "POST", "/pause", url.Values{"back": {"/settings"}}, en...)
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || loc != "/settings" {
		t.Fatalf("%d → %q", resp.StatusCode, loc)
	}
	if p, _ := f.d.Paused(); !p {
		t.Error("not paused")
	}
	resp = call(t, f.h, "POST", "/resume", url.Values{"back": {"https://evil.example/"}}, en...)
	if loc := resp.Header.Get("Location"); loc != "/" {
		t.Errorf("an outside target went to %q, want /", loc)
	}
	if p, _ := f.d.Paused(); p {
		t.Error("still paused")
	}
}

func TestAPauseThatCannotBeSavedSaysSoUnderTheStrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a read-only directory still takes files on Windows")
	}
	f := newFixture(t, scene{})
	state := filepath.Join(f.dir, "state")
	if err := os.Chmod(state, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(state, 0o700) })
	resp := call(t, f.h, "POST", "/pause", url.Values{"back": {"/source"}}, en...)
	loc := resp.Header.Get("Location")
	if loc != "/source?strip=unsaved" {
		t.Fatalf("went to %q", loc)
	}
	if p, _ := f.d.Paused(); !p {
		t.Error("the pause does not hold")
	}
	if b := body(t, call(t, f.h, "GET", loc, nil, en...)); !strings.Contains(b, `data-error="pause"`) {
		t.Error("no notice on the page")
	}
}

func TestAResumeThatCannotRemoveThePauseSaysSoUnderTheStrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a read-only directory still gives up files on Windows")
	}
	f := newFixture(t, scene{})
	if err := f.d.Pause(); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(f.dir, "state")
	if err := os.Chmod(state, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(state, 0o700) })
	resp := call(t, f.h, "POST", "/resume", url.Values{"back": {"/settings"}}, en...)
	loc := resp.Header.Get("Location")
	if loc != "/settings?strip=unremoved" {
		t.Fatalf("went to %q", loc)
	}
	if p, _ := f.d.Paused(); p {
		t.Error("still paused")
	}
	b := body(t, call(t, f.h, "GET", loc, nil, en...))
	if !strings.Contains(b, `data-error="resume"`) || !strings.Contains(b, "a restart would pause again.") {
		t.Error("no notice of the pause left behind")
	}
}

func TestEveryPageButLoginCarriesTheStrip(t *testing.T) {
	f := newFixture(t, scene{})
	for _, p := range []string{"/", "/source", "/settings"} {
		if b := body(t, call(t, f.h, "GET", p, nil, en...)); !strings.Contains(b, `id="strip"`) {
			t.Errorf("%s has no strip", p)
		}
	}
	if b := body(t, call(t, f.h, "GET", "/login", nil, en...)); strings.Contains(b, `id="strip"`) {
		t.Error("the login page has a strip")
	}
	for _, p := range []string{"/jobs/parts", "/source/files"} {
		if b := body(t, call(t, f.h, "GET", p, nil, en...)); strings.Contains(b, `id="strip"`) {
			t.Errorf("the fragment %s has a strip", p)
		}
	}
}

// The script fetches /strip; after the session expired, the login page in
// its place would swap nothing, and the page would never say so.
func TestTheStripFragmentRefusesWithoutASession(t *testing.T) {
	hash, err := auth.Hash("pw")
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, scene{conf: baseConf + "Web.Password = " + hash + "\n"})
	if resp := call(t, f.h, "GET", "/strip?from=/", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status %d, want 401", resp.StatusCode)
	}
}
