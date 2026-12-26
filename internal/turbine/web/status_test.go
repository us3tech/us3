package web

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/turbine/pool"
	"github.com/us3tech/us3/internal/turbine/status"
)

func TestStatusShowsNumbersWithoutJavaScript(t *testing.T) {
	f := newFixture(t, "Film")
	f.s.st.Count(12_500_000)
	f.s.st.Sample()
	f.s.st.Add(status.Notice{Kind: status.Gap, Title: "Tears of Steel", Percent: 37})
	_, body := f.get("/status")
	for _, want := range []string{
		`id="rate"`, "Peak 12.5 MB/s", // the last minute's peak; which second holds it depends on the sampler's tick
		`id="conn"`, "/ 4",
		`id="total"`, "0.01", // GB since the start
		"Tears of Steel", "37",
		f.srv.Listener.Addr().String() + "/dav/",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("status page lacks %q", want)
		}
	}
}

var barRE = regexp.MustCompile(`<i( class="now")? style="height: (\d+)%"></i>`)

func TestThePageDrawsSixtyBars(t *testing.T) {
	f := newFixture(t)
	_, body := f.get("/status")
	start := strings.Index(body, `id="bars"`)
	if start < 0 {
		t.Fatal("the page has no #bars")
	}
	end := strings.Index(body[start:], "</div>")
	bars := barRE.FindAllStringSubmatch(body[start:start+end], -1)
	if len(bars) != 60 {
		t.Fatalf("%d bars, want 60", len(bars))
	}
	for i, b := range bars {
		if now := b[1] != ""; now != (i == len(bars)-1) {
			t.Errorf("bar %d: class now %v", i, now)
		}
	}
}

func TestBarsFollowTheCurveScale(t *testing.T) {
	// CurveScale is 1.15 × 2e6 = 2.3e6.
	if v := newTiles("en", []int64{0, 1e6, 2e6}, pool.Stats{}, 0); !reflect.DeepEqual(v.Bars, []int{0, 43, 87}) {
		t.Errorf("bars %v, want [0 43 87]", v.Bars)
	}
	idle := newTiles("en", make([]int64, 60), pool.Stats{}, 0)
	for i, h := range idle.Bars {
		if h != 0 {
			t.Fatalf("idle bar %d is %d%%", i, h)
		}
	}
	f := newFixture(t)
	if got, want := len(f.s.tiles("en").Bars), len(f.s.st.Throughput()); got != want {
		t.Errorf("%d bars for %d samples", got, want)
	}
}

func TestPeakAndMeanOfTheLastMinute(t *testing.T) {
	tp := make([]int64, 60)
	for i := range tp {
		tp[i] = 2e6
	}
	tp[17] = 6e6
	for _, c := range []struct{ lang, peak, mean string }{{"en", "6.0", "2.1"}, {"de", "6,0", "2,1"}} {
		v := newTiles(c.lang, tp, pool.Stats{}, 0)
		if v.Peak != c.peak || v.Mean != c.mean {
			t.Errorf("%s: peak %q mean %q, want %q %q", c.lang, v.Peak, v.Mean, c.peak, c.mean)
		}
	}
}

func TestSegmentsUpToSixteenConnections(t *testing.T) {
	v := newTiles("en", make([]int64, 60), pool.Stats{Size: 8, Busy: 6}, 0)
	if want := []bool{true, true, true, true, true, true, false, false}; !reflect.DeepEqual(v.Segments, want) {
		t.Errorf("segments %v, want %v", v.Segments, want)
	}
	if v := newTiles("en", make([]int64, 60), pool.Stats{Size: 50, Busy: 3}, 0); v.Segments != nil {
		t.Errorf("50 connections as segments: %v", v.Segments)
	}
	f := newFixture(t)
	f.opts.Access.Connections = 50
	f.opts.FileAccess = f.opts.Access
	f.start()
	_, body := f.get("/status")
	if !strings.Contains(body, `<div class="meter" id="meter" role="img" aria-label="0 of 50 connections in use">`) {
		t.Error("50 connections are not shown as one bar")
	}
	f = newFixture(t)
	_, body = f.get("/status")
	if !strings.Contains(body, `<div class="segments" id="meter" role="img" aria-label="0 of 4 connections in use"><span></span><span></span><span></span><span></span></div>`) {
		t.Error("4 connections are not shown as segments")
	}
}

func TestNoticesCarryATag(t *testing.T) {
	for _, c := range []struct {
		kind         status.Kind
		want, en, de string
	}{
		{status.Gap, "gap", "Gap", "Lücke"},
		{status.GiveUp, "giveup", "Incomplete", "Unvollständig"},
		{status.NewsServer, "server", "Server", "Server"},
		{status.Mount, "mount", "Folder", "Ordner"},
	} {
		if kind, tag := noticeKind("en", c.kind); kind != c.want || tag != c.en {
			t.Errorf("%v: %q %q, want %q %q", c.kind, kind, tag, c.want, c.en)
		}
		if _, tag := noticeKind("de", c.kind); tag != c.de {
			t.Errorf("%v in German: %q, want %q", c.kind, tag, c.de)
		}
	}
	f := newFixture(t)
	f.s.st.Add(status.Notice{Kind: status.Gap, Title: "Tears of Steel", Percent: 37})
	_, body := f.get("/status")
	if !strings.Contains(body, `<li class="card" data-kind="gap"><span class="tag">Gap</span>`) {
		t.Errorf("the gap notice carries no tag:\n%s", body)
	}
}

func TestTheMountWarningOffersTheFolderSetting(t *testing.T) {
	link := `<a class="btn btn-outline" href="/settings#mount">Change folder</a>`
	f := newFixture(t)
	f.s.st.Stand("mount", status.Notice{Kind: status.Mount, Folder: "/volume1/us3", Err: errors.New("gone")})
	if _, body := f.get("/status"); !strings.Contains(standingOf(t, body), link) {
		t.Error("the mount warning offers no way to the folder setting")
	}
	f = newFixture(t)
	f.s.st.Stand("news", status.Notice{Kind: status.NewsServer, Err: errors.New("refused")})
	if _, body := f.get("/status"); strings.Contains(body, link) {
		t.Error("the news server warning offers the folder setting")
	}
}

// standingOf is the content of #standing.
func standingOf(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `<div id="standing">`)
	end := strings.Index(body, `<div class="tiles"`)
	if start < 0 || end < start {
		t.Fatalf("no #standing before the tiles:\n%s", body)
	}
	return body[start:end]
}

func TestTheHeadlineSaysWhetherAllIsWell(t *testing.T) {
	f := newFixture(t)
	if _, body := f.get("/status"); !strings.Contains(standingOf(t, body), "<h1>Running smoothly.</h1>") {
		t.Error("a calm page does not say so")
	}
	evs, cancel := openEvents(t, f)
	defer cancel()
	defer evs.close()
	if e := evs.nextN(2)[1]; !strings.Contains(e.data, `<template data-for="standing"><h1>Running smoothly.</h1>`) {
		t.Errorf("the calm notices fragment: %q", e.data)
	}
	f.s.st.Stand("mount", status.Notice{Kind: status.Mount, Folder: "/volume1/us3", Err: errors.New("gone")})
	seen := false
	for range 3 {
		if e := evs.next(); e.name == "notices" {
			if !strings.Contains(e.data, `<template data-for="standing"><h1>Status</h1>`) {
				t.Errorf("the warning's notices fragment: %q", e.data)
			}
			seen = true
			break
		}
	}
	if !seen {
		t.Error("no notices event followed the warning")
	}
	if _, body := f.get("/status"); !strings.Contains(standingOf(t, body), "<h1>Status</h1>") {
		t.Error("the headline stays calm beside a warning")
	}
}

func TestStandingNoticesAreToldInPlainWords(t *testing.T) {
	f := newFixture(t)
	f.s.st.Stand("mount", status.Notice{Kind: status.Mount, Folder: "/volume1/us3", Err: errors.New("gone")})
	_, body := f.get("/status")
	if !strings.Contains(body, "/volume1/us3") || !strings.Contains(body, `data-standing="mount"`) {
		t.Error("the mount notice is missing")
	}
	if strings.Contains(body, "gone") {
		t.Error("a raw error reached the page")
	}
}

// A server that repeats the password in its refusal must not show it on the
// status page either.
func TestANewsServerNoticeHidesThePassword(t *testing.T) {
	f := newFixture(t)
	f.opts.Access.User, f.opts.Access.Pass = "viewer", "stored-secret"
	f.opts.FileAccess = f.opts.Access
	f.start()
	f.s.st.Stand("news", status.Notice{Kind: status.NewsServer, Err: &nntp.Error{Op: "AUTHINFO PASS", Code: 400, Line: "stored-secret is not welcome"}})
	_, body := f.get("/status")
	if !strings.Contains(body, "is not welcome") {
		t.Fatalf("the server's line is not quoted:\n%s", body)
	}
	if strings.Contains(body, "stored-secret") {
		t.Error("the status page shows the password")
	}
}

type event struct{ name, data string }

// events reads SSE blocks off one response, one bufio.Scanner for its whole
// life. Review finding 3: a fresh Scanner per read throws away whatever the
// previous one had already buffered past the blocks it returned — a notice
// arriving in the same Read as a tile could be lost, flaking the test that
// looks for it.
type events struct {
	t    *testing.T
	resp *http.Response
	sc   *bufio.Scanner
}

func openEvents(t *testing.T, f *fixture) (*events, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", f.srv.URL+"/status/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type %q", ct)
	}
	return &events{t: t, resp: resp, sc: bufio.NewScanner(resp.Body)}, cancel
}

func (e *events) close() { e.resp.Body.Close() }

// next reads one SSE block, failing the test cleanly — not with an
// out-of-range panic — if the stream ends first.
func (e *events) next() event {
	e.t.Helper()
	var cur event
	for e.sc.Scan() {
		line := e.sc.Text()
		switch {
		case line == "":
			return cur
		case strings.HasPrefix(line, "event: "):
			cur.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			cur.data += strings.TrimPrefix(line, "data: ") + "\n"
		}
	}
	e.t.Fatalf("the event stream ended before another event arrived (err=%v)", e.sc.Err())
	panic("unreachable")
}

func (e *events) nextN(n int) []event {
	e.t.Helper()
	out := make([]event, n)
	for i := range out {
		out[i] = e.next()
	}
	return out
}

func TestEventsCarryTilesAndNotices(t *testing.T) {
	f := newFixture(t)
	evs, cancel := openEvents(t, f)
	defer cancel()
	defer evs.close()

	first := evs.nextN(2)
	if first[0].name != "tiles" || first[1].name != "notices" {
		t.Fatalf("first events %q, %q; want tiles, notices", first[0].name, first[1].name)
	}
	f.s.st.Add(status.Notice{Kind: status.GiveUp, Title: "Tears of Steel", Percent: 81})
	start := time.Now()
	// One event at a time: waiting for a fixed batch of three would block
	// until three whole events arrived, and with a one-second tile tick that
	// alone takes about two seconds — checking the elapsed time only
	// afterwards would always see the tick's delay, no matter how fast the
	// notice itself went out.
	for range 3 {
		e := evs.next()
		if e.name == "notices" && strings.Contains(e.data, "Tears of Steel") {
			if time.Since(start) > 900*time.Millisecond {
				t.Error("a notice waited for the tick")
			}
			return
		}
	}
	t.Error("the new notice never arrived")
}

// Review finding 4: a lone \r in a title — reachable via the form or a
// link's t= parameter, since html/template does not escape it — must not
// break the SSE framing; EventSource treats \r as a line end too.
func TestANoticeWithACarriageReturnStaysValidSSE(t *testing.T) {
	f := newFixture(t)
	evs, cancel := openEvents(t, f)
	defer cancel()
	defer evs.close()
	evs.nextN(2) // the initial tiles and notices, unrelated to this notice

	f.s.st.Add(status.Notice{Kind: status.Gap, Title: "Tears\rof Steel", Percent: 5})
	e := evs.next()
	if e.name != "notices" {
		t.Fatalf("event name %q, want notices", e.name)
	}
	if strings.Contains(e.data, "\r") {
		t.Error("a raw \\r reached the SSE stream; EventSource reads it as a line end")
	}
	if !strings.Contains(e.data, "Tears") || !strings.Contains(e.data, "Steel") {
		t.Errorf("the notice's text did not survive: %q", e.data)
	}
}

// Review focus 4.
func TestEventStreamEndsWithTheRequest(t *testing.T) {
	f := newFixture(t)
	for range 10 {
		evs, cancel := openEvents(t, f)
		evs.next()
		cancel()
		evs.close()
	}
	waitFor(t, "every stream to end", func() bool { return f.s.streams.Load() == 0 })
}

// Review focus 1, the status side.
func TestStatusNeverShowsAToken(t *testing.T) {
	f := newFixture(t, "Film")
	f.news.Remove(f.toks[0].SegmentID(2, 0))
	f.get("/dav/Film.mkv") // a gap: a notice with the entry's name
	evs, cancel := openEvents(t, f)
	defer cancel()
	defer evs.close()
	var all strings.Builder
	for _, e := range evs.nextN(2) {
		all.WriteString(e.data)
	}
	_, page := f.get("/status")
	all.WriteString(page)
	if !strings.Contains(all.String(), "Film") {
		t.Fatal("the gap notice is missing — the test would prove nothing")
	}
	if strings.Contains(all.String(), f.toks[0].String()) {
		t.Error("the status shows a token")
	}
}
