package web

import (
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/browsertest"
	"github.com/us3tech/us3/internal/shared/desktop"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nzblnk"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/webui/auth"
)

// browser skips under -short before a browser starts; Start skips too
// when none is installed.
func browser(t *testing.T) *browsertest.Browser {
	t.Helper()
	if testing.Short() {
		t.Skip("needs a browser")
	}
	b := browsertest.Start(t)
	b.Language("en-US")
	return b
}

func TestTheCardsSaveAsTheyChange(t *testing.T) {
	f := newFixture(t, scene{})
	b := browser(t)
	b.Open(f.srv.URL + "/settings")
	b.Click(`#aftercare input[name="autorepost"]`)
	b.WaitFor(`document.querySelector('#aftercare [data-status]').dataset.status === "saved"`)
	if !strings.Contains(f.conf(), "Aftercare.AutoRepost = yes") || !f.d.Config().Aftercare.AutoRepost {
		t.Errorf("the switch did not save:\n%s", f.conf())
	}
	if strings.Contains(f.conf(), "Aftercare.AutoRescue") {
		t.Error("a switch that did not change was written")
	}
}

func TestTestingTheConnectionKeepsThePassword(t *testing.T) {
	f := newFixture(t, scene{})
	before := f.conf()
	f.news.RejectAuth(481, "Authentication failed")
	b := browser(t)
	b.Open(f.srv.URL + "/settings")
	b.Fill(`#server input[name="posthost"]`, "127.0.0.1")
	b.Fill(`#server input[name="user"]`, "someone")
	b.Fill(`#server input[name="password"]`, "typed-secret")
	b.Eval(`window.__notReloaded = true`, nil)
	b.Click(`#server button[value="test"]`)
	b.WaitFor(`document.querySelector('#server [data-answer="login"]')`)
	if !b.Truth(`window.__notReloaded`) {
		t.Error("the test loaded the page again")
	}
	if got := b.Text(`document.querySelector('#server [data-answer]').textContent`); got != i18n.TIn("en", "User name or password wrong.") {
		t.Errorf("result %q", got)
	}
	if got := b.Text(`document.querySelector('#server input[name="password"]').value`); got != "typed-secret" {
		t.Errorf("the typed password is %q after the test, want it kept", got)
	}
	// A refused form shows its error in the card, and a later answer
	// takes its place.
	b.Fill(`#server input[name="port"]`, "0")
	b.Click(`#server button[value="test"]`)
	b.WaitFor(`document.querySelector('#server [data-error="invalid"]')`)
	b.Fill(`#server input[name="port"]`, f.port)
	f.news.RejectAuth(0, "")
	b.Click(`#server button[value="test"]`)
	b.WaitFor(`document.querySelector('#server [data-answer="ok"]')`)
	if b.Truth(`document.querySelector('#server [data-error]')`) {
		t.Error("the earlier error stays beside the new answer")
	}
	if got := b.Text(`document.querySelector('#server input[name="password"]').value`); got != "typed-secret" {
		t.Errorf("the typed password is %q after the second test", got)
	}
	if f.conf() != before {
		t.Error("testing wrote the file")
	}
}

// An expired session answers the test with a bare 401: the card says so
// and keeps every field, the typed password included.
func TestATestWithoutASessionKeepsTheForm(t *testing.T) {
	hash, err := auth.Hash("pw")
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, scene{conf: baseConf + "Web.Password = " + hash + "\n"})
	b := browser(t)
	b.Open(f.srv.URL + "/settings")
	b.Fill(`input[name=password]`, "pw")
	b.Navigates(func() { b.Click(`form button[type=submit]`) })
	b.WaitFor(`document.querySelector('#server button[value="test"]')`)
	b.Fill(`#server input[name="user"]`, "someone")
	b.Fill(`#server input[name="password"]`, "typed-secret")
	b.Call("Network.clearBrowserCookies", map[string]any{}, nil)
	b.Eval(`window.__notReloaded = true`, nil)
	b.Click(`#server button[value="test"]`)
	b.WaitFor(`document.querySelector('#server [data-error="session"]')`)
	if !b.Truth(`window.__notReloaded`) {
		t.Error("the test loaded the page again")
	}
	want := i18n.TIn("en", "Your session has ended. Log in again in another tab, then test again.")
	if got := b.Text(`document.querySelector('#server [data-error]').textContent`); got != want {
		t.Errorf("notice %q, want %q", got, want)
	}
	for field, want := range map[string]string{"user": "someone", "password": "typed-secret"} {
		if got := b.Text(`document.querySelector('#server input[name="` + field + `"]').value`); got != want {
			t.Errorf("%s is %q after the test, want %q", field, got, want)
		}
	}
}

func TestReorderingByKeyboardAndByDrag(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	b := browser(t)
	b.Open(f.srv.URL + "/")
	if !b.Truth(`!document.querySelector("[data-handle]").hidden && document.querySelector("[data-arrows]").hidden`) {
		t.Fatal("with script the handles show and the arrows hide")
	}
	b.Eval(`(() => {
		document.querySelector("#queue").dataset.old = "";
		const h = document.querySelector('li[data-id="`+idHero+`"] [data-handle]');
		h.focus();
		h.dispatchEvent(new KeyboardEvent("keydown", {key: "ArrowUp", bubbles: true}));
	})()`, nil)
	f.waitQueue(idHero, idSpring)
	// The move's "changed" brings a freshly rendered queue; the focus
	// must survive that too.
	b.WaitFor(`document.querySelector("#queue").dataset.old === undefined`)
	if !b.Truth(`document.activeElement.matches('li[data-id="` + idHero + `"] [data-handle]')`) {
		t.Error("the focus left the handle")
	}

	b.Open(f.srv.URL + "/")
	b.Eval(`(() => {
		const [first, second] = document.querySelectorAll("[data-queue] li.job");
		const dt = new DataTransfer();
		second.dispatchEvent(new DragEvent("dragstart", {bubbles: true, dataTransfer: dt}));
		const box = first.getBoundingClientRect();
		first.dispatchEvent(new DragEvent("dragover", {bubbles: true, cancelable: true, dataTransfer: dt, clientY: box.top + 1}));
		second.dispatchEvent(new DragEvent("dragend", {bubbles: true, dataTransfer: dt}));
	})()`, nil)
	f.waitQueue(idSpring, idHero)
}

// The clipboard write is the browser's own, permission granted; its text
// is taken from a wrapper around write, since headless Chromium reads
// back "" (as turbine's TestTheCopyMenuCopiesBothLinks).
func TestTheCopyMenuPutsLinkAndTokenOnTheClipboard(t *testing.T) {
	f := newFixture(t, busy(t))
	b := browser(t)
	b.Call("Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
	b.Call("Browser.grantPermissions", map[string]any{"permissions": []string{"clipboardReadWrite", "clipboardSanitizedWrite"}}, nil)
	b.Open(f.srv.URL + "/")
	b.Eval(`window.focus()`, nil)
	b.Eval(`(() => {
		const write = navigator.clipboard.write.bind(navigator.clipboard);
		navigator.clipboard.write = async (items) => {
			window.__clip = await (await items[0].getType("text/plain")).text();
			return write(items);
		};
	})()`, nil)
	menu := `#job-` + idBunny + ` [data-copymenu]`
	a, err := f.store.Read(idBunny)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := token.ParseToken(a.Token)
	if err != nil {
		t.Fatal(err)
	}
	for what, want := range map[string]string{
		"link":  nzblnk.Link{Title: "Big Buck Bunny (2008)", Token: tok}.String(),
		"token": a.Token,
	} {
		b.Click(menu + ` summary`)
		b.Click(menu + ` [data-what="` + what + `"]`)
		b.WaitFor(`!document.querySelector("` + menu + ` [data-done]").hidden`)
		if got := b.Text(`window.__clip`); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
		b.WaitFor(`document.querySelector("` + menu + ` [data-done]").hidden`)
	}
	if b.Truth(`document.documentElement.outerHTML.includes(` + "`" + a.Token + "`" + `)`) {
		t.Error("the token stays in the page after copying")
	}
}

func TestCancellingARunningJob(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	b := browser(t)
	b.Open(f.srv.URL + "/")
	b.Navigates(func() { b.Click(`form[action="/jobs/` + idTears + `/cancel"] button`) })
	f.news.ReleasePosts()
	f.waitStatus(idTears, state.Stopped)
	b.WaitFor(`document.querySelector("#finished #job-` + idTears + `") !== null`)
}

func TestTheProgressBarMovesOverEventSource(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	b := browser(t)
	b.Open(f.srv.URL + "/")
	b.WaitFor(`document.querySelector('[data-progress="` + idTears + `"]').textContent.includes("3 of")`)
	f.news.HoldPostsAfter(5)
	b.WaitFor(`document.querySelector('[data-progress="` + idTears + `"]').textContent.includes("5 of")`)
	if b.Text(`document.querySelector('[data-meter="`+idTears+`"]').getAttribute("aria-valuenow")`) == "0" {
		t.Error("the bar did not move")
	}
}

// waitQueue waits until the daemon's queue is ids.
func (f *fixture) waitQueue(ids ...string) {
	f.t.Helper()
	for i := 0; i < 300; i++ {
		if strings.Join(f.d.Queue(), ",") == strings.Join(ids, ",") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("queue %v, want %v", f.d.Queue(), ids)
}

func TestPausingByTheButton(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	b := browser(t)
	b.Open(f.srv.URL + "/")
	b.Click(`#strip form[data-pause] button`)
	b.WaitFor(`document.querySelector('#strip .what').dataset.state === "paused"`)
	if p, _ := f.d.Paused(); !p {
		t.Fatal("the service is not paused")
	}
	b.Click(`#strip form[data-pause] button`)
	b.WaitFor(`document.querySelector('#strip .what').dataset.state === "uploading"`)
}

func TestPauseWorksWithoutScript(t *testing.T) {
	f := newFixture(t, scene{})
	b := browser(t)
	b.Call("Emulation.setScriptExecutionDisabled", map[string]any{"value": true}, nil)
	b.Open(f.srv.URL + "/source")
	b.Navigates(func() { b.Click(`#strip form[data-pause] button`) })
	if p, _ := f.d.Paused(); !p || !strings.HasSuffix(b.Text(`location.pathname`), "/source") {
		t.Errorf("paused %v, at %s", p, b.Text(`location.pathname`))
	}
}

func TestTheLanesTakePeriodAndPhaseFromTheEvent(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	b := browser(t)
	b.Open(f.srv.URL + "/")
	b.Eval(`window.applyStrip({line: "", rate: "", conn: "", lanes: [{busy: true, full: false, elapsedMs: 200, expectedMs: 800}]})`, nil)
	got := b.Text(`(() => { const i = document.querySelector("[data-lane] > i"); return i.style.animationDuration + " " + i.style.animationDelay; })()`)
	if got != "0.8s -0.2s" {
		t.Errorf("animation %q, want 0.8s -0.2s", got)
	}
}

// The curve keeps one point beyond the RIGHT edge, so its rightmost point,
// in the coordinates the viewer sees after the sliding transform, never
// falls short of the right edge (docs/pumpwerk-header-design.md). Moved
// here from turbine, whose status page now draws bars.
func TestTheStripCurveReachesTheRightEdge(t *testing.T) {
	f := newFixture(t, scene{})
	b := browser(t)
	b.Open(f.srv.URL + "/settings")
	b.WaitFor(`window.uiCurve`)
	var rightEdges []float64
	b.Eval(`(async () => {
		const line = document.querySelector("#curve-line");
		const g = document.querySelector("#curve-g");
		const rightmost = () => {
			const m = /translate\(([-\d.]+)/.exec(g.getAttribute("transform") || "translate(0");
			const tx = m ? parseFloat(m[1]) : 0;
			let maxX = -Infinity;
			for (let s = 0, n = line.getTotalLength(); s <= n; s += 5) maxX = Math.max(maxX, line.getPointAtLength(s).x + tx);
			return maxX;
		};
		const out = [];
		for (let i = 0; i < 6; i++) {
			out.push(rightmost());
			await new Promise(r => setTimeout(r, 150));
		}
		return out;
	})()`, &rightEdges)
	for _, x := range rightEdges {
		if x < 300-0.5 {
			t.Errorf("the curve's right end at x=%.2f, want at least %.1f", x, 300-0.5)
		}
	}
}

func TestTheStripCurveNeverOvershoots(t *testing.T) {
	f := newFixture(t, scene{})
	b := browser(t)
	b.Open(f.srv.URL + "/settings")
	b.WaitFor(`window.uiCurve`)
	var got struct{ MinY, PeakY float64 }
	b.Eval(`(() => {
		const v = new Array(60).fill(0);
		v[20] = 8e6; v[21] = 0; v[40] = 2e6; v[41] = 9e6; v[42] = 1e6;
		uiCurve.update(v, true);
		const line = document.querySelector("#curve-line");
		let minY = Infinity;
		for (let s = 0, n = line.getTotalLength(); s <= n; s += 0.25) minY = Math.min(minY, line.getPointAtLength(s).y);
		return {MinY: minY, PeakY: uiCurve.peakY()};
	})()`, &got)
	if got.MinY < got.PeakY-0.01 {
		t.Errorf("the curve reaches y=%.2f, above the peak at y=%.2f", got.MinY, got.PeakY)
	}
}

func TestTheLiveTitleIsKeptWhenTheStripIsSwapped(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	b := browser(t)
	b.Open(f.srv.URL + "/")
	b.Eval(`window.__title = document.querySelector("#strip .title[aria-live]")`, nil)
	b.Click(`#strip form[data-pause] button`)
	b.WaitFor(`document.querySelector('#strip .what').dataset.state === "paused"`)
	if !b.Truth(`document.querySelector("#strip .title[aria-live]") === window.__title`) {
		t.Error("the live region was replaced, a screen reader may not announce the change")
	}
}

func TestAFailedFetchFallsBackToAPageLoad(t *testing.T) {
	f := newFixture(t, scene{})
	b := browser(t)
	b.Open(f.srv.URL + "/source")
	b.Eval(`window.fetch = () => Promise.reject(new TypeError("offline"))`, nil)
	b.Navigates(func() { b.Click(`#strip form[data-pause] button`) })
	if p, _ := f.d.Paused(); !p {
		t.Error("the click was swallowed")
	}
}

func TestAnExpiredSessionLeadsToTheLogin(t *testing.T) {
	hash, err := auth.Hash("pw")
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, scene{conf: baseConf + "Web.Password = " + hash + "\n"})
	b := browser(t)
	b.Open(f.srv.URL + "/")
	b.Fill(`input[name=password]`, "pw")
	b.Navigates(func() { b.Click(`form button[type=submit]`) })
	b.WaitFor(`window.applyStrip !== undefined`)
	b.Call("Network.clearBrowserCookies", map[string]any{}, nil)
	b.Navigates(func() { b.Click(`#strip form[data-pause] button`) })
	if got := b.Text(`location.pathname`); !strings.HasPrefix(got, "/login") {
		t.Errorf("at %s, want the login page", got)
	}
	if p, _ := f.d.Paused(); p {
		t.Error("paused without a session")
	}
}

// docs/pumpwerk-header-design.md §4: when ready, every bar lies flat and
// the number reads the latest value, as the curve does.
func TestTheStripComesToRestWhenTheJobEnds(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	b := browser(t)
	b.Open(f.srv.URL + "/")
	b.WaitFor(`document.querySelector("#strip [data-lane]").classList.contains("busy") || document.querySelector("#strip [data-lane]").classList.contains("full")`)
	for _, id := range []string{idSpring, idHero, idTears} {
		if err := f.d.Cancel(id); err != nil {
			t.Fatal(err)
		}
	}
	f.news.ReleasePosts()
	b.WaitFor(`document.querySelector('#strip .what').dataset.state === "ready"`)
	b.WaitFor(`[...document.querySelectorAll("#strip [data-lane]")].every((l) => l.matches(".idle:not(.busy):not(.full)"))`)
	if got := b.Text(`document.querySelector('#strip [data-s="conn"]').textContent`); got != "0 of 1 connections active" {
		t.Errorf("connections %q", got)
	}
	if got := b.Text(`document.querySelector('#strip [data-s="rate"]').textContent`); got != "0.0 MB/s" {
		t.Errorf("rate %q", got)
	}
}

func TestACardErrorFurtherDownIsScrolledIntoView(t *testing.T) {
	f := newFixture(t, scene{notify: func() error { return desktop.ErrNotifyDenied }})
	b := browser(t)
	b.Call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 800, "height": 400, "deviceScaleFactor": 1, "mobile": false}, nil)
	b.Open(f.srv.URL + "/settings")
	b.Navigates(func() { b.Click(`#desktop button[value="notify"]`) })
	b.WaitFor(`document.querySelector('[data-error="denied"]') !== null`)
	if !b.Truth(`(() => { const r = document.querySelector('[data-error="denied"]').getBoundingClientRect(); return scrollY > 0 && r.top >= 0 && r.bottom <= innerHeight })()`) {
		t.Error("the card's error is not in view after the page came back")
	}
}

// docs/web-design.md §2.7: every text reads at 4.5:1 or better, on paper
// and dimmed alike, the error states included.
func TestEveryTextIsReadableInBothSchemes(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	f.settled(7)
	f.news.RejectAuth(481, "Authentication failed")
	b := browser(t)
	for _, scheme := range []string{"light", "dark"} {
		b.Scheme(scheme)
		check := func(page string) {
			t.Helper()
			b.WaitFor(browsertest.FontsLoaded)
			if bad := b.LowContrast(); bad != "" {
				t.Errorf("%s (%s): below 4.5:1\n%s", page, scheme, bad)
			}
		}
		for _, page := range []string{"/", "/source", "/aftercare", "/aftercare/all", "/aftercare/" + idSintel, "/settings"} {
			b.Open(f.srv.URL + page)
			check(page)
		}
		b.Click(`#server button[value="test"]`)
		b.WaitFor(`document.querySelector('#server [data-answer="login"]')`)
		check("/settings, a failed test")
		b.Fill(`#server input[name="port"]`, "0")
		b.Click(`#server button[value="test"]`)
		b.WaitFor(`document.querySelector('#server [data-error="invalid"]')`)
		check("/settings, a refused form")
	}
}
