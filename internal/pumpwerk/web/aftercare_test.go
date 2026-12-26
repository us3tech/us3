package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
)

// The aftercare scene: finished uploads of every colour, none running.
const (
	idRepost  = "20260928-080200-a00001" // red: source there, automatic repost off
	idRescue  = "20260912-174000-a00002" // red: source gone, PAR2 suffices
	idFresh   = "20261006-211400-a00003" // yellow: not checked yet
	idFine    = "20261001-100000-a00004" // green
	idSeen    = "20260901-100000-a00005" // grey: red, acknowledged
	idLost    = "20260801-100000-a00006" // red: beyond repair
	idBroken  = "20261002-100000-a00007" // failed: no colour
	careCheck = "2026-10-05T03:00:00Z"
)

func careScene(t *testing.T) scene {
	done := func(id, name, finished string) *state.Job {
		return &state.Job{ID: id, Source: "$DONE/" + name, Size: 4_400_000_000, Status: state.Done,
			Token: mustToken(t, 4_400_000_000), Group: "alt.binaries.test", From: "us3 <us3@example.invalid>",
			Created: at(finished), Finished: at(finished), NSeg: 40_000, NPar2: 400}
	}
	missing := func(a *state.Job, seg int, repairable string) *state.Job {
		a.LastCheck, a.SegmentsMissing, a.Repairable = at(careCheck), seg, repairable
		a.LostSegments = state.Ranges{{From: 250, To: 250 + uint64(seg) - 1}}
		a.CushionLost, a.CushionLeft, a.FindingsKnown = seg, 640, true
		return a
	}
	repost := missing(done(idRepost, "Sintel (2010).mkv", "2026-09-28T08:02:00Z"), 7, "source")
	rescue := missing(done(idRescue, "Elephants Dream (2006).mkv", "2026-09-12T17:40:00Z"), 3, "par2")
	fresh := done(idFresh, "Big Buck Bunny (2008).mkv", "2026-10-06T21:14:00Z")
	fine := done(idFine, "Cosmos Laundromat (2015).mkv", "2026-10-01T10:00:00Z")
	fine.LastCheck, fine.Repairable, fine.CushionLeft, fine.FindingsKnown = at(careCheck), "source", 640, true
	seen := missing(done(idSeen, "Spring (2019).mkv", "2026-09-01T10:00:00Z"), 2, "source")
	seen.AckAt, seen.AckOf = at(careCheck), daemon.Fingerprint(seen)
	lost := missing(done(idLost, "Agent 327 (2017).mkv", "2026-08-01T10:00:00Z"), 900, "none")
	lost.CushionLost, lost.CushionLeft = 900, 640
	broken := &state.Job{ID: idBroken, Source: "$IN/Hero (2018).mkv", Size: 1000, Status: state.Failed,
		Error: "boom", Created: at("2026-10-02T10:00:00Z"), Finished: at("2026-10-02T10:00:00Z")}
	return scene{jobs: []*state.Job{repost, rescue, fresh, fine, seen, lost, broken}}
}

// listed is the ids of the aftercare rows on page, in their order.
func listed(page string) []string {
	var ids []string
	for _, m := range regexp.MustCompile(`<li class="job" id="care-([^"]+)"`).FindAllStringSubmatch(page, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

func TestTheAftercareListShowsRedThenYellow(t *testing.T) {
	f := newFixture(t, careScene(t))
	page := body(t, call(t, f.h, "GET", "/aftercare", nil, en...))
	want := []string{idRepost, idRescue, idLost, idFresh}
	if got := listed(page); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("rows %v, want %v", got, want)
	}
	if !strings.Contains(page, `href="/aftercare/`+idRepost+`"`) {
		t.Error("a name does not link to its page")
	}
	for _, s := range []string{
		"Missing at 127.0.0.1 — segments: 7, PAR2 parts: 0. The source is there, but automatic repost is off.",
		"Not checked yet.", "2026-10-05 03:00", `data-colour="red"`, `data-colour="yellow"`, "Needs you", "Being handled",
	} {
		if !strings.Contains(page, s) {
			t.Errorf("the list does not say %q", s)
		}
	}
	if !strings.Contains(page, `<a href="/aftercare" aria-current="page">Aftercare</a>`) {
		t.Error("the tab is not there or not current")
	}
	if !strings.Contains(page, `href="/aftercare/all"`) {
		t.Error("no link to show all")
	}
}

func TestGreenIsOnlyACount(t *testing.T) {
	f := newFixture(t, careScene(t))
	page := body(t, call(t, f.h, "GET", "/aftercare", nil, en...))
	if !strings.Contains(page, "1 complete · 1 being handled · 3 need you · 1 acknowledged") {
		t.Error("the top line is not there")
	}
	for _, id := range []string{idFine, idSeen, idBroken} {
		if strings.Contains(page, `id="care-`+id+`"`) {
			t.Errorf("%s is listed", id)
		}
	}
	de := body(t, call(t, f.h, "GET", "/aftercare", nil, "Accept-Language", "de"))
	if !strings.Contains(de, "1 vollständig · 1 in Arbeit · 3 brauchen dich · 1 zur Kenntnis genommen") || !strings.Contains(de, ">Nachsorge</a>") {
		t.Error("the German top line or tab is not there")
	}
}

func TestShowAllListsEveryUpload(t *testing.T) {
	f := newFixture(t, careScene(t))
	page := body(t, call(t, f.h, "GET", "/aftercare/all", nil, en...))
	want := []string{idFresh, idFine, idRepost, idRescue, idSeen, idLost} // newest first
	if got := listed(page); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("rows %v, want %v", got, want)
	}
	for _, s := range []string{`data-colour="green">Complete`, `data-colour="grey">Acknowledged`, `data-colour="red">Needs you`, `data-colour="yellow">Being handled`} {
		if !strings.Contains(page, s) {
			t.Errorf("the page does not show %q", s)
		}
	}
}

// text is the text of the page with the tags taken out, for sentences
// that span an element.
func text(page string) string {
	return strings.Join(strings.Fields(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(page, " ")), " ")
}

func TestTheUploadPageShowsWhyAndTheCushion(t *testing.T) {
	f := newFixture(t, careScene(t))
	page := body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, en...))
	plain := text(page)
	for _, s := range []string{
		"Sintel (2010).mkv", "Needs you",
		"Missing at 127.0.0.1 — segments: 7, PAR2 parts: 0. The source is there, but automatic repost is off.",
		"Uploaded 2026-09-28 08:02", "4.4 GB · 40,400 articles", "There, unchanged.", "Last check 2026-10-05 03:00",
		"7 blocks missing — PAR2 covers up to 640", "Upload server · 127.0.0.1", "7 articles missing.",
	} {
		if !strings.Contains(plain, s) {
			t.Errorf("the page does not say %q", s)
		}
	}
	if !strings.Contains(page, `data-copy-job="`+idRepost+`" data-what="token"`) || !strings.Contains(page, `href="/jobs/`+idRepost+`/nzb"`) {
		t.Error("the copy menu is missing")
	}
	a, _ := f.store.Read(idRepost)
	if strings.Contains(page, a.Token) {
		t.Error("the token is written into the page")
	}
	if !strings.Contains(page, `style="width: 1%"`) || strings.Contains(page, "No longer repairable.") {
		t.Error("the cushion meter is wrong")
	}

	lost := body(t, call(t, f.h, "GET", "/aftercare/"+idLost, nil, en...))
	if !strings.Contains(lost, "No longer repairable.") || !strings.Contains(lost, `style="width: 100%"`) || !strings.Contains(lost, `class="meter" data-colour="red"`) {
		t.Error("a cushion overrun is not red and full")
	}
	if !strings.Contains(text(lost), "Gone or changed.") {
		t.Error("the source is not said to be gone")
	}

	fresh := text(body(t, call(t, f.h, "GET", "/aftercare/"+idFresh, nil, en...)))
	if !strings.Contains(fresh, "Last check Not checked yet.") || strings.Contains(fresh, "blocks missing") {
		t.Errorf("an unchecked upload: %s", fresh)
	}

	de := text(body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, "Accept-Language", "de")))
	for _, s := range []string{"7 Blöcke fehlen — PAR2 deckt bis zu 640 ab", "Wo etwas fehlt", "Fehlendes nachposten", "Jetzt prüfen", "Zur Kenntnis genommen", "4,4 GB · 40.400 Artikel"} {
		if !strings.Contains(de, s) {
			t.Errorf("the German page does not say %q", s)
		}
	}

	if resp := call(t, f.h, "GET", "/aftercare/"+idBroken, nil, en...); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a failed job's page: %d", resp.StatusCode)
	}
	if resp := call(t, f.h, "GET", "/aftercare/nothing", nil, en...); resp.StatusCode != http.StatusNotFound {
		t.Errorf("an unknown job's page: %d", resp.StatusCode)
	}
}

func TestACushionWithoutPAR2SaysSo(t *testing.T) {
	sc := careScene(t)
	sc.jobs[0].NPar2, sc.jobs[0].CushionLeft = 0, 0
	f := newFixture(t, sc)
	page := body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, en...))
	if !strings.Contains(page, "No PAR2 was posted.") || strings.Contains(page, "blocks missing") {
		t.Error("an upload without PAR2 shows a cushion")
	}
}

// buttons is which of the repair forms the page has.
func buttons(page, id string) []string {
	var got []string
	for _, b := range []string{"repost", "rescue", "check", "ack"} {
		if strings.Contains(page, `action="/aftercare/`+id+`/`+b+`"`) {
			got = append(got, b)
		}
	}
	return got
}

// docs/pumpwerk-aftercare-design.md §3: only the buttons that apply.
func TestOnlyTheButtonsThatApply(t *testing.T) {
	f := newFixture(t, careScene(t))
	for _, c := range []struct {
		id   string
		want string
	}{
		{idRepost, "repost check ack"}, // source there, something missing, red
		{idRescue, "rescue check ack"}, // source gone, PAR2 suffices
		{idFresh, "check"},             // not checked yet
		{idFine, "check"},              // complete
		{idSeen, "repost check"},       // acknowledged: grey, not red
		{idLost, "check ack"},          // beyond repair
	} {
		page := body(t, call(t, f.h, "GET", "/aftercare/"+c.id, nil, en...))
		if got := strings.Join(buttons(page, c.id), " "); got != c.want {
			t.Errorf("%s: buttons %q, want %q", c.id, got, c.want)
		}
		rescueNote := strings.Contains(page, "fetches practically the whole upload from Usenet")
		if rescueNote != (c.id == idRescue) {
			t.Errorf("%s: the rescue's sentence %v", c.id, rescueNote)
		}
	}

	auto := newFixture(t, scene{conf: baseConf + "Aftercare.AutoRepost = yes\n", jobs: careScene(t).jobs})
	if got := strings.Join(buttons(body(t, call(t, auto.h, "GET", "/aftercare/"+idRepost, nil, en...)), idRepost), " "); got != "repost check" {
		t.Errorf("yellow, pmpwrk reposts: buttons %q", got)
	}

	fake := &fakeCare{busy: daemon.BusyReposting}
	f.s.care = fake
	page := body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, en...))
	if got := strings.Join(buttons(page, idRepost), " "); got != "ack" || !strings.Contains(page, "Reposting …") {
		t.Errorf("while reposting: buttons %q", got)
	}
	if !strings.Contains(page, "data-busy") {
		t.Error("a page rendered while an action runs carries no busy marker")
	}
	part := body(t, call(t, f.h, "GET", "/aftercare/"+idRepost+"/part", nil, en...))
	if !strings.Contains(part, "data-busy") || !strings.Contains(part, "Reposting …") || strings.Contains(part, "<html") {
		t.Errorf("the part while reposting: %q", part)
	}
	fake.busy = daemon.BusyAcknowledging
	page = body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, en...))
	if got := strings.Join(buttons(page, idRepost), " "); got != "" || !strings.Contains(page, "Acknowledging …") || !strings.Contains(page, "data-busy") {
		t.Errorf("while acknowledging: buttons %q, status or busy marker missing", got)
	}
	fake.busy = ""
	page = body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, en...))
	if strings.Contains(page, "data-busy") || strings.Contains(page, "care-live") {
		t.Error("an idle page carries the busy marker")
	}
	part = body(t, call(t, f.h, "GET", "/aftercare/"+idRepost+"/part", nil, en...))
	if !strings.Contains(part, `id="care-live" data-part>`) || strings.Contains(part, "data-busy") {
		t.Errorf("the part after the action must replace the busy one and carry no marker: %q", part[:min(len(part), 200)])
	}
	for _, path := range []string{"/aftercare/nothing/part", "/aftercare/" + idBroken + "/part"} {
		if resp := call(t, f.h, "GET", path, nil, en...); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, resp.StatusCode)
		}
	}

	if err := f.d.Pause(); err != nil {
		t.Fatal(err)
	}
	due, _ := f.store.Read(idRepost)
	due.RepostDue, due.RepostBy = true, state.RepostByHand
	if err := f.store.Write(due); err != nil {
		t.Fatal(err)
	}
	if page := body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, en...)); !strings.Contains(page, "Deferred while paused.") {
		t.Error("a deferred repost is not said")
	}
}

type fakeCare struct {
	mu    sync.Mutex
	calls []string
	err   error
	busy  string
}

func (c *fakeCare) record(what, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, what+" "+id)
	return c.err
}

func (c *fakeCare) CheckNow(id string) error    { return c.record("check", id) }
func (c *fakeCare) RepostNow(id string) error   { return c.record("repost", id) }
func (c *fakeCare) RescueNow(id string) error   { return c.record("rescue", id) }
func (c *fakeCare) Acknowledge(id string) error { return c.record("ack", id) }
func (c *fakeCare) Busy(string) string          { return c.busy }

func TestTheButtonsCallTheService(t *testing.T) {
	f := newFixture(t, careScene(t))
	fake := &fakeCare{}
	f.s.care = fake
	for _, c := range []struct {
		action string
		err    error
		notice string
		says   string
	}{
		{"check", nil, "checking", "Checking …"},
		{"repost", nil, "reposting", "Reposting …"},
		{"rescue", nil, "rescuing", "Rescuing from PAR2 …"},
		{"ack", nil, "acknowledged", "Acknowledged; the upload stays grey until its finding changes."},
		{"check", daemon.ErrBusy, "busy", "An action for this upload is already running."},
		{"repost", daemon.ErrUploading, "uploading", "An upload is running; try again when it has finished."},
		{"repost", daemon.ErrNoSource, "nosource", "The source is gone or has changed, so the missing articles cannot be reposted from it."},
		{"rescue", daemon.ErrSourceThere, "sourcethere", "The source is there; repost the missing articles from it instead of a rescue from PAR2."},
		{"rescue", daemon.ErrBeyondPAR2, "beyond", "PAR2 can no longer repair the upload."},
		{"repost", daemon.ErrNothingMissing, "nothing", "The last check found nothing missing."},
		{"ack", daemon.ErrNotRed, "notred", "Only an upload that needs attention can be acknowledged."},
		{"repost", errors.New("something else"), "failed", "This could not be changed. Reload the page and try again."},
	} {
		fake.calls, fake.err = nil, c.err
		resp := call(t, f.h, "POST", "/aftercare/"+idRepost+"/"+c.action, url.Values{})
		loc := resp.Header.Get("Location")
		if resp.StatusCode != http.StatusSeeOther || loc != "/aftercare/"+idRepost+"?notice="+c.notice {
			t.Errorf("%s (%v): %d to %q", c.action, c.err, resp.StatusCode, loc)
			continue
		}
		if len(fake.calls) != 1 || fake.calls[0] != c.action+" "+idRepost {
			t.Errorf("%s: the service got %v", c.action, fake.calls)
		}
		if page := body(t, call(t, f.h, "GET", loc, nil, en...)); !strings.Contains(page, c.says) {
			t.Errorf("%s: the page does not say %q", c.notice, c.says)
		}
	}

	fake.calls, fake.err = nil, nil
	if err := f.d.Pause(); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"repost", "rescue"} {
		if loc := call(t, f.h, "POST", "/aftercare/"+idRepost+"/"+action, url.Values{}).Header.Get("Location"); loc != "/aftercare/"+idRepost+"?notice=deferred" {
			t.Errorf("%s while paused: %q", action, loc)
		}
	}
	if page := body(t, call(t, f.h, "GET", "/aftercare/"+idRepost+"?notice=deferred", nil, en...)); !strings.Contains(page, "Deferred while paused.") {
		t.Error("the deferral is not said")
	}
	if err := f.d.Continue(); err != nil {
		t.Fatal(err)
	}

	resp := call(t, f.h, "POST", "/aftercare/nothing/check", url.Values{})
	if loc := resp.Header.Get("Location"); loc != "/aftercare?notice=gone" {
		t.Errorf("a gone job: %q", loc)
	}
	if page := body(t, call(t, f.h, "GET", "/aftercare?notice=gone", nil, en...)); !strings.Contains(page, "This job no longer exists.") {
		t.Error("the gone notice is not said")
	}
}

func TestTheCapRefusalNamesTheCap(t *testing.T) {
	sc := careScene(t)
	sc.conf = baseConf + "Aftercare.MaxReposts = 2\n"
	sc.jobs[0].Reposts = 2
	f := newFixture(t, sc)
	resp := call(t, f.h, "POST", "/aftercare/"+idRepost+"/repost", url.Values{})
	loc := resp.Header.Get("Location")
	if loc != "/aftercare/"+idRepost+"?notice=cap" {
		t.Fatalf("at the cap: %q", loc)
	}
	if page := body(t, call(t, f.h, "GET", loc, nil, "Accept-Language", "de")); !strings.Contains(page, "Die Grenze ist erreicht: 2 von 2 Nachposten gemacht.") {
		t.Error("the cap is not said in the page's language")
	}
}

// An upload at the cap can be refused for other reasons; only the cap's own
// error names the cap.
func TestOnlyTheCapErrorIsTheCap(t *testing.T) {
	sc := careScene(t)
	sc.conf = baseConf + "Aftercare.MaxReposts = 2\n"
	sc.jobs[0].Reposts = 2
	f := newFixture(t, sc)
	if got := f.s.refusal(errors.New("the state directory is gone")); got != "failed" {
		t.Errorf("another refusal at the cap: %q", got)
	}
}

func TestAcknowledgedTurnsTheUploadGrey(t *testing.T) {
	f := newFixture(t, careScene(t))
	call(t, f.h, "POST", "/aftercare/"+idLost+"/ack", url.Values{})
	for i := 0; ; i++ {
		if a, _ := f.store.Read(idLost); a.AckOf != "" {
			break
		}
		if i == 500 {
			t.Fatal("the acknowledgement was not written")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if page := body(t, call(t, f.h, "GET", "/aftercare", nil, en...)); strings.Contains(page, `id="care-`+idLost+`"`) {
		t.Error("an acknowledged upload is still listed")
	}
}

func TestTheStripHasAFixedWidth(t *testing.T) {
	cells := stripCells(40_000, state.Ranges{{From: 0, To: 0}, {From: 250, To: 260}, {From: 20_000, To: 20_499}, {From: 39_999, To: 39_999}})
	if len(cells) != 160 {
		t.Fatalf("%d cells", len(cells))
	}
	var missing []int
	for i, m := range cells {
		if m {
			missing = append(missing, i)
		}
	}
	// 250 articles a cell: 250–260 in cell 1, 20 000–20 499 in cells 80 and 81.
	if want := []int{0, 1, 80, 81, 159}; fmt.Sprint(missing) != fmt.Sprint(want) {
		t.Errorf("missing cells %v, want %v", missing, want)
	}
	if got := stripCells(7, state.Ranges{{From: 3, To: 3}}); len(got) != 7 || !got[3] || got[2] || got[4] {
		t.Errorf("a short upload: %v", got)
	}
	if got := stripCells(1000, state.Ranges{{From: 990, To: 5000}}); len(got) != 160 || !got[159] || got[157] {
		t.Errorf("a range past the end: %v", got)
	}
	if got := stripCells(0, nil); len(got) != 0 {
		t.Errorf("no segments: %v", got)
	}
}

func TestTheSecondStripOnlyWithTheCheck(t *testing.T) {
	sc := careScene(t)
	sc.jobs[0].SecondState, sc.jobs[0].SecondHost = state.SecondProblem, "news.second.example"
	sc.jobs[0].SecondLastCheck, sc.jobs[0].SecondMissing = at(careCheck), 4
	// One segment and three PAR2 parts: the strip shows segments, so its
	// count names the one.
	sc.jobs[0].SecondLostSegments = state.Ranges{{From: 39_000, To: 39_000}}
	sc.jobs[0].SecondLostPAR2 = state.Ranges{{From: 0, To: 2}}
	sc.jobs[0].SecondFindingsKnown = true
	off := newFixture(t, sc)
	if page := text(body(t, call(t, off.h, "GET", "/aftercare/"+idRepost, nil, en...))); strings.Contains(page, "Second provider") {
		t.Error("a second strip while the check is off")
	}
	sc.conf = baseConf + "Second.Check = yes\nSecond.Host = news.second.example\n"
	on := newFixture(t, sc)
	page := body(t, call(t, on.h, "GET", "/aftercare/"+idRepost, nil, en...))
	if !strings.Contains(text(page), "Second provider · news.second.example One article missing.") {
		t.Errorf("no second strip: %s", text(page))
	}
	if n := strings.Count(page, `class="cells"`); n != 2 {
		t.Errorf("%d strips", n)
	}
}

// sceneOf is the care scene cut down to the named uploads.
func sceneOf(t *testing.T, ids ...string) scene {
	var sc scene
	for _, a := range careScene(t).jobs {
		for _, id := range ids {
			if a.ID == id {
				sc.jobs = append(sc.jobs, a)
			}
		}
	}
	return sc
}

func TestTheStripCountsRedUploads(t *testing.T) {
	for _, c := range []struct {
		name string
		ids  []string
		want string // "" leaves the link out
	}{
		{"none", []string{idFine, idFresh, idSeen}, ""},
		{"one", []string{idRepost, idFine}, "1 upload needs you"},
		{"three", []string{idRepost, idRescue, idLost, idFine}, "3 uploads need you"},
	} {
		f := newFixture(t, sceneOf(t, c.ids...))
		for _, path := range []string{"/", "/aftercare", "/strip"} {
			page := body(t, call(t, f.h, "GET", path, nil, en...))
			link := `<a href="/aftercare">` + c.want + `</a>`
			if got := strings.Contains(page, link); got != (c.want != "") {
				t.Errorf("%s: %s on %s: link present = %v", c.name, path, c.want, got)
			}
			// The element stays, hidden and empty, so the strip's refresh
			// takes a stale link away (docs/pumpwerk-aftercare-design.md §9 item 17).
			empty := strings.Contains(page, `<p class="strip-care" id="strip-care" data-strip-part hidden></p>`)
			if empty != (c.want == "") || !strings.Contains(page, `id="strip-care" data-strip-part`) {
				t.Errorf("%s: %s: the link's element is not there, or hidden = %v", c.name, path, empty)
			}
		}
	}
	f := newFixture(t, careScene(t))
	if de := body(t, call(t, f.h, "GET", "/", nil, "Accept-Language", "de")); !strings.Contains(de, `<a href="/aftercare">3 Uploads brauchen dich</a>`) {
		t.Error("the German strip does not count")
	}
}

func TestAFinishedNameLinksToItsAftercare(t *testing.T) {
	f := newFixture(t, careScene(t))
	for _, path := range []string{"/", "/jobs/parts"} {
		page := body(t, call(t, f.h, "GET", path, nil, en...))
		if !strings.Contains(page, `<a class="name" href="/aftercare/`+idFine+`">Cosmos Laundromat (2015).mkv</a>`) {
			t.Errorf("%s: a finished upload's name does not link to its page", path)
		}
		if strings.Contains(page, `href="/aftercare/`+idBroken+`"`) {
			t.Errorf("%s: a failed job links to an aftercare page", path)
		}
	}
}

// A job checked by the previous version has a LastCheck and counts, but no
// ranges and no cushion; its page must not show them as complete
// (docs/pumpwerk-aftercare-design.md §9 item 19).
func TestFindingsOfAnEarlierVersionWaitForTheNextCheck(t *testing.T) {
	sc := careScene(t)
	old := sc.jobs[0]
	old.LostSegments, old.CushionLost, old.CushionLeft, old.FindingsKnown = nil, 0, 0, false
	old.SecondState, old.SecondHost = state.SecondProblem, "news.second.example"
	old.SecondLastCheck, old.SecondMissing = at(careCheck), 4
	sc.conf = baseConf + "Second.Check = yes\nSecond.Host = news.second.example\n"
	f := newFixture(t, sc)
	page := body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, en...))
	plain := text(page)
	for _, s := range []string{
		"Upload server · 127.0.0.1 Shown after the next check.",
		"Second provider · news.second.example Shown after the next check.",
		"PAR2 cushion Shown after the next check.",
	} {
		if !strings.Contains(plain, s) {
			t.Errorf("the page does not say %q: %s", s, plain)
		}
	}
	for _, s := range []string{"articles missing", "blocks missing"} {
		if strings.Contains(plain, s) {
			t.Errorf("the page says %q for findings it does not have", s)
		}
	}
	if strings.Contains(page, `class="cells"`) || strings.Contains(page, `class="meter"`) {
		t.Error("a strip or the meter is drawn for findings it does not have")
	}
	de := text(body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, "Accept-Language", "de")))
	if !strings.Contains(de, "Wird nach der nächsten Prüfung angezeigt.") {
		t.Errorf("the German page: %s", de)
	}
}

func TestTheCushionCountsOneBlockInTheSingular(t *testing.T) {
	sc := careScene(t)
	sc.jobs[0].CushionLost = 1
	f := newFixture(t, sc)
	if en := text(body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, en...))); !strings.Contains(en, "1 block missing — PAR2 covers up to 640") {
		t.Errorf("the English page: %s", en)
	}
	de := text(body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, "Accept-Language", "de")))
	if !strings.Contains(de, "1 Block fehlt — PAR2 deckt bis zu 640 ab") {
		t.Errorf("the German page: %s", de)
	}
}

// The strip shows segments only; lost PAR2 parts are in the cushion line, so
// the strip's count must not name them over an all-green strip.
func TestTheUploadStripCountsSegmentsOnly(t *testing.T) {
	sc := careScene(t)
	a := sc.jobs[0]
	a.SegmentsMissing, a.PAR2Missing, a.LostSegments = 0, 3, nil
	a.LostPAR2 = state.Ranges{{From: 0, To: 2}}
	f := newFixture(t, sc)
	plain := text(body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, en...)))
	if !strings.Contains(plain, "Upload server · 127.0.0.1 Nothing missing.") || strings.Contains(plain, "3 articles missing") {
		t.Errorf("the upload strip: %s", plain)
	}
}

// A thin directory is nothing missing yet, but the page says so in one line
// and offers the repost, also with the source gone: a copy needs neither
// the source nor PAR2 (Spec §13.7).
func TestAThinDirectoryShowsALineAndTheRepost(t *testing.T) {
	sc := careScene(t)
	for _, a := range sc.jobs {
		if a.ID == idFine {
			a.Format, a.Files, a.DirThin, a.Repairable = 2, 3, 2, "par2"
		}
	}
	f := newFixture(t, sc)
	page := body(t, call(t, f.h, "GET", "/aftercare/"+idFine, nil, en...))
	if !strings.Contains(text(page), "2 directory segments are down to one copy.") {
		t.Error("the page does not say the directory is thin")
	}
	if got := strings.Join(buttons(page, idFine), " "); got != "repost check" {
		t.Errorf("buttons %q, want \"repost check\"", got)
	}
	de := text(body(t, call(t, f.h, "GET", "/aftercare/"+idFine, nil, "Accept-Language", "de")))
	if !strings.Contains(de, "2 Verzeichnissegmente sind nur noch einmal vorhanden.") {
		t.Error("the German page does not say the directory is thin")
	}
	if other := text(body(t, call(t, f.h, "GET", "/aftercare/"+idRepost, nil, en...))); strings.Contains(other, "down to one copy") {
		t.Error("an upload with both copies speaks of one")
	}
}
