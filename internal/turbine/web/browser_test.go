package web

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/browsertest"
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
	b.WaitFor(`document.fonts.ready.then(() => [...document.fonts].some(f => f.family.replace(/"/g, "") === "Manrope" && f.status === "loaded"))`)
	if !b.Truth(`getComputedStyle(document.body).fontFamily.includes("Manrope")`) {
		t.Error("the body is not set in Manrope")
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
	f.s.st.Stand("mount", status.Notice{Kind: status.Mount, Folder: "/volume1/us3", Err: errors.New("gone")})
	b.WaitFor(`document.querySelector("#notices").textContent.includes("Tears of Steel")`)

	f.s.st.Count(3_000_000_000)
	b.WaitFor(`document.querySelector("#total").textContent.includes("3")`)

	// The newest bar and the sentence on peak and average follow.
	b.WaitFor(`parseFloat(document.querySelector("#bars i:last-child").style.height) > 0`)
	var peak float64
	b.Eval(`parseFloat(document.querySelector("#spread").textContent.match(/[\d.,]+/)[0].replace(",", "."))`, &peak)
	if peak <= 0 {
		t.Errorf("#spread says %q", b.Text(`document.querySelector("#spread").textContent`))
	}
	// Written like the peak beside it: no thousands separator.
	b.WaitFor(`Number(document.querySelector("#rate").textContent) >= 1000`)
}

// A notices event that leaves the standing part as it was keeps it, and
// with it the focus of a keyboard user on "Change folder".
func TestTheFocusStaysOnAStandingNotice(t *testing.T) {
	f := newFixture(t)
	f.s.st.Stand("mount", status.Notice{Kind: status.Mount, Folder: "/volume1/us3", Err: errors.New("gone")})
	b := startBrowser(t)
	b.Open(f.srv.URL + "/status")
	b.Eval(`document.querySelector('#standing a').focus()`, nil)
	f.s.st.Add(status.Notice{Kind: status.Gap, Title: "Tears of Steel", Percent: 37})
	b.WaitFor(`document.querySelector("#notices").textContent.includes("Tears of Steel")`)
	if !b.Truth(`document.activeElement === document.querySelector('#standing a')`) {
		t.Error("the focus left the button when the notices changed")
	}
}

// docs/web-design.md §5.3: the headline follows a standing warning over
// the event stream, without a reload.
func TestTheHeadlineFollowsAWarningLive(t *testing.T) {
	f := newFixture(t)
	b := startBrowser(t)
	b.Open(f.srv.URL + "/status")
	if got := b.Text(`document.querySelector("h1").textContent`); got != "Running smoothly." {
		t.Fatalf("calm headline %q", got)
	}
	b.Eval(`window.__notReloaded = true`, nil)
	f.s.st.Stand("mount", status.Notice{Kind: status.Mount, Folder: "/volume1/us3", Err: errors.New("gone")})
	b.WaitFor(`document.querySelector("h1").textContent === "Status"`)
	if !b.Truth(`window.__notReloaded`) {
		t.Error("the page was loaded again")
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
	folders := `[...document.querySelectorAll("details:not(.menu) > summary .group-name")].filter(e => e.offsetParent !== null).map(e => e.textContent.trim()).join("|")`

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

// The folder page of a version 2 entry carries the library's script: a
// video inside plays in the dialog and its stream link copies.
func TestPlayingInsideAnArchiveInTheBrowser(t *testing.T) {
	clip, err := os.ReadFile(filepath.Join("testdata", "clip.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	film := sourcetest.UploadV2(t, f.news, map[string][]byte{"Clip 1.mp4": clip, "notes.txt": []byte("x")}, nil)
	if code, _, _ := f.post("/library/add", url.Values{"link": {library.Link{Title: "Film", Token: film}.String()}}); code != http.StatusSeeOther {
		t.Fatalf("adding the folder: %d", code)
	}
	b := startBrowser(t)
	b.Call("Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
	b.Call("Browser.grantPermissions", map[string]any{"permissions": []string{"clipboardReadWrite", "clipboardSanitizedWrite"}}, nil)
	choosePlayer(b, f.srv.URL, "browser")
	b.Open(f.srv.URL + "/library/browse?path=Film")
	b.Eval(`window.focus()`, nil)

	if !clickPlay(b, "Film/Clip 1.mp4") {
		t.Fatal("the script left the click to the playlist download")
	}
	b.WaitFor(`document.querySelector("[data-player]").open`)
	b.WaitFor(`document.querySelector("[data-player] video").currentTime > 0`)
	b.Click(`[data-player] form button`)
	b.WaitFor(`!document.querySelector("[data-player]").open`)

	b.Eval(`(() => {
		navigator.clipboard.write = async (items) => {
			window.__clip = await (await items[0].getType("text/plain")).text();
		};
	})()`, nil)
	b.Click(`[data-path="Film/notes.txt"] [data-copymenu] summary`)
	b.Click(`[data-path="Film/notes.txt"] [data-copy-dav]`)
	b.WaitFor(`window.__clip !== undefined`)
	if got, want := b.Text(`window.__clip`), f.srv.URL+"/dav/Film/notes.txt"; got != want {
		t.Errorf("stream link %q, want %q", got, want)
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

// A video opened directly, as its own document, still loads: under
// Content-Security-Policy: sandbox Chrome's player stays at readyState 0,
// so a media type goes without it (stream.FileHeaders).
func TestAVideoOpenedDirectlyStillLoads(t *testing.T) {
	clip, err := os.ReadFile(filepath.Join("testdata", "clip.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	film := sourcetest.UploadV2(t, f.news, map[string][]byte{"Clip 1.mp4": clip}, nil)
	if code, _, _ := f.post("/library/add", url.Values{"link": {library.Link{Title: "Film", Token: film}.String()}}); code != http.StatusSeeOther {
		t.Fatalf("adding the folder: %d", code)
	}
	b := startBrowser(t)
	for _, u := range []string{f.srv.URL + "/dav/Film/Clip%201.mp4", f.ticketURL("Film/Clip 1.mp4")} {
		b.Open(u)
		b.WaitFor(`document.querySelector("video") !== null`)
		b.WaitFor(`document.querySelector("video").readyState >= HTMLMediaElement.HAVE_CURRENT_DATA`)
	}
}

// docs/web-design.md §2.7: every text reads at 4.5:1 or better, on paper
// and dimmed alike. A disabled button is the one exception WCAG allows.
func TestEveryTextIsReadableInBothSchemes(t *testing.T) {
	f := newFixture(t, "Filme/Mountain Hike", "Sintel")
	f.opts.Quit = func() {}
	f.opts.ShowTray = func(bool) {}
	f.opts.System = &fakeSystem{state: SystemState{CanLinks: true, CanAutostart: true, Note: "A note."}}
	f.start()
	f.s.st.Add(status.Notice{Kind: status.Gap, Title: "Tears of Steel", Percent: 37})
	f.s.st.Stand("mount", status.Notice{Kind: status.Mount, Folder: "/volume1/us3", Err: errors.New("gone")})
	f.news.RejectAuth(481, "Authentication failed")
	b := startBrowser(t)
	for _, scheme := range []string{"light", "dark"} {
		b.Scheme(scheme)
		for _, page := range []string{"/", "/status", "/library/rename?path=Sintel.mkv", "/settings"} {
			b.Open(f.srv.URL + page)
			b.WaitFor(browsertest.FontsLoaded)
			if bad := b.LowContrast(); bad != "" {
				t.Errorf("%s (%s): below 4.5:1\n%s", page, scheme, bad)
			}
		}
		// The page left open is /settings: a failed test and a refused form
		// put their answers on the card.
		b.Fill(`#news input[name="user"]`, "viewer")
		b.Fill(`#news input[name="password"]`, "wrong")
		b.Click(`#news button[value="test"]`)
		b.WaitFor(`document.querySelector('#news [data-answer="login"]')`)
		if bad := b.LowContrast(); bad != "" {
			t.Errorf("/settings, a failed test (%s): below 4.5:1\n%s", scheme, bad)
		}
		b.Fill(`#news input[name="port"]`, "0")
		b.Click(`#news button[value="test"]`)
		b.WaitFor(`document.querySelector('#news [data-error]')`)
		if bad := b.LowContrast(); bad != "" {
			t.Errorf("/settings, a refused form (%s): below 4.5:1\n%s", scheme, bad)
		}
	}
}

// Review focus: the bar, the pill and the rows wrap on a phone instead of
// pushing the page sideways. No password, so the pill is there.
func TestPagesDoNotScrollSidewaysOnAPhone(t *testing.T) {
	f := newFixture(t, "Filme/Mountain Hike", "Sintel")
	f.s.st.Add(status.Notice{Kind: status.Gap, Title: "Tears of Steel", Percent: 37})
	f.s.st.Stand("mount", status.Notice{Kind: status.Mount, Folder: "/volume1/us3", Err: errors.New("gone")})
	b := startBrowser(t)
	b.Call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 375, "height": 800, "deviceScaleFactor": 2, "mobile": true}, nil)
	for _, page := range []string{"/", "/status"} {
		b.Open(f.srv.URL + page)
		b.WaitFor(browsertest.FontsLoaded)
		if !b.Truth(`document.querySelector(".notice-open")`) {
			t.Fatalf("%s: no pill without a password", page)
		}
		var w int
		b.Eval(`document.documentElement.scrollWidth`, &w)
		if w > 375 {
			t.Errorf("%s: the page is %d px wide on a 375 px phone", page, w)
		}
	}
}

// The sign is only a hint; the server still reads the whole link.
func TestALinkIsRecognisedWhilePasting(t *testing.T) {
	f := newFixture(t)
	b := startBrowser(t)
	b.Open(f.srv.URL + "/")
	if !b.Truth(`document.querySelector("[data-recognised]").closest('[aria-live="polite"]')`) {
		t.Error("the sign is not in a live region; a screen reader would not hear it")
	}
	shown := `document.querySelector("[data-recognised]").offsetParent !== null`
	for _, c := range []struct {
		link string
		want bool
	}{
		{f.newLink("Tears of Steel").String(), true},
		{"nzblnk:?t=x&h=abc", false},
		{"", false},
	} {
		b.Fill("#link", c.link)
		if got := b.Truth(shown); got != c.want {
			t.Errorf("link %q: recognised %v, want %v", c.link, got, c.want)
		}
	}
}

// Review focus: a long title wraps inside its row instead of pushing the
// buttons out of the card.
func TestALongTitleStaysInsideItsRow(t *testing.T) {
	f := newFixture(t, strings.Repeat("x", 120))
	b := startBrowser(t)
	for _, width := range []int{1280, 375} {
		b.Call("Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": 800, "deviceScaleFactor": 1, "mobile": width < 400}, nil)
		b.Open(f.srv.URL + "/")
		b.WaitFor(browsertest.FontsLoaded)
		if !b.Truth(`(() => {
			const card = document.querySelector(".card.list").getBoundingClientRect();
			const remove = document.querySelector('li.entry a[href^="/library/remove"]').getBoundingClientRect();
			return remove.right <= card.right && remove.left >= card.left;
		})()`) {
			t.Errorf("at %d px the remove button leaves the card", width)
		}
	}
}

// Review focus: an idle chart shows a baseline, not an empty box; a folded
// last folder keeps the card's rounded bottom.
func TestEmptyAndFoldedStillShowTheirEdges(t *testing.T) {
	f := newFixture(t, "Filme/Mountain Hike")
	b := startBrowser(t)
	b.Open(f.srv.URL + "/status")
	var h float64
	b.Eval(`Math.min(...[...document.querySelectorAll("#bars i")].map((i) => i.getBoundingClientRect().height))`, &h)
	if h < 3 {
		t.Errorf("an idle bar is %.1f px high", h)
	}
	b.Open(f.srv.URL + "/")
	b.Eval(`document.querySelectorAll(".list > .tree > li:last-child > details").forEach((d) => d.open = false)`, nil)
	if r := b.Text(`getComputedStyle(document.querySelector(".list > .tree > li:last-child > details > .group")).borderBottomLeftRadius`); r != "20px" {
		t.Errorf("the folded last folder has a bottom corner of %q", r)
	}
}
