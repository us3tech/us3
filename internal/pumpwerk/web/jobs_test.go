package web

import (
	"bytes"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/nzb"
	"github.com/us3tech/us3/internal/shared/nzblnk"
	"github.com/us3tech/us3/internal/shared/token"
)

var en = []string{"Accept-Language", "en"}

// row is the <li> of job id on page.
func row(t *testing.T, page, id string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<li class="job" id="job-` + regexp.QuoteMeta(id) + `".*?</li>`).FindString(page)
	if m == "" {
		t.Fatalf("no row for %s", id)
	}
	return m
}

func TestTheJobsPageShowsEveryState(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	page := body(t, call(t, f.h, "GET", "/", nil, en...))
	if !strings.Contains(page, `action="/jobs/`+idTears+`/cancel"`) || !strings.Contains(page, "Tears of Steel (2012).mkv") {
		t.Error("the running job or its Cancel is missing")
	}
	if i, j := strings.Index(page, `id="job-`+idSpring+`"`), strings.Index(page, `id="job-`+idHero+`"`); i < 0 || j < i {
		t.Error("the queue is not in its order")
	}
	for id, want := range map[string][2]bool{ // retry, copy menu
		idCosmos: {true, false}, idAgent: {true, false}, idOld: {false, false},
		idBunny: {false, true}, idSintel: {false, true}, idDream: {false, true},
	} {
		r := row(t, page, id)
		if got := strings.Contains(r, "/retry"); got != want[0] {
			t.Errorf("%s: retry %v", id, got)
		}
		if got := strings.Contains(r, "data-copymenu"); got != want[1] {
			t.Errorf("%s: copy menu %v", id, got)
		}
	}
	for _, want := range []string{"Complete at the check on 2026-10-07 09:00.", "Not checked yet.", "Failed: AUTHINFO PASS: 502 Authentication Failed", "Stopped.", "Cannot be uploaded: no code for the extension ts"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
}

func TestCancelStopsTheRunningJob(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	resp := call(t, f.h, "POST", "/jobs/"+idTears+"/cancel", url.Values{})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("%d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	f.news.ReleasePosts()
	f.waitStatus(idTears, state.Stopped)
}

// A remove from a page that still lists the job as waiting must not stop
// it once it has started.
func TestRemoveDoesNotStopTheRunningJob(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	resp := call(t, f.h, "POST", "/jobs/"+idTears+"/remove", url.Values{})
	if loc := resp.Header.Get("Location"); loc != "/?job="+idTears+"&notice=waiting" {
		t.Errorf("removing the running job: %q", loc)
	}
	f.news.ReleasePosts()
	f.waitStatus(idTears, state.Done)
}

// A store that cannot be read is an error, not an empty queue.
func TestAnUnreadableStoreIsNotAnEmptyList(t *testing.T) {
	f := newFixture(t, busy(t))
	dir := filepath.Join(t.TempDir(), "state")
	st, err := state.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(dir)
	f.s.o.Store = st
	for _, path := range []string{"/", "/jobs/parts", "/aftercare", "/aftercare/all"} {
		resp := call(t, f.h, "GET", path, nil, en...)
		page := body(t, resp)
		if resp.StatusCode != http.StatusInternalServerError || strings.Contains(page, "The queue is empty.") {
			t.Errorf("%s: %d\n%s", path, resp.StatusCode, page)
		}
	}
}

func TestRemoveAndMoveWorkOnTheQueue(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	call(t, f.h, "POST", "/jobs/"+idHero+"/move", url.Values{"pos": {"0"}})
	if got := f.d.Queue(); !slices.Equal(got, []string{idHero, idSpring}) {
		t.Errorf("queue %v after moving hero up", got)
	}
	call(t, f.h, "POST", "/jobs/"+idSpring+"/remove", url.Values{})
	f.waitStatus(idSpring, state.Stopped)
	resp := call(t, f.h, "POST", "/jobs/"+idBunny+"/move", url.Values{"pos": {"0"}})
	if loc := resp.Header.Get("Location"); loc != "/?job="+idBunny+"&notice=waiting" {
		t.Errorf("moving a finished job: %q", loc)
	}
}

// docs/pumpwerk-ui-design.md §7: a notice at the row, not an error page.
func TestRetryOnARunningJobIsANoticeAtTheRow(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	resp := call(t, f.h, "POST", "/jobs/"+idTears+"/retry", url.Values{})
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther || loc != "/?job="+idTears+"&notice=queued" {
		t.Fatalf("%d to %q", resp.StatusCode, loc)
	}
	if r := body(t, call(t, f.h, "GET", loc, nil, en...)); !strings.Contains(r, "This job is already in the queue or running.") {
		t.Error("the notice is missing")
	}
	resp = call(t, f.h, "POST", "/jobs/"+idCosmos+"/retry", url.Values{"from": {"source"}})
	if loc := resp.Header.Get("Location"); loc != "/source" {
		t.Errorf("a retry from the source page goes back to %q", loc)
	}
}

func TestTheLinkAndTokenComeOnlyOnRequest(t *testing.T) {
	f := newFixture(t, busy(t))
	a, _ := f.store.Read(idBunny)
	page := body(t, call(t, f.h, "GET", "/", nil, en...))
	if strings.Contains(page, a.Token) || strings.Contains(page, "nzblnk:") || strings.Contains(page, "secret") {
		t.Fatal("a token, a link or the server password is in the page")
	}
	tok, _ := token.ParseToken(a.Token)
	link := body(t, call(t, f.h, "POST", "/jobs/"+idBunny+"/link", url.Values{"what": {"link"}}))
	if want := (nzblnk.Link{Title: "Big Buck Bunny (2008)", Token: tok}).String(); link != want {
		t.Errorf("link %q, want %q", link, want)
	}
	if got := body(t, call(t, f.h, "POST", "/jobs/"+idBunny+"/link", url.Values{"what": {"token"}})); got != a.Token {
		t.Errorf("token %q", got)
	}
	if resp := call(t, f.h, "POST", "/jobs/"+idCosmos+"/link", url.Values{"what": {"token"}}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a failed job's token: %d", resp.StatusCode)
	}
}

func TestTheNZBCarriesTheJobsGroupAndSender(t *testing.T) {
	f := newFixture(t, busy(t))
	a, _ := f.store.Read(idBunny)
	tok, _ := token.ParseToken(a.Token)
	resp := call(t, f.h, "GET", "/jobs/"+idBunny+"/nzb", nil)
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, `filename="Big Buck Bunny (2008).nzb"`) {
		t.Errorf("Content-Disposition %q", cd)
	}
	var want bytes.Buffer
	nzb.Write(&want, tok, nzb.Options{Group: "alt.binaries.test", Poster: "us3 <us3@example.invalid>", Name: tok.ArticleName(), WithPassword: true})
	if got := body(t, resp); got != want.String() {
		t.Errorf("nzb differs:\n%s", got)
	}
}

func TestTheAPIStillNeedsItsTokenAndNothingElse(t *testing.T) {
	f := newFixture(t, scene{conf: baseConf + "Web.Password = $argon2id$v=19$m=65536,t=3,p=4$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2U\n"})
	if resp := call(t, f.h, "GET", "/api/status", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without the token: %d", resp.StatusCode)
	}
	if resp := call(t, f.h, "GET", "/api/status", nil, "Authorization", "Bearer test-api-token", "Host", "rebind.example.com"); resp.StatusCode != http.StatusOK {
		t.Errorf("with the token, no session, any host: %d", resp.StatusCode)
	}
	if resp := call(t, f.h, "GET", "/metrics", nil, "Authorization", "Bearer test-api-token"); resp.StatusCode != http.StatusOK {
		t.Errorf("metrics: %d", resp.StatusCode)
	}
	if resp := call(t, f.h, "GET", "/", nil); resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
		t.Errorf("the page behind a password: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestAForeignNameIsRefusedWithoutAPassword(t *testing.T) {
	f := newFixture(t, scene{})
	if resp := call(t, f.h, "GET", "/", nil, "Host", "rebind.example.com"); resp.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("%d", resp.StatusCode)
	}
}

func TestWithoutAServerUserThePageSaysSo(t *testing.T) {
	f := newFixture(t, scene{conf: strings.ReplaceAll(strings.ReplaceAll(baseConf, "Server.User = poster\n", ""), "Server.Pass = secret\n", "")})
	if page := body(t, call(t, f.h, "GET", "/", nil, en...)); !strings.Contains(page, "No upload server set up yet.") || !strings.Contains(page, `href="/settings#server"`) {
		t.Error("no hint at the missing server")
	}
}

func secondServer() (*Server, config.Config) {
	cfg := config.Config{Second: config.SecondConfig{Check: true, Host: "news.second.example", GraceHours: 24}}
	return &Server{o: Options{Location: time.UTC}}, cfg
}

func TestTheSecondLinePerState(t *testing.T) {
	s, cfg := secondServer()
	since := at("2026-10-07T09:00:00Z")
	h := "news.second.example"
	for _, c := range []struct {
		name     string
		job      state.Job
		lang     string
		want     string
		wantsBad bool
	}{
		{"first check", state.Job{SecondState: state.SecondWaiting, SecondHost: h, SecondSince: since}, "en",
			"Waiting for " + h + "; first check at 09:15.", false},
		{"first check de", state.Job{SecondState: state.SecondWaiting, SecondHost: h, SecondSince: since}, "de",
			"Warte auf " + h + "; erste Prüfung um 09:15.", false},
		{"still waiting", state.Job{SecondState: state.SecondWaiting, SecondHost: h, SecondSince: since,
			SecondLastCheck: since.Add(15 * time.Minute), SecondTried: since.Add(15 * time.Minute), SecondMissing: 3}, "en",
			"Waiting for " + h + ": 3 articles not there yet; next check at 10:00.", false},
		{"confirmed", state.Job{SecondState: state.SecondOK, SecondHost: h, SecondSince: since, SecondConfirmed: since.Add(40 * time.Minute)}, "en",
			"Confirmed at " + h + " 40 min after the upload.", false},
		{"confirmed de", state.Job{SecondState: state.SecondOK, SecondHost: h, SecondSince: since, SecondConfirmed: since.Add(40 * time.Minute)}, "de",
			"Bestätigt bei " + h + " 40 min nach dem Upload.", false},
		{"confirmed days", state.Job{SecondState: state.SecondOK, SecondHost: h, SecondSince: since, SecondConfirmed: since.Add(75 * time.Hour)}, "en",
			"Confirmed at " + h + " 3 days after the upload.", false},
		{"confirmed days de", state.Job{SecondState: state.SecondOK, SecondHost: h, SecondSince: since, SecondConfirmed: since.Add(75 * time.Hour)}, "de",
			"Bestätigt bei " + h + " 3 Tage nach dem Upload.", false},
		{"problem", state.Job{SecondState: state.SecondProblem, SecondHost: h, SecondSince: since, SecondMissing: 2,
			SecondLastCheck: since.Add(24 * time.Hour)}, "en",
			"2 articles missing at " + h + " 24 h 0 min after the upload.", true},
		{"unchecked", state.Job{SecondState: state.SecondUnchecked, SecondHost: h, SecondError: "dial: refused"}, "en",
			"Not checked at " + h + ": dial: refused.", true},
		{"host falls back", state.Job{SecondState: state.SecondUnchecked, SecondError: "x"}, "en",
			"Not checked at " + h + ": x.", true},
		{"unchecked trailing period", state.Job{SecondState: state.SecondUnchecked, SecondHost: h, SecondError: "connection reset. "}, "en",
			"Not checked at " + h + ": connection reset.", true},
		{"waiting after a failed check", state.Job{SecondState: state.SecondWaiting, SecondHost: h, SecondSince: since,
			SecondTried: since.Add(15 * time.Minute), SecondError: "dial: refused."}, "en",
			"Waiting for " + h + ": the last check did not go through (dial: refused); next check at 10:00.", false},
		{"waiting after a failed check de", state.Job{SecondState: state.SecondWaiting, SecondHost: h, SecondSince: since,
			SecondLastCheck: since.Add(15 * time.Minute), SecondTried: since.Add(time.Hour), SecondMissing: 3, SecondError: "dial: refused"}, "de",
			"Warte auf " + h + ": die letzte Prüfung ging nicht durch (dial: refused); nächste Prüfung um 12:00.", false},
	} {
		got, bad := s.secondLine(c.lang, &c.job, cfg)
		if got != c.want || bad != c.wantsBad {
			t.Errorf("%s: %q bad=%v, want %q bad=%v", c.name, got, bad, c.want, c.wantsBad)
		}
	}
}

func TestTheSecondLineHidesWhileTheCheckIsOff(t *testing.T) {
	s, cfg := secondServer()
	j := &state.Job{SecondState: state.SecondOK, SecondSince: at("2026-10-07T09:00:00Z"), SecondConfirmed: at("2026-10-07T09:40:00Z")}
	cfg.Second.Check = false
	if got, bad := s.secondLine("en", j, cfg); got != "" || bad {
		t.Errorf("check off: %q %v", got, bad)
	}
	cfg.Second.Check = true
	if got, bad := s.secondLine("en", &state.Job{}, cfg); got != "" || bad {
		t.Errorf("no state: %q %v", got, bad)
	}
}

func TestAProblemLineIsMarked(t *testing.T) {
	f := newFixture(t, scene{conf: baseConf + "\nSecond.Check = yes\nSecond.Host = news.second.example\n", jobs: []*state.Job{
		{ID: idBunny, Source: "$DONE/a.mkv", Status: state.Done, Token: "x", SecondState: state.SecondProblem, SecondHost: "news.second.example",
			SecondMissing: 1, SecondSince: at("2026-10-07T09:00:00Z"), SecondLastCheck: at("2026-10-07T10:00:00Z"), Finished: at("2026-10-07T09:00:00Z")},
		{ID: idSintel, Source: "$DONE/b.mkv", Status: state.Done, Token: "x", SecondState: state.SecondOK, SecondHost: "news.second.example",
			SecondSince: at("2026-10-07T09:00:00Z"), SecondConfirmed: at("2026-10-07T09:20:00Z"), Finished: at("2026-10-07T09:00:00Z")},
	}})
	page := body(t, call(t, f.h, "GET", "/", nil, en...))
	if r := row(t, page, idBunny); !strings.Contains(r, `class="muted line" data-state="failed"`) {
		t.Errorf("the problem line is not marked: %s", r)
	}
	r := row(t, page, idSintel)
	if !strings.Contains(r, "Confirmed at news.second.example 20 min") || strings.Contains(r, `data-state="failed"`) {
		t.Errorf("the confirmed line: %s", r)
	}
}

// A version 2 job is a folder: its page says so, with the number of files
// and what was left out, and its link and NZB carry the folder's whole
// name, dots included, since the token has no extension (Spec §13.1).
func TestJobViewOfAV2Job(t *testing.T) {
	const id = "20261210-100000-f00001"
	tok, err := token.NewV2(2_600_000, 375, 10)
	if err != nil {
		t.Fatal(err)
	}
	job := &state.Job{ID: id, Source: "$DONE/Holiday.2026", Size: 2_500_000, Status: state.Done,
		Format: 2, Files: 3, Skipped: 1, Dir: true, Token: tok.String(), Group: "alt.binaries.test",
		From: "us3 <us3@example.invalid>", Created: at("2026-12-10T10:00:00Z"), Finished: at("2026-12-10T10:05:00Z")}
	f := newFixture(t, scene{jobs: []*state.Job{job}})

	if r := row(t, body(t, call(t, f.h, "GET", "/", nil, en...)), id); !strings.Contains(r, "2.5 MB · 3 files") {
		t.Errorf("the jobs page's row: %s", r)
	}
	page := text(body(t, call(t, f.h, "GET", "/aftercare/"+id, nil, en...)))
	for _, want := range []string{"Folder 3 files", "Size 2.5 MB", "One entry was left out: a symbolic link, a special file or a hidden name."} {
		if !strings.Contains(page, want) {
			t.Errorf("the job's page does not say %q: %s", want, page)
		}
	}
	if de := text(body(t, call(t, f.h, "GET", "/aftercare/"+id, nil, "Accept-Language", "de"))); !strings.Contains(de, "Ordner 3 Dateien") {
		t.Errorf("the German page: %s", de)
	}

	link := body(t, call(t, f.h, "POST", "/jobs/"+id+"/link", url.Values{"what": {"link"}}))
	parsed, err := nzblnk.ParseLink(link)
	if err != nil {
		t.Fatalf("%q: %v", link, err)
	}
	if parsed.Title != "Holiday.2026" || parsed.Path() != "Holiday.2026" {
		t.Errorf("title %q, path %q, want the folder's name without an extension", parsed.Title, parsed.Path())
	}
	resp := call(t, f.h, "GET", "/jobs/"+id+"/nzb", nil)
	if cd := resp.Header.Get("Content-Disposition"); cd != "attachment; filename=Holiday.2026.nzb" {
		t.Errorf("Content-Disposition %q", cd)
	}
}

// A single file uploaded as version 2 loses its extension in the title,
// as a version 1 upload does; a version 1 job's page names no folder.
func TestASingleFileAsV2IsTitledWithoutItsExtension(t *testing.T) {
	const id = "20261210-100000-f00002"
	tok, err := token.NewV2(1_100_000, 375, 10)
	if err != nil {
		t.Fatal(err)
	}
	job := &state.Job{ID: id, Source: "$DONE/clip.2026.mkv", Size: 1_000_000, Status: state.Done,
		Format: 2, Files: 1, Token: tok.String(), Created: at("2026-12-10T10:00:00Z"), Finished: at("2026-12-10T10:05:00Z")}
	f := newFixture(t, scene{jobs: []*state.Job{job}})
	link := body(t, call(t, f.h, "POST", "/jobs/"+id+"/link", url.Values{"what": {"link"}}))
	if parsed, err := nzblnk.ParseLink(link); err != nil || parsed.Title != "clip.2026" {
		t.Errorf("%q: %v, want the title clip.2026", link, err)
	}
	g := newFixture(t, careScene(t))
	if page := text(body(t, call(t, g.h, "GET", "/aftercare/"+idRepost, nil, en...))); strings.Contains(page, "Folder") || strings.Contains(page, "left out") {
		t.Errorf("a version 1 job's page names a folder: %s", page)
	}
}
