package web

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/source/sourcetest"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/status"
)

func TestTheLayoutRendersInABrowser(t *testing.T) {
	f := newFixture(t, "Film")
	b := startBrowser(t)
	b.Language("en-US")
	b.Open(f.srv.URL + "/")

	tabs := b.Text(`[...document.querySelectorAll("nav.tabs a")].map(a => a.textContent.trim()).join("|")`)
	if tabs != "Library|Status|Settings" {
		t.Errorf("tabs %q", tabs)
	}
	if !b.Truth(`document.querySelector('nav.tabs a[aria-current="page"]').getAttribute("href") === "/"`) {
		t.Error("the library tab is not marked as current")
	}
	b.WaitFor(`document.querySelector(".brand img").complete`)
	if !b.Truth(`document.querySelector(".brand img").naturalWidth > 0`) {
		t.Error("the icon in the bar did not load")
	}
	if !b.Truth(`document.querySelector(".notice-open")`) {
		t.Error("no notice without a password")
	}
	// The font comes from the binary, not from the network.
	b.WaitFor(`document.fonts.ready.then(() => [...document.fonts].some(f => f.family.replace(/"/g, "") === "Geist" && f.status === "loaded"))`)
	if !b.Truth(`getComputedStyle(document.body).fontFamily.includes("Geist")`) {
		t.Error("the body is not set in Geist")
	}

	b.Language("de-DE,de;q=0.9")
	b.Open(f.srv.URL + "/")
	want := i18n.TIn("de", "Library")
	if want == "Library" {
		t.Fatal("the catalog has no German for Library")
	}
	if got := b.Text(`document.querySelector("nav.tabs a").textContent.trim()`); got != want {
		t.Errorf("first tab in German: %q, want %q", got, want)
	}
	if lang := b.Text(`document.documentElement.lang`); !strings.HasPrefix(lang, "de") {
		t.Errorf("html lang %q", lang)
	}
}

func TestAddingALinkInABrowser(t *testing.T) {
	f := newFixture(t)
	l := f.newLink("Tears of Steel")
	b := startBrowser(t)
	b.Open(f.srv.URL + "/")
	b.Fill("#link", l.String())
	if got := b.Text(`document.querySelector("#title").value`); got != "Tears of Steel" {
		t.Errorf("title filled in as %q", got)
	}
	b.Navigates(func() { b.Click(`form[action="/library/add"] button[type="submit"]`) })
	b.WaitFor(`[...document.querySelectorAll(".entry .name")].some(e => e.textContent.trim() === "Tears of Steel")`)
	if !b.Truth(`document.querySelector('.alert[role="status"]')`) {
		t.Error("no confirmation after adding")
	}
}

func TestTheTitleFollowsTheLinkUntilOneIsTyped(t *testing.T) {
	f := newFixture(t)
	b := startBrowser(t)
	b.Open(f.srv.URL + "/")
	title := func() string { return b.Text(`document.querySelector("#title").value`) }
	b.Fill("#link", "nzblnk:?t=Alpha&h=x")
	if got := title(); got != "Alpha" {
		t.Errorf("title %q after the first link", got)
	}
	b.Fill("#link", "nzblnk:?t=Beta&h=x")
	if got := title(); got != "Beta" {
		t.Errorf("title %q after another link, want Beta", got)
	}
	b.Fill("#title", "My own")
	b.Fill("#link", "nzblnk:?t=Gamma&h=x")
	if got := title(); got != "My own" {
		t.Errorf("a typed title became %q", got)
	}
	b.Fill("#title", "")
	b.Fill("#link", "nzblnk:?t=Delta&h=x")
	if got := title(); got != "Delta" {
		t.Errorf("an emptied title stays %q", got)
	}
}

// The browser may put both fields back as they were before turbine.js runs
// (form restore): the title then still belongs to the link. One that does
// not match the link was typed, and stays.
func TestARestoredTitleStillFollowsTheLink(t *testing.T) {
	f := newFixture(t)
	for _, c := range []struct{ restored, want string }{{"Alpha", "Beta"}, {"Typed once", "Typed once"}} {
		b := startBrowser(t)
		// "interactive" comes before the deferred scripts run.
		b.BeforeEachPage(fmt.Sprintf(`document.addEventListener("readystatechange", () => {
			if (document.readyState !== "interactive") return;
			document.getElementById("link").value = "nzblnk:?t=Alpha&h=x";
			document.getElementById("title").value = %q;
		})`, c.restored))
		b.Open(f.srv.URL + "/")
		b.Fill("#link", "nzblnk:?t=Beta&h=x")
		if got := b.Text(`document.querySelector("#title").value`); got != c.want {
			t.Errorf("restored %q: title %q after another link, want %q", c.restored, got, c.want)
		}
	}
}

func TestTestingTheConnectionInABrowser(t *testing.T) {
	f := newFixture(t)
	f.news.RejectAuth(481, "Authentication failed")
	b := startBrowser(t)
	b.Language("en-US")
	b.Open(f.srv.URL + "/settings")
	b.Fill(`#news input[name="host"]`, b.Text(`document.querySelector('#news input[name="host"]').value`))
	b.Fill(`#news input[name="user"]`, "viewer")
	b.Fill(`#news input[name="password"]`, "wrong")
	// As a refused form left it above the cards, from a post without script.
	b.Eval(`document.querySelector("main").insertAdjacentHTML("afterbegin", '<div class="alert alert-error" role="alert" data-error="server">old</div>')`, nil)
	b.Eval(`window.__notReloaded = true`, nil)
	b.Click(`#news button[value="test"]`)
	b.WaitFor(`document.querySelector('#news [data-answer="login"]')`)
	if b.Truth(`document.querySelector('main > [data-error]')`) {
		t.Error("the old error above the cards stays beside the new result")
	}
	if !b.Truth(`window.__notReloaded`) {
		t.Error("the test loaded the page again")
	}
	if got := b.Text(`document.querySelector('#news [data-answer]').textContent`); got != i18n.TIn("en", "User name or password wrong.") {
		t.Errorf("result %q", got)
	}
	if got := b.Text(`document.querySelector('#news input[name="password"]').value`); got != "wrong" {
		t.Errorf("the typed password is %q after the test, want it kept", got)
	}
	if got := b.Text(`document.querySelector('#news input[name="user"]').value`); got != "viewer" {
		t.Errorf("the user is %q after the test", got)
	}
	// A second test replaces the first result instead of adding one.
	f.news.RejectAuth(0, "")
	b.Click(`#news button[value="test"]`)
	b.WaitFor(`document.querySelector('#news [data-answer="ok"]')`)
	if n := b.Text(`String(document.querySelectorAll('#news [data-answer]').length)`); n != "1" {
		t.Errorf("%s results in the card", n)
	}
}

func TestStatusIsLiveInABrowser(t *testing.T) {
	f := newFixture(t)
	b := startBrowser(t)
	b.Open(f.srv.URL + "/status")

	f.s.st.Add(status.Notice{Kind: status.Gap, Title: "Tears of Steel", Percent: 37})
	b.WaitFor(`document.querySelector("#notices").textContent.includes("Tears of Steel")`)

	f.s.st.Count(3_000_000_000)
	b.WaitFor(`document.querySelector("#total").textContent.includes("3")`)

	// It glides: the curve moves between two looks a fraction of a second apart.
	a := b.Text(`document.querySelector("#curve-g").getAttribute("transform") || ""`)
	time.Sleep(300 * time.Millisecond)
	if a == b.Text(`document.querySelector("#curve-g").getAttribute("transform") || ""`) {
		t.Error("the curve stands still")
	}
}

// Review finding 1: hist used to keep its spare point beyond the LEFT edge,
// so the newest value sat exactly at the right edge with no room to glide
// in — a gap of up to one step opened at the right edge for part of every
// second. The spare point now sits beyond the RIGHT edge instead, so the
// curve's rightmost point, in the coordinates the viewer actually sees
// (after the sliding transform), never falls short of the right edge.
func TestTheCurveReachesTheRightEdge(t *testing.T) {
	f := newFixture(t)
	b := startBrowser(t)
	b.Open(f.srv.URL + "/status")
	b.WaitFor(`window.uiCurve`)

	var rightEdges []float64
	b.Eval(`(async () => {
		const line = document.querySelector("#curve-line");
		const g = document.querySelector("#curve-g");
		const rightmost = () => {
			const m = /translate\(([-\d.]+)/.exec(g.getAttribute("transform") || "translate(0");
			const tx = m ? parseFloat(m[1]) : 0;
			let maxX = -Infinity;
			for (let s = 0, n = line.getTotalLength(); s <= n; s += 5) {
				maxX = Math.max(maxX, line.getPointAtLength(s).x + tx);
			}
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

// docs/web-design.md §5.3: round, but never above a value actually measured.
func TestTheCurveNeverOvershoots(t *testing.T) {
	f := newFixture(t)
	b := startBrowser(t)
	b.Open(f.srv.URL + "/status")
	b.WaitFor(`window.uiCurve`)
	var got struct {
		MinY, PeakY float64
	}
	b.Eval(`(() => {
		const v = new Array(60).fill(0);
		v[20] = 8e6; v[21] = 0; v[40] = 2e6; v[41] = 9e6; v[42] = 1e6;
		uiCurve.update(v, true);
		const line = document.querySelector("#curve-line");
		let minY = Infinity;
		for (let s = 0, n = line.getTotalLength(); s <= n; s += 0.25) {
			minY = Math.min(minY, line.getPointAtLength(s).y);
		}
		return {MinY: minY, PeakY: uiCurve.peakY()};
	})()`, &got)
	if got.MinY < got.PeakY-0.01 {
		t.Errorf("the curve reaches y=%.2f, above the peak at y=%.2f", got.MinY, got.PeakY)
	}
}

func TestLoginInABrowser(t *testing.T) {
	f := protectedFixture(t, "pw", "Film")
	b := startBrowser(t)
	b.Open(f.srv.URL + "/status")
	if !b.Truth(`location.pathname === "/login"`) {
		t.Fatalf("landed on %s, want /login", b.Text(`location.pathname`))
	}
	b.Fill(`input[name="password"]`, "pw")
	b.Navigates(func() { b.Click(`form[action="/login"] button[type="submit"]`) })
	if !b.Truth(`location.pathname === "/status"`) {
		t.Errorf("after login on %s, want back on /status", b.Text(`location.pathname`))
	}
	if b.Truth(`document.querySelector(".notice-open")`) {
		t.Error("the no-password notice shows although a password is set")
	}
	var cookies struct {
		Cookies []struct {
			Name     string `json:"name"`
			HTTPOnly bool   `json:"httpOnly"`
			SameSite string `json:"sameSite"`
		} `json:"cookies"`
	}
	b.Call("Network.enable", nil, nil)
	b.Call("Network.getCookies", nil, &cookies)
	for _, c := range cookies.Cookies {
		if c.Name == sessionCookie && (!c.HTTPOnly || c.SameSite != "Strict") {
			t.Errorf("the browser holds the session cookie as %+v", c)
		}
	}
}

func TestTheFilterHidesWhatDoesNotMatch(t *testing.T) {
	f := newFixture(t, "Filme/Tears of Steel", "Filme/Sintel", "Serien/Pioneer One/S01E01")
	b := startBrowser(t)
	b.Open(f.srv.URL + "/")
	visible := `[...document.querySelectorAll("li.entry")].filter(e => e.offsetParent !== null).map(e => e.dataset.find).join("|")`
	folders := `[...document.querySelectorAll("details:not(.menu) > summary")].filter(e => e.offsetParent !== null).map(e => e.textContent.trim()).join("|")`

	if !b.Truth(`document.querySelector("[data-filter]").offsetParent !== null`) {
		t.Fatal("the filter stays hidden although script runs")
	}
	b.Fill("[data-filter] input", "SINT")
	if got := b.Text(visible); got != "Filme/Sintel" {
		t.Errorf("visible %q after SINT", got)
	}
	if got := b.Text(folders); got != "Filme" {
		t.Errorf("folders %q, want only Filme", got)
	}
	b.Fill("[data-filter] input", "filme")
	if got := b.Text(visible); got != "Filme/Sintel|Filme/Tears of Steel" {
		t.Errorf("visible %q after filme: the folder path must match", got)
	}
	b.Eval(`document.querySelector("details:not(.menu)").open = false`, nil)
	b.Fill("[data-filter] input", "pioneer")
	if got := b.Text(folders); got != "Serien|Pioneer One" {
		t.Errorf("folders %q after pioneer", got)
	}
	b.Eval(`document.querySelector("details:not(.menu)").open = true`, nil)
	b.Fill("[data-filter] input", "")
	if got := b.Text(visible); strings.Count(got, "|") != 2 {
		t.Errorf("visible %q after clearing, want all three", got)
	}
	if got := b.Text(folders); strings.Count(got, "|") != 2 {
		t.Errorf("folders %q after clearing, want all three", got)
	}
}

// The clipboard write is the browser's own, permission granted; its text is
// taken from a wrapper around write, since headless Chromium reads back "".
func TestTheCopyMenuCopiesBothLinks(t *testing.T) {
	f := newFixture(t, "Filme/Tears of Steel")
	b := startBrowser(t)
	b.Call("Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
	b.Call("Browser.grantPermissions", map[string]any{"permissions": []string{"clipboardReadWrite", "clipboardSanitizedWrite"}}, nil)
	b.Open(f.srv.URL + "/")
	b.Eval(`window.focus()`, nil)

	if !b.Truth(`document.querySelector("[data-copymenu]").offsetParent !== null`) {
		t.Fatal("the copy menu stays hidden although script runs")
	}
	b.Eval(`(() => {
		const write = navigator.clipboard.write.bind(navigator.clipboard);
		navigator.clipboard.write = async (items) => {
			window.__clip = await (await items[0].getType("text/plain")).text();
			return write(items);
		};
	})()`, nil)
	clip := func() string { return b.Text(`window.__clip`) }
	b.Click(`[data-copymenu] summary`)
	if !b.Truth(`document.querySelector("[data-copymenu]").open`) {
		t.Fatal("the menu does not open")
	}
	b.Click(`[data-copy-dav]`)
	b.WaitFor(`!document.querySelector("[data-copymenu] [data-done]").hidden`)
	if got, want := clip(), f.srv.URL+"/dav/Filme/Tears%20of%20Steel.mkv"; got != want {
		t.Errorf("stream link %q, want %q", got, want)
	}
	if b.Truth(`document.querySelector("[data-copymenu]").open`) {
		t.Error("the menu stays open after a choice")
	}
	b.WaitFor(`document.querySelector("[data-copymenu] [data-done]").hidden`)

	b.Click(`[data-copymenu] summary`)
	b.Click(`[data-copy-link]`)
	b.WaitFor(`!document.querySelector("[data-copymenu] [data-done]").hidden`)
	want := library.Link{Title: "Filme/Tears of Steel", Token: f.toks[0]}.String()
	if got := clip(); got != want {
		t.Errorf("nzblnk link %q, want %q", got, want)
	}

	b.Click(`[data-copymenu] summary`)
	b.Eval(`document.dispatchEvent(new KeyboardEvent("keydown", {key: "Escape"}))`, nil)
	if b.Truth(`document.querySelector("[data-copymenu]").open`) {
		t.Error("Escape does not close the menu")
	}
	b.Click(`[data-copymenu] summary`)
	b.Eval(`document.body.click()`, nil)
	if b.Truth(`document.querySelector("[data-copymenu]").open`) {
		t.Error("a click outside does not close the menu")
	}
}

// throwingStorage is a private window as Safari and locked-down profiles
// make one: any touch of localStorage throws.
const throwingStorage = `Object.defineProperty(window, "localStorage", {configurable: true,
	get() { throw new DOMException("The operation is insecure.", "SecurityError"); }});
window.__errors = [];
window.addEventListener("error", (e) => window.__errors.push(String(e.message)));`

// clickPlay presses an entry's play button and reports whether the page's
// script took the click over. The download itself is always stopped: a
// headless browser would only save the playlist.
func clickPlay(b *browser, entry string) bool {
	b.T.Helper()
	b.Eval(`window.__taken = undefined;
		window.addEventListener("click", (e) => { window.__taken = e.defaultPrevented; e.preventDefault(); }, {once: true})`, nil)
	b.Click(fmt.Sprintf(`[data-play=%q]`, entry))
	return b.Truth(`window.__taken`)
}

// addClip puts testdata/clip.mp4 into the library as "Clip" (VP9 in MP4,
// which Chrome and Chromium both play).
func (f *fixture) addClip() string {
	f.t.Helper()
	clip, err := os.ReadFile(filepath.Join("testdata", "clip.mp4"))
	if err != nil {
		f.t.Fatal(err)
	}
	l := library.Link{Title: "Clip", Token: sourcetest.Upload(f.t, f.news, clip, "mp4")}
	if code, _, _ := f.post("/library/add", url.Values{"link": {l.String()}}); code != http.StatusSeeOther {
		f.t.Fatalf("adding the clip: %d", code)
	}
	return "Clip.mp4"
}

func choosePlayer(b *browser, origin, value string) {
	b.T.Helper()
	b.Open(origin + "/")
	b.Eval(fmt.Sprintf(`localStorage.setItem("turbine.player", %q)`, value), nil)
	b.Open(origin + "/")
}

func TestPlayingInTheBrowser(t *testing.T) {
	f := newFixture(t)
	clip := f.addClip()
	b := startBrowser(t)
	choosePlayer(b, f.srv.URL, "browser")
	if !clickPlay(b, clip) {
		t.Fatal("the script left the click to the playlist download")
	}
	b.WaitFor(`document.querySelector("[data-player]").open`)
	b.WaitFor(`document.querySelector("[data-player] video").currentTime > 0`)
	if !b.Truth(`document.querySelector("[data-player] [data-unplayable]").hidden`) {
		t.Error("the sentence shows although the clip plays")
	}
	b.Click(`[data-player] form button`)
	b.WaitFor(`!document.querySelector("[data-player]").open`)
	if !b.Truth(`(() => { const v = document.querySelector("[data-player] video");
		return v.paused && !v.hasAttribute("src") && v.networkState === HTMLMediaElement.NETWORK_EMPTY })()`) {
		t.Error("closing the dialog left the stream running")
	}
}

func TestAnUnplayableFileShowsTheSentence(t *testing.T) {
	f := newFixture(t, "Film") // random bytes as .mkv
	b := startBrowser(t)
	choosePlayer(b, f.srv.URL, "browser")
	clickPlay(b, "Film.mkv")
	b.WaitFor(`!document.querySelector("[data-player] [data-unplayable]").hidden`)
	if !b.Truth(`document.querySelector("[data-player] video").hidden`) {
		t.Error("the broken video stays beside the sentence")
	}
	b.Click(`[data-player] form button`)
	b.WaitFor(`!document.querySelector("[data-player]").open`)
}

func TestAFailedPlayRequestShowsTheErrorState(t *testing.T) {
	f := newFixture(t, "Film")
	b := startBrowser(t)
	choosePlayer(b, f.srv.URL, "browser")
	f.post("/settings/shares", url.Values{"webport": {"8765"}}) // WebDAV off behind the page
	clickPlay(b, "Film.mkv")
	b.WaitFor(`document.querySelector("[data-play]").classList.contains("failed")`)
	if got := b.Text(`document.querySelector("[data-play]").title`); got != "Playing failed" {
		t.Errorf("title %q during the error state", got)
	}
	if b.Truth(`document.querySelector("[data-player]").open`) {
		t.Error("the dialog opened without an address")
	}
	b.WaitFor(`!document.querySelector("[data-play]").classList.contains("failed")`)
	if got := b.Text(`document.querySelector("[data-play]").title`); got != "Play" {
		t.Errorf("title %q after the error state", got)
	}
}

func TestIINAGetsThePlayAddress(t *testing.T) {
	f := newFixture(t, "Filme/Tears of Steel")
	b := startBrowser(t)
	b.Platform("MacIntel", "macOS")
	choosePlayer(b, f.srv.URL, "iina")
	b.Eval(`window.turbineOpen = (url) => { window.__opened = url; }`, nil)
	if !clickPlay(b, "Filme/Tears of Steel.mkv") {
		t.Fatal("the script left the click to the playlist download")
	}
	b.WaitFor(`window.__opened`)
	rest, ok := strings.CutPrefix(b.Text(`window.__opened`), "iina://weblink?url=")
	if !ok {
		t.Fatalf("opened %q", b.Text(`window.__opened`))
	}
	address, err := url.PathUnescape(rest)
	if err != nil || !strings.HasPrefix(address, f.srv.URL+"/play/") || !strings.HasSuffix(address, "/Filme/Tears%20of%20Steel.mkv") {
		t.Fatalf("address %q, %v", address, err)
	}
	resp, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, f.data) {
		t.Errorf("GET the address IINA got: %d, %d bytes", resp.StatusCode, len(body))
	}
}

func TestIINAOnAnotherSystemFallsBackToThePlaylist(t *testing.T) {
	f := newFixture(t, "Film")
	b := startBrowser(t)
	b.Platform("Win32", "Windows")
	choosePlayer(b, f.srv.URL, "iina")
	b.Eval(`window.turbineOpen = (url) => { window.__opened = url; }`, nil)
	if clickPlay(b, "Film.mkv") {
		t.Error("the script took the click on Windows although only IINA was chosen")
	}
	if b.Truth(`window.__opened`) {
		t.Error("an iina: address was opened on Windows")
	}
}

// A private window may refuse storage; play still falls back to the playlist.
func TestAPrivateWindowPlaysThePlaylist(t *testing.T) {
	f := newFixture(t, "Film")
	b := startBrowser(t)
	b.BeforeEachPage(throwingStorage)
	b.Open(f.srv.URL + "/")
	if clickPlay(b, "Film.mkv") {
		t.Error("the script took the click although nothing could be read")
	}
	if b.Truth(`document.querySelector("[data-player]").open`) {
		t.Error("the dialog opened")
	}
	if errs := b.Text(`window.__errors.join(" | ")`); errs != "" {
		t.Errorf("script errors: %s", errs)
	}
}

func TestThePlaybackCardStoresTheChoice(t *testing.T) {
	f := newFixture(t)
	b := startBrowser(t)
	b.Platform("MacIntel", "macOS")
	b.Open(f.srv.URL + "/settings")
	checked := func(v string) bool {
		return b.Truth(fmt.Sprintf(`document.querySelector('input[name="player"][value=%q]').checked`, v))
	}
	if !b.Truth(`document.querySelector("[data-playback-choice]").offsetParent !== null`) {
		t.Fatal("the choice stays hidden although script runs")
	}
	if !b.Truth(`document.querySelector("[data-iina]").offsetParent !== null`) {
		t.Error("IINA is not offered on a Mac")
	}
	if !checked("playlist") {
		t.Error("nothing stored, yet the playlist is not chosen")
	}
	b.Click(`input[name="player"][value="browser"]`)
	if got := b.Text(`localStorage.getItem("turbine.player")`); got != "browser" {
		t.Errorf("stored %q, want browser", got)
	}
	b.Open(f.srv.URL + "/settings")
	if !checked("browser") {
		t.Error("the stored choice is not shown after a reload")
	}
	b.Click(`input[name="player"][value="iina"]`)

	b.Platform("Win32", "Windows")
	b.Open(f.srv.URL + "/settings")
	if b.Truth(`document.querySelector("[data-iina]").offsetParent !== null`) {
		t.Error("IINA is offered on Windows")
	}
	if !checked("playlist") {
		t.Error("a stored IINA on Windows is not shown as the playlist")
	}
}

// A private window may refuse storage; the settings card still renders.
func TestThePlaybackCardSurvivesAPrivateWindow(t *testing.T) {
	f := newFixture(t)
	b := startBrowser(t)
	b.BeforeEachPage(throwingStorage)
	b.Open(f.srv.URL + "/settings")
	if !b.Truth(`document.querySelector("[data-playback-choice]").offsetParent !== null`) {
		t.Fatal("the choice stays hidden in a private window")
	}
	if !b.Truth(`document.querySelector('input[name="player"][value="playlist"]').checked`) {
		t.Error("the playlist is not chosen in a private window")
	}
	b.Click(`input[name="player"][value="browser"]`)
	if errs := b.Text(`window.__errors.join(" | ")`); errs != "" {
		t.Errorf("script errors: %s", errs)
	}
}
