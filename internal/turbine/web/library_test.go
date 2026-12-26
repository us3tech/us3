package web

import (
	"errors"
	"fmt"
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
	"github.com/us3tech/us3/internal/shared/token"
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

func TestAFormForARenamedEntryIsStale(t *testing.T) {
	f := newFixture(t, "Alpha")
	_, body := f.get("/library/remove?path=Alpha.mkv")
	stale := hiddenFields(t, body)
	_, body = f.get("/library/rename?path=Alpha.mkv")
	form := hiddenFields(t, body)
	form.Set("new", "Gamma")
	if code, _, _ := f.post("/library/rename", form); code != http.StatusSeeOther {
		t.Fatalf("rename: %d", code)
	}
	before := f.libraryFile()
	code, _, body := f.post("/library/remove", stale)
	if code != http.StatusConflict || !strings.Contains(body, `data-error="gone"`) {
		t.Errorf("%d, want 409 with the gone message", code)
	}
	if f.libraryFile() != before {
		t.Errorf("a stale form changed the library:\n%s", f.libraryFile())
	}
}

// Line and title name one entry, the path another: nothing changes.
func TestAFormMustNameTheEntryItChanges(t *testing.T) {
	f := newFixture(t, "Alpha", "Beta")
	before := f.libraryFile()
	for _, action := range []string{"/library/rename", "/library/remove"} {
		code, _, body := f.post(action, url.Values{"path": {"Alpha.mkv"}, "line": {"2"}, "title": {"Beta"}, "new": {"Gamma"}})
		if code != http.StatusConflict || !strings.Contains(body, `data-error="gone"`) {
			t.Errorf("POST %s: %d, want 409 with the gone message", action, code)
		}
	}
	if f.libraryFile() != before {
		t.Errorf("the library changed:\n%s", f.libraryFile())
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
	want := `<a class="btn btn-ink" href="/library/play.m3u?path=Filme%2fTears%20of%20Steel.mkv" data-play="Filme/Tears of Steel.mkv" aria-label="Play" title="Play">`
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

// A version 2 link is a folder entry under its title, like turbine open
// adds it.
func TestAFolderLinkIsAddedUnderItsTitle(t *testing.T) {
	f := newFixture(t)
	tok, err := token.NewV2(1_000_000, 128, 10)
	if err != nil {
		t.Fatal(err)
	}
	link := library.Link{Title: "Season 1", Token: tok}
	code, loc, _ := f.post("/library/add", url.Values{"link": {link.String()}})
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=added") || !strings.Contains(loc, "title=Season+1") {
		t.Fatalf("%d → %q, want 303 with done=added", code, loc)
	}
	if !strings.Contains(f.libraryFile(), link.String()) {
		t.Errorf("library file lacks the link:\n%s", f.libraryFile())
	}
	if _, body := f.get("/"); !strings.Contains(body, `href="/library/browse?path=Season%201"`) {
		t.Error("the library does not show the new entry as a folder")
	}
}

// archiveFiles is the version 2 entry the archive tests add; its names
// carry what HTML, a URL and a playlist line must each escape or drop.
func archiveFiles() map[string][]byte {
	return map[string][]byte{
		"film.mkv":                sourcetest.Data(300_000, 7),
		"film.nfo":                []byte("A film.\n"),
		"Subs/de.srt":             []byte("1\n00:00:01,000 --> 00:00:02,000\nHallo\n"),
		"Subs/en.srt":             []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"),
		"Tom & \"Jerry\" <b>.mkv": sourcetest.Data(20_000, 3),
	}
}

// newArchiveFixture serves the version 1 entry "Clip" and the version 2
// entry "Film" with archiveFiles and an empty folder "Extras".
func newArchiveFixture(t *testing.T) (*fixture, token.Token) {
	t.Helper()
	f := newFixture(t, "Clip")
	film := sourcetest.UploadV2(t, f.news, archiveFiles(), []string{"Extras"})
	lines := f.libraryFile() + library.Link{Title: "Film", Token: film}.String() + "\n"
	if err := os.WriteFile(f.opts.LibraryPath, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	f.s.sh.Refresh()
	return f, film
}

// Listing the library is answered from the tokens alone (Spec §13.8).
func TestLibraryShowsAV2EntryAsAFolder(t *testing.T) {
	f, film := newArchiveFixture(t)
	code, body := f.get("/")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if !strings.Contains(body, `<a class="name" href="/library/browse?path=Film">Film</a>`) {
		t.Errorf("Film is not a folder to open:\n%s", body)
	}
	if want := `<span class="size num">` + humanSize("en", film.StreamSize()) + `</span>`; !strings.Contains(body, want) {
		t.Errorf("Film lacks its stream size %s", want)
	}
	if strings.Contains(body, `data-play="Film"`) {
		t.Error("a folder has a play button")
	}
	for _, s := range []string{`href="/library/rename?path=Film"`, `href="/library/remove?path=Film"`, `data-copy-link="Film"`} {
		if !strings.Contains(body, s) {
			t.Errorf("the entry itself lacks %s", s)
		}
	}
	if !strings.Contains(body, `data-play="Clip.mkv"`) {
		t.Error("the version 1 entry lost its play button")
	}
	if strings.Contains(body, "film.mkv") {
		t.Error("the library lists what is inside the archive")
	}
	if n := len(f.news.Fetched()); n != 0 {
		t.Errorf("listing the library fetched %d articles, want none", n)
	}
}

func TestBrowseIntoAV2Entry(t *testing.T) {
	f, _ := newArchiveFixture(t)
	code, body := f.get("/library/browse?path=Film")
	if code != http.StatusOK {
		t.Fatalf("status %d:\n%s", code, body)
	}
	for _, s := range []string{
		`<span class="name">film.mkv</span>`,
		`<span class="name">film.nfo</span>`,
		`<a class="name" href="/library/browse?path=Film%2fSubs">Subs</a>`,
		`<a class="name" href="/library/browse?path=Film%2fExtras">Extras</a>`,
		`data-play="Film/film.mkv"`,
		`data-copy-dav="Film/film.nfo"`,
		`<a href="/">Library</a>`,
		`<span class="size num">300 kB</span>`,
	} {
		if !strings.Contains(body, s) {
			t.Errorf("the folder lacks %s", s)
		}
	}
	for _, s := range []string{`data-play="Film/film.nfo"`, "/library/rename", "/library/remove", "data-copy-link"} {
		if strings.Contains(body, s) {
			t.Errorf("the folder offers %s", s)
		}
	}
	// Names inside an archive are the uploader's text.
	if strings.Contains(body, "<b>") || !strings.Contains(body, "Tom &amp; &#34;Jerry&#34; &lt;b&gt;.mkv") {
		t.Errorf("a name from the archive is not escaped:\n%s", body)
	}

	code, body = f.get("/library/browse?path=" + url.QueryEscape("Film/Subs"))
	if code != http.StatusOK || !strings.Contains(body, `<span class="name">de.srt</span>`) || !strings.Contains(body, `<span class="name">en.srt</span>`) {
		t.Errorf("Film/Subs: %d\n%s", code, body)
	}
	if strings.Contains(body, "data-play=") {
		t.Error("a subtitle has a play button")
	}
	if !strings.Contains(body, `<a href="/library/browse?path=Film">Film</a>`) {
		t.Error("the way back to the entry is missing")
	}
	if code, body = f.get("/library/browse?path=Film%2fExtras"); code != http.StatusOK || !strings.Contains(body, "This folder is empty.") {
		t.Errorf("Film/Extras: %d, want the empty sentence", code)
	}
	for _, p := range []string{"Clip.mkv", "Nothing", "Film/film.mkv", "Film/Nothing", ""} {
		if code, _ := f.get("/library/browse?path=" + url.QueryEscape(p)); code != http.StatusNotFound {
			t.Errorf("browse %q: %d, want 404", p, code)
		}
	}
}

func TestNoRenameInsideAnArchive(t *testing.T) {
	f, _ := newArchiveFixture(t)
	if code, _ := f.get("/library/rename?path=" + url.QueryEscape("Film/film.mkv")); code != http.StatusNotFound {
		t.Errorf("rename page inside the archive: %d, want 404", code)
	}
	before := f.libraryFile()
	for _, action := range []string{"/library/rename", "/library/remove"} {
		code, _, body := f.post(action, url.Values{"path": {"Film/film.mkv"}, "line": {"2"}, "title": {"Film"}, "new": {"Other"}})
		if code != http.StatusNotFound || !strings.Contains(body, `data-error="gone"`) {
			t.Errorf("POST %s inside the archive: %d, want 404 with the gone message", action, code)
		}
	}
	if f.libraryFile() != before {
		t.Errorf("the library changed:\n%s", f.libraryFile())
	}
	// Moving an entry into a version 2 entry is refused as below a file.
	code, _, body := f.post("/library/rename", url.Values{"path": {"Clip.mkv"}, "line": {"1"}, "title": {"Clip"}, "new": {"Film/Clip"}})
	if code != http.StatusConflict || !strings.Contains(body, `data-error="taken"`) {
		t.Errorf("moving into the archive: %d, want 409 taken", code)
	}
	// The entry itself is renamed as any other.
	_, body = f.get("/library/rename?path=Film")
	form := hiddenFields(t, body)
	form.Set("new", "Films/Film")
	if code, loc, _ := f.post("/library/rename", form); code != http.StatusSeeOther || !strings.Contains(loc, "done=renamed") {
		t.Errorf("renaming the entry: %d → %q", code, loc)
	}
}

func TestUnreachableArchiveShowsASentence(t *testing.T) {
	f, film := newArchiveFixture(t)
	f.news.Remove(film.SegmentID(0, 0))
	code, body := f.get("/library/browse?path=Film")
	if code != http.StatusBadGateway || !strings.Contains(body, `data-error="unreachable"`) {
		t.Fatalf("%d, want 502 with the unreachable message:\n%s", code, body)
	}
	if !strings.Contains(body, html.EscapeString("The contents of this folder could not be fetched from the news server. Try again in a moment.")) {
		t.Error("the sentence is missing")
	}
	if strings.Contains(body, "This folder is empty.") {
		t.Error("an unreachable folder claims to be empty")
	}
	if _, body := f.get("/library/browse?path=Film", "Accept-Language", "de"); !strings.Contains(body, "Newsserver") {
		t.Error("the sentence has no German")
	}
	if code, body := f.get("/"); code != http.StatusOK || !strings.Contains(body, `href="/library/browse?path=Film"`) {
		t.Errorf("the library no longer lists Film: %d", code)
	}
	// The way back comes from the library, which needs no directory.
	code, body = f.get("/library/browse?path=" + url.QueryEscape("Film/Subs"))
	if code != http.StatusBadGateway {
		t.Errorf("Film/Subs: %d, want 502", code)
	}
	for _, want := range []string{`<a href="/">Library</a> / <a href="/library/browse?path=Film">Film</a>`, "<h1>Subs</h1>"} {
		if !strings.Contains(body, want) {
			t.Errorf("Film/Subs lacks %s:\n%s", want, body)
		}
	}
}

func TestMonogramIsStablePerName(t *testing.T) {
	i1, h1 := monogram("Tears of Steel")
	i2, h2 := monogram("Tears of Steel")
	if i1 != i2 || h1 != h2 {
		t.Errorf("two calls differ: %q/%d and %q/%d", i1, h1, i2, h2)
	}
	if i1 != "T" {
		t.Errorf("initial %q, want T", i1)
	}
	if i, _ := monogram("éclair"); i != "É" {
		t.Errorf("initial of éclair %q, want É", i)
	}
	if i, _ := monogram(""); i != "?" {
		t.Errorf("initial of nothing %q, want ?", i)
	}
	seen := map[int]bool{}
	for n := range 1000 {
		_, h := monogram(fmt.Sprintf("t%d", n))
		if h < 0 || h >= 8 {
			t.Fatalf("hue %d outside [0,8)", h)
		}
		seen[h] = true
	}
	if len(seen) != 8 {
		t.Errorf("only %d of the eight hues occur", len(seen))
	}
}

func TestTheLibrarySummarisesItsTitles(t *testing.T) {
	s := snapshotServer(t, nil)
	const sum = 1_843_200_000 + 700_000 + 365_000_000
	if _, got := s.tree("en"); got != "3 titles · "+humanSize("en", sum) {
		t.Errorf("summary %q", got)
	}
	if _, got := s.tree("de"); got != "3 Titel · "+humanSize("de", sum) {
		t.Errorf("German summary %q", got)
	}
	one := newFixture(t, "Film")
	if _, got := one.s.tree("en"); got != "1 title · "+humanSize("en", int64(len(one.data))) {
		t.Errorf("summary of one entry %q", got)
	}
	empty := newFixture(t)
	if _, got := empty.s.tree("en"); got != "" {
		t.Errorf("summary of an empty library %q, want none", got)
	}
}

func TestAFolderCountsItsEntries(t *testing.T) {
	nodes, _ := snapshotServer(t, nil).tree("en")
	for _, n := range nodes {
		if n.Name == "Filme" {
			if n.Count != 2 {
				t.Errorf("Filme counts %d, want 2", n.Count)
			}
			return
		}
	}
	t.Fatal("no folder Filme")
}

func TestTheLibraryPageHasItsNewParts(t *testing.T) {
	resp := call(t, snapshotServer(t, nil).Handler(), "GET", "/", nil, "Accept-Language", "en")
	b, _ := io.ReadAll(resp.Body)
	body := string(b)
	for _, want := range []string{
		`<h1>What would you like to watch?</h1>`,
		`<label for="title">File as</label>`,
		`<small>For VLC, IINA or Plex</small>`,
		`<small>To pass on</small>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	for _, name := range []string{"Mountain Hike", "Sintel", "Tears of Steel"} {
		initial, hue := monogram(name)
		if want := fmt.Sprintf(`class="tile hue-%d"[^>]*>%s</`, hue, initial); !regexp.MustCompile(want).MatchString(body) {
			t.Errorf("%s has no tile like %s", name, want)
		}
	}
	if !regexp.MustCompile(`<a class="btn btn-ink"[^>]*data-play="[^"]+"[^>]*>(<svg.*?</svg>)?Play</a>`).MatchString(body) {
		t.Error("no ink play button that says Play")
	}
	if !regexp.MustCompile(`<span[^>]*data-recognised[^>]*\shidden[^>]*>.*?Link recognised</span>`).MatchString(body) {
		t.Error("no hidden sign that the link is recognised")
	}
}
