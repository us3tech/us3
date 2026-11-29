package web

import (
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/source/sourcetest"
	"github.com/us3tech/us3/internal/turbine/library"
)

// noRedirect lets a test see the 303 a form answers with.
var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (f *fixture) post(path string, form url.Values) (int, string, string) {
	f.t.Helper()
	resp, err := noRedirect.PostForm(f.srv.URL+path, form)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	io.Copy(&b, resp.Body)
	return resp.StatusCode, resp.Header.Get("Location"), b.String()
}

func (f *fixture) newLink(title string) library.Link {
	f.t.Helper()
	return library.Link{Title: title, Token: sourcetest.Upload(f.t, f.news, sourcetest.Data(200_000, 9), "mkv")}
}

func (f *fixture) libraryFile() string {
	data, _ := os.ReadFile(f.opts.LibraryPath)
	return string(data)
}

func TestAddingALinkPutsItIntoTheLibrary(t *testing.T) {
	f := newFixture(t)
	l := f.newLink("Tears of Steel")
	code, loc, _ := f.post("/library/add", url.Values{"link": {l.String()}, "title": {""}})
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=added") {
		t.Fatalf("%d → %q, want 303 with done=added", code, loc)
	}
	if !strings.Contains(f.libraryFile(), l.String()) {
		t.Errorf("library file lacks the link:\n%s", f.libraryFile())
	}
	_, body := f.get(loc)
	if !strings.Contains(body, "Tears of Steel") {
		t.Error("the page after adding does not show the title")
	}
}

func TestTheTitleCanBeChangedBeforeSaving(t *testing.T) {
	f := newFixture(t)
	l := f.newLink("tears.of.steel.2012.1080p")
	f.post("/library/add", url.Values{"link": {l.String()}, "title": {"Films/Tears of Steel"}})
	want := library.Link{Title: "Films/Tears of Steel", Token: l.Token}.String()
	if !strings.Contains(f.libraryFile(), want) {
		t.Errorf("library file:\n%s\nwant a line %s", f.libraryFile(), want)
	}
}

func TestAForeignLinkIsDeclinedAndStaysInTheField(t *testing.T) {
	f := newFixture(t)
	classic := "nzblnk:?t=Something&h=abc&p=secret"
	code, _, body := f.post("/library/add", url.Values{"link": {classic}})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422", code)
	}
	if !strings.Contains(body, `data-error="foreign"`) {
		t.Error("the page does not say it is not a US3 link")
	}
	if !strings.Contains(body, `value="nzblnk:?t=Something&amp;h=abc&amp;p=secret"`) {
		t.Error("the pasted link is gone from the field")
	}
	if f.libraryFile() != "" {
		t.Errorf("a foreign link reached the file:\n%s", f.libraryFile())
	}
}

func TestATakenTitleIsNumberedAndSaysSo(t *testing.T) {
	f := newFixture(t, "Film")
	_, loc, _ := f.post("/library/add", url.Values{"link": {f.newLink("Film").String()}})
	if !strings.Contains(loc, "done=numbered") || !strings.Contains(loc, "title=Film+%282%29") {
		t.Errorf("redirect %q, want done=numbered and the new title", loc)
	}
}

func TestTheSameLinkTwiceIsNotAddedTwice(t *testing.T) {
	f := newFixture(t, "Film")
	link := library.Link{Title: "Other name", Token: f.toks[0]}
	_, loc, _ := f.post("/library/add", url.Values{"link": {link.String()}})
	if !strings.Contains(loc, "done=already") || strings.Count(f.libraryFile(), "\n") != 1 {
		t.Errorf("redirect %q, file:\n%s", loc, f.libraryFile())
	}
}

// hiddenFields reads the form a page renders, so the test posts what a
// browser without script would post (review focus 3).
func hiddenFields(t *testing.T, body string) url.Values {
	t.Helper()
	v := url.Values{}
	for _, m := range regexp.MustCompile(`<input type="hidden" name="(\w+)" value="([^"]*)">`).FindAllStringSubmatch(body, -1) {
		v.Set(m[1], html.UnescapeString(m[2]))
	}
	if len(v) == 0 {
		t.Fatalf("no hidden fields in:\n%s", body)
	}
	return v
}

func TestLibraryFormsWorkWithoutJavaScript(t *testing.T) {
	f := newFixture(t, "Film", "Series/Sintel/S01E01")

	code, body := f.get("/library/rename?path=" + url.QueryEscape("Series/Sintel/S01E01.mkv"))
	if code != http.StatusOK {
		t.Fatalf("rename page: %d", code)
	}
	form := hiddenFields(t, body)
	form.Set("new", "Series/Sintel/S01E01 - 1:23:45")
	if code, loc, _ := f.post("/library/rename", form); code != http.StatusSeeOther || !strings.Contains(loc, "done=renamed") {
		t.Fatalf("rename: %d → %q", code, loc)
	}
	if !strings.Contains(f.libraryFile(), url.QueryEscape("Series/Sintel/S01E01 - 1:23:45")) {
		t.Errorf("file after rename:\n%s", f.libraryFile())
	}

	_, body = f.get("/library/remove?path=Film.mkv")
	if code, loc, _ := f.post("/library/remove", hiddenFields(t, body)); code != http.StatusSeeOther || !strings.Contains(loc, "done=removed") {
		t.Fatalf("remove: %d → %q", code, loc)
	}
	if strings.Contains(f.libraryFile(), "t=Film&") {
		t.Errorf("file after remove:\n%s", f.libraryFile())
	}
}

func TestAStalePageIsToldSo(t *testing.T) {
	f := newFixture(t, "Film")
	_, body := f.get("/library/remove?path=Film.mkv")
	form := hiddenFields(t, body)
	os.WriteFile(f.opts.LibraryPath, []byte("# edited by hand\n"+f.libraryFile()), 0o600)
	code, _, body := f.post("/library/remove", form)
	if code != http.StatusConflict || !strings.Contains(body, `data-error="gone"`) {
		t.Errorf("%d, want 409 with the gone message", code)
	}
}

func TestRenamingToATakenTitleKeepsTheForm(t *testing.T) {
	f := newFixture(t, "Alpha", "Beta")
	_, body := f.get("/library/rename?path=Alpha.mkv")
	form := hiddenFields(t, body)
	form.Set("new", "Beta")
	code, _, body := f.post("/library/rename", form)
	if code != http.StatusConflict || !strings.Contains(body, `data-error="taken"`) || !strings.Contains(body, `value="Beta"`) {
		t.Errorf("%d; want 409, the taken message and the typed title kept", code)
	}
}

func TestAnUnwritableLibraryKeepsTheLink(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder the user cannot write to")
	}
	f := newFixture(t)
	dir := filepath.Dir(f.opts.LibraryPath)
	os.Chmod(dir, 0o500)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	l := f.newLink("Film")
	code, _, body := f.post("/library/add", url.Values{"link": {l.String()}})
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, `data-error="unwritable"`) {
		t.Errorf("%d; want 422 with the unwritable message", code)
	}
	if !strings.Contains(body, "nzblnk:") {
		t.Error("the pasted link is gone from the field")
	}
}

// Review focus 1: the interface shows titles, never tokens.
func TestNoPageShowsATokenOfTheLibrary(t *testing.T) {
	f := newFixture(t, "Film", "Series/Sintel/S01E01")
	for _, path := range []string{
		"/", "/status", "/settings",
		"/library/rename?path=Film.mkv", "/library/remove?path=Film.mkv",
		"/library/rename?path=" + url.QueryEscape("Series/Sintel/S01E01.mkv"),
		"/library/rename?path=nothing.mkv",
	} {
		_, body := f.get(path)
		for _, tok := range f.toks {
			if strings.Contains(body, tok.String()) {
				t.Errorf("%s shows a token", path)
			}
		}
	}
	_, _, body := f.post("/library/rename", url.Values{"path": {"Film.mkv"}, "line": {"1"}, "title": {"Film"}, "new": {"Series/Sintel/S01E01"}})
	for _, tok := range f.toks {
		if strings.Contains(body, tok.String()) {
			t.Error("a refused rename shows a token")
		}
	}
}

func TestTheLibraryHintOffersTheLinks(t *testing.T) {
	f := newFixture(t)
	sys := &fakeSystem{state: SystemState{CanLinks: true}}
	f.opts.System = sys
	f.start()

	_, body := f.get("/")
	if !strings.Contains(body, `data-hint="links"`) {
		t.Fatal("no links hint although CanLinks && !Links")
	}
	if !strings.Contains(body, `action="/settings/desktop"`) || !strings.Contains(body, `value="links"`) {
		t.Error("the hint's form does not post action=links to /settings/desktop")
	}

	sys.state.Links = true
	f.start() // a fresh server so the 30s state cache does not hide the change
	_, body = f.get("/")
	if strings.Contains(body, `data-hint="links"`) {
		t.Error("the hint stayed after Links became true")
	}
}

func TestTheHintButtonClaimsTheLinks(t *testing.T) {
	f := newFixture(t)
	sys := &fakeSystem{state: SystemState{CanLinks: true}}
	f.opts.System = sys
	f.start()

	code, loc, _ := f.post("/settings/desktop", url.Values{"action": {"links"}})
	if code != http.StatusSeeOther || loc != "/?done=links" {
		t.Fatalf("%d → %q, want a redirect to /?done=links", code, loc)
	}
	if len(sys.calls) != 1 || sys.calls[0] != "links:true" {
		t.Errorf("calls %v, want only links:true", sys.calls)
	}
}

// The hint's button leaves the page; when the claim fails, the library page
// it lands on must say so.
func TestAFailedHintClaimIsShown(t *testing.T) {
	f := newFixture(t)
	sys := &fakeSystem{state: SystemState{CanLinks: true}, fail: map[string]error{"links": errors.New("boom")}}
	f.opts.System = sys
	f.start()

	code, loc, _ := f.post("/settings/desktop", url.Values{"action": {"links"}})
	if code != http.StatusSeeOther || loc != "/?error=links" {
		t.Fatalf("%d → %q, want a redirect to /?error=links", code, loc)
	}
	if _, body := f.get(loc); !strings.Contains(body, `data-error="links"`) {
		t.Error("the library page does not show the failed claim")
	}
}

func TestHumanSize(t *testing.T) {
	for _, tc := range []struct {
		lang string
		n    int64
		want string
	}{
		{"en", 999, "999 B"},
		{"en", 734_003_200, "734 MB"},
		{"en", 1_450_000_000, "1.45 GB"},
		{"de", 1_450_000_000, "1,45 GB"},
		{"de", 12_000_000_000, "12,0 GB"},
	} {
		if got := humanSize(tc.lang, tc.n); got != tc.want {
			t.Errorf("humanSize(%s, %d) = %q, want %q", tc.lang, tc.n, got, tc.want)
		}
	}
}

func TestEntriesCarryWhatTheScriptNeeds(t *testing.T) {
	f := newFixture(t, "Filme/Tears of Steel")
	_, body := f.get("/")
	if !strings.Contains(body, `data-path="Filme/Tears of Steel.mkv"`) {
		t.Errorf("the entry lacks its path:\n%s", body)
	}
	if !strings.Contains(body, `data-find="Filme/Tears of Steel"`) {
		t.Error("the entry lacks the text the filter matches")
	}
	for _, tok := range f.toks {
		if strings.Contains(body, tok.String()) {
			t.Error("the page carries a token; only POST /library/link may hand it out")
		}
	}
}

func TestTheStreamLinkIsOfferedOnlyWithWebDAV(t *testing.T) {
	f := newFixture(t, "Filme/Tears of Steel")
	_, body := f.get("/")
	if !strings.Contains(body, `data-copy-dav="Filme/Tears of Steel.mkv"`) {
		t.Error("no stream path although WebDAV is on")
	}
	f.opts.Settings.WebDAV = false
	f.start()
	_, body = f.get("/")
	if strings.Contains(body, "data-copy-dav") {
		t.Error("a stream path although WebDAV is off")
	}
	if !strings.Contains(body, `data-copy-link="Filme/Tears of Steel.mkv"`) {
		t.Error("the nzblnk item went with WebDAV")
	}
}

func TestIconButtonsKeepTheirNames(t *testing.T) {
	f := newFixture(t, "Film")
	_, body := f.get("/")
	for _, label := range []string{"Rename", "Remove", "Copy", "Filter"} {
		if !strings.Contains(body, `aria-label="`+label+`"`) {
			t.Errorf("nothing is labelled %q", label)
		}
	}
	_, body = f.get("/", "Accept-Language", "de")
	for _, label := range []string{"Umbenennen", "Entfernen", "Kopieren", "Filter"} {
		if !strings.Contains(body, `aria-label="`+label+`"`) {
			t.Errorf("nothing is labelled %q in German", label)
		}
	}
}

func TestTheScriptOnlyControlsAreHiddenInTheMarkup(t *testing.T) {
	f := newFixture(t, "Film")
	_, body := f.get("/")
	for _, sel := range []string{`data-filter`, `data-copymenu`} {
		if !regexp.MustCompile(`<[^>]*` + sel + `[^>]*\shidden[\s>]`).MatchString(body) {
			t.Errorf("%s is not hidden without script", sel)
		}
	}
}

func (f *fixture) postLink(path string, header ...string) (int, string) {
	f.t.Helper()
	req, _ := http.NewRequest("POST", f.srv.URL+"/library/link", strings.NewReader(url.Values{"path": {path}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusOK && !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		f.t.Errorf("content type %q, want text/plain", resp.Header.Get("Content-Type"))
	}
	return resp.StatusCode, string(b)
}

func TestTheLinkEndpointHandsOutTheLinkOfOneEntry(t *testing.T) {
	f := newFixture(t, "Filme/Tears of Steel")
	want := library.Link{Title: "Filme/Tears of Steel", Token: f.toks[0]}.String()
	if code, body := f.postLink("Filme/Tears of Steel.mkv"); code != http.StatusOK || body != want {
		t.Errorf("%d %q, want 200 %q", code, body, want)
	}
	if code, _ := f.postLink("Filme/Nothing.mkv"); code != http.StatusNotFound {
		t.Errorf("unknown path: %d, want 404", code)
	}
	if code, _ := f.postLink("Filme"); code != http.StatusNotFound {
		t.Errorf("a folder: %d, want 404", code)
	}
}

func TestTheLinkEndpointNeedsTheSessionAndSameOrigin(t *testing.T) {
	f := protectedFixture(t, "pw", "Film")
	if code, body := f.postLink("Film.mkv"); code == http.StatusOK || strings.Contains(body, "nzblnk:") {
		t.Errorf("without a session: %d %q", code, body)
	}
	c := f.login("pw")
	if c == nil {
		t.Fatal("no session")
	}
	if code, _ := f.postLink("Film.mkv", "Cookie", c.String()); code != http.StatusOK {
		t.Errorf("with a session: %d, want 200", code)
	}
	if code, body := f.postLink("Film.mkv", "Cookie", c.String(), "Sec-Fetch-Site", "cross-site"); code != http.StatusForbidden || strings.Contains(body, "nzblnk:") {
		t.Errorf("cross-site: %d, want 403", code)
	}
	g := newFixture(t, "Film")
	if code, _ := g.postLink("Film.mkv", "Origin", "http://evil.example"); code != http.StatusForbidden {
		t.Errorf("foreign origin without a password: %d, want 403", code)
	}
}

func TestThePlayButtonIsADownloadLinkToThePlaylist(t *testing.T) {
	f := newFixture(t, "Filme/Tears of Steel")
	_, body := f.get("/")
	want := `<a class="btn btn-ghost" href="/library/play.m3u?path=Filme%2fTears%20of%20Steel.mkv" data-play="Filme/Tears of Steel.mkv" aria-label="Play" title="Play">`
	if !strings.Contains(body, want) {
		t.Fatalf("no play link like\n%s\nin\n%s", want, body)
	}
	entry := body[strings.Index(body, `<li class="entry"`):]
	if strings.Index(entry, "data-play=") > strings.Index(entry, "data-copymenu") {
		t.Error("the play button is not the first of the entry's buttons")
	}
	if !strings.Contains(body, `data-play-failed="Playing failed"`) || !strings.Contains(body, `data-player`) {
		t.Error("the script lacks the failure word or the dialog")
	}
	if code, m3u := f.get("/library/play.m3u?path=Filme%2fTears%20of%20Steel.mkv"); code != http.StatusOK || !strings.HasPrefix(m3u, "#EXTM3U\n") {
		t.Errorf("the link in the markup: %d %q", code, m3u)
	}
	_, body = f.get("/", "Accept-Language", "de")
	if !strings.Contains(body, `aria-label="Abspielen"`) {
		t.Error("the play button has no German name")
	}
}

func TestThePlayButtonIsOfferedOnlyWithWebDAV(t *testing.T) {
	f := newFixture(t, "Film")
	f.opts.Settings.WebDAV = false
	f.start()
	_, body := f.get("/")
	if strings.Contains(body, "data-play=") || strings.Contains(body, "data-player") {
		t.Error("a play button or the dialog although WebDAV is off")
	}
}
