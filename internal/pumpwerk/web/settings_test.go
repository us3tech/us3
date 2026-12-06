package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/shared/desktop"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/webui"
	"github.com/us3tech/us3/internal/shared/webui/auth"
)

func (f *fixture) conf() string {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.dir, "pmpwrk.conf"))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

// serverForm is the server card as loaded, password field empty.
func (f *fixture) serverForm() url.Values {
	return url.Values{"posthost": {"127.0.0.1"}, "readhost": {"127.0.0.1"}, "port": {f.port},
		"connections": {"1"}, "group": {"alt.binaries.test"}, "user": {"poster"}, "password": {""}, "action": {"save"}}
}

func with(v url.Values, kv ...string) url.Values {
	out := url.Values{}
	for k, vs := range v {
		out[k] = append([]string(nil), vs...)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out.Set(kv[i], kv[i+1])
	}
	return out
}

func TestSavingTheServerCardChangesOnlyItsLine(t *testing.T) {
	f := newFixture(t, scene{})
	before := f.conf()
	resp := call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "connections", "4"))
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("%d: %s", resp.StatusCode, body(t, resp))
	}
	if want := strings.Replace(before, "Server.Connections = 1", "Server.Connections = 4", 1); f.conf() != want {
		t.Errorf("pmpwrk.conf:\n%s", f.conf())
	}
	if f.d.Config().Server.Connections != 4 {
		t.Error("the change is not in force")
	}
}

func TestAChangedHostWantsThePasswordAgain(t *testing.T) {
	f := newFixture(t, scene{})
	before := f.conf()
	resp := call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "posthost", "evil.example.invalid"), en...)
	if page := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, `data-error="password-again"`) {
		t.Fatalf("%d, want the password asked for again", resp.StatusCode)
	}
	if f.conf() != before {
		t.Error("the file changed")
	}
	resp = call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "posthost", "evil.example.invalid", "password", "new-secret"))
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("with the password: %d", resp.StatusCode)
	}
	if c := f.conf(); !strings.Contains(c, "Server.PostHost    = evil.example.invalid") || !strings.Contains(c, "Server.Pass = new-secret") {
		t.Errorf("pmpwrk.conf:\n%s", c)
	}
}

func TestTestConnectionDialsWithTheFormAndWritesNothing(t *testing.T) {
	f := newFixture(t, scene{})
	before := f.conf()
	f.news.RejectAuth(481, "Authentication failed")
	page := body(t, call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "action", "test", "password", "typed-secret"), en...))
	if !strings.Contains(page, `data-answer="login"`) {
		t.Errorf("no login answer:\n%s", page)
	}
	f.news.RejectAuth(0, "")
	if page := body(t, call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "action", "test"), en...)); !strings.Contains(page, `data-answer="ok"`) {
		t.Error("the stored password does not connect")
	}
	if f.conf() != before {
		t.Error("testing wrote the file")
	}
}

func TestTestConnectionAnswersWithTheResultAlone(t *testing.T) {
	f := newFixture(t, scene{})
	before := f.conf()
	alone := []string{"Accept-Language", "en", "Accept", "application/json"}
	result := func(resp *http.Response) (webui.TestResult, string) {
		t.Helper()
		raw := body(t, resp)
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("content type %q, want JSON:\n%s", ct, raw)
		}
		var res webui.TestResult
		if err := json.Unmarshal([]byte(raw), &res); err != nil {
			t.Fatalf("%v:\n%s", err, raw)
		}
		return res, raw
	}
	f.news.RejectAuth(481, "Authentication failed")
	resp := call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "action", "test", "password", "typed-secret"), alone...)
	res, raw := result(resp)
	if resp.StatusCode != http.StatusOK || res.Answer != "login" || res.Error != "" || res.Text == "" {
		t.Errorf("%d %+v", resp.StatusCode, res)
	}
	if strings.Contains(raw, "typed-secret") || strings.Contains(raw, "secret") {
		t.Error("the result carries a password")
	}
	f.news.RejectAuth(0, "")
	if res, _ := result(call(t, f.h, "POST", "/settings/second", with(f.secondForm(), "action", "test", "secondhost", "127.0.0.1", "secondport", f.port, "seconduser", "poster", "secondpassword", "secret"), alone...)); res.Answer != "ok" {
		t.Errorf("the second card: %+v", res)
	}
	// A form refused before dialling is the card's error, alone too.
	resp = call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "action", "test", "port", "0", "password", "typed-secret"), alone...)
	if res, _ := result(resp); resp.StatusCode != http.StatusUnprocessableEntity || res.Error != "invalid" || res.Answer != "" || res.Text == "" {
		t.Errorf("a refused form: %d %+v", resp.StatusCode, res)
	}
	resp = call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "action", "test", "user", "other"), alone...)
	if res, _ := result(resp); resp.StatusCode != http.StatusUnprocessableEntity || res.Error != "password-again" {
		t.Errorf("a changed user without a password: %d %+v", resp.StatusCode, res)
	}
	if f.conf() != before {
		t.Error("testing wrote the file")
	}
	// Saving still answers as the page does: only a test is sent alone.
	if resp := call(t, f.h, "POST", "/settings/server", f.serverForm(), alone...); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("saving answered %d", resp.StatusCode)
	}
}

func TestTestConnectionQuotesNoCredentials(t *testing.T) {
	f := newFixture(t, scene{})
	f.news.RejectAuth(481, "Authentication failed")
	page := body(t, call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "action", "test", "password", "typed-secret"), en...))
	for _, secret := range []string{"typed-secret", `value="secret"`} {
		if strings.Contains(page, secret) {
			t.Errorf("the page shows %s", secret)
		}
	}
}

func TestLockedValuesShowRawAndNeverASecret(t *testing.T) {
	t.Setenv("US3_ACCESS", "reader:topsecret")
	t.Setenv("PMPWRK_TOKEN", "token-from-the-environment")
	conf := strings.NewReplacer(
		"Server.User = poster\nServer.Pass = secret\n", "Server.Access = ${US3_ACCESS}\n",
		"Api.Token = test-api-token", "Api.Token = ${PMPWRK_TOKEN}").Replace(baseConf)
	f := newFixture(t, scene{conf: conf})
	page := body(t, call(t, f.h, "GET", "/settings", nil, en...))
	for _, want := range []string{"${US3_ACCESS}", "${PMPWRK_TOKEN}", "${MainDir}/in", filepath.Join(f.dir, "in"), "From the environment."} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not show %q", want)
		}
	}
	for _, secret := range []string{"topsecret", "token-from-the-environment"} {
		if strings.Contains(page, secret) {
			t.Errorf("the page shows %q", secret)
		}
	}
	if strings.Contains(page, `name="indir"`) || strings.Contains(page, `action="/settings/token"`) {
		t.Error("a locked value has an input or a button")
	}
	if resp := call(t, f.h, "GET", "/api/status", nil, "Authorization", "Bearer token-from-the-environment"); resp.StatusCode != http.StatusOK {
		t.Errorf("the token from the environment: %d", resp.StatusCode)
	}
}

func TestAHandEditStopsTheSave(t *testing.T) {
	f := newFixture(t, scene{})
	edited := f.conf() + "# by hand\n"
	os.WriteFile(filepath.Join(f.dir, "pmpwrk.conf"), []byte(edited), 0o600)
	resp := call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "connections", "4"), en...)
	if page := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, `data-error="handedit"`) {
		t.Fatalf("%d", resp.StatusCode)
	}
	if f.conf() != edited {
		t.Error("the hand edit was overwritten")
	}
}

func TestTwoSavesInARow(t *testing.T) {
	f := newFixture(t, scene{})
	for _, n := range []string{"4", "5"} {
		if resp := call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "connections", n)); resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("save to %s: %d %s", n, resp.StatusCode, body(t, resp))
		}
	}
	if !strings.Contains(f.conf(), "Server.Connections = 5") {
		t.Error("the second save is missing")
	}
}

func TestAnInvalidValueStandsAtItsCard(t *testing.T) {
	f := newFixture(t, scene{})
	resp := call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "port", "0"), en...)
	page := body(t, resp)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, "Port must be between 1 and 65535.") {
		t.Fatalf("%d", resp.StatusCode)
	}
	card := page[strings.Index(page, `id="server"`):]
	card = card[:strings.Index(card, "</form>")]
	if !strings.Contains(card, `data-error="invalid"`) {
		t.Error("the error is not at the server card")
	}
}

func TestTheDoneDirectoryMustDifferFromTheSource(t *testing.T) {
	conf := strings.NewReplacer("InDir    = ${MainDir}/in", "InDir    = $DIR/in", "DoneDir  = ${MainDir}/done", "DoneDir  = $DIR/done").Replace(baseConf)
	f := newFixture(t, scene{conf: conf})
	in := filepath.Join(f.dir, "in")
	form := url.Values{"maindir": {f.dir}, "indir": {in}, "donedir": {in}, "settle": {"0"}}
	resp := call(t, f.h, "POST", "/settings/source", form, en...)
	if page := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, "Done directory must differ from the source directory.") {
		t.Fatalf("%d", resp.StatusCode)
	}
}

func TestTheModeSwitchSavesAsItChanges(t *testing.T) {
	f := newFixture(t, scene{})
	// What the card sends while its directories are derived, so locked.
	form := url.Values{"settle": {"0"}, "auto": {"on"}}
	if resp := call(t, f.h, "POST", "/settings/source", form); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("%d %s", resp.StatusCode, body(t, resp))
	}
	if f.d.Config().Watch.Mode != config.ModeAuto || !strings.Contains(f.conf(), "Watch.Mode          = auto") {
		t.Error("the switch did not save")
	}
}

func TestANewTokenAppliesAtOnce(t *testing.T) {
	f := newFixture(t, scene{})
	call(t, f.h, "POST", "/settings/token", url.Values{})
	c, _, err := config.Load(filepath.Join(f.dir, "pmpwrk.conf"))
	if err != nil || c.Api.Token == "test-api-token" {
		t.Fatalf("token %q, %v", c.Api.Token, err)
	}
	if resp := call(t, f.h, "GET", "/api/status", nil, "Authorization", "Bearer test-api-token"); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("the old token: %d", resp.StatusCode)
	}
	if resp := call(t, f.h, "GET", "/api/status", nil, "Authorization", "Bearer "+c.Api.Token); resp.StatusCode != http.StatusOK {
		t.Errorf("the new token: %d", resp.StatusCode)
	}
}

func TestSettingAPasswordProtectsThePagesAtOnce(t *testing.T) {
	f := newFixture(t, scene{})
	resp := call(t, f.h, "POST", "/settings/password", url.Values{"action": {"set"}, "new": {"pw"}, "again": {"pw"}})
	var session *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "pmpwrk_session" && c.MaxAge >= 0 {
			session = c
		}
	}
	if resp.StatusCode != http.StatusSeeOther || session == nil {
		t.Fatalf("%d, cookie %v", resp.StatusCode, session)
	}
	if !strings.Contains(f.conf(), "Web.Password = $argon2id$") {
		t.Error("the hash is not in the file")
	}
	if resp := call(t, f.h, "GET", "/", nil); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("without the session: %d", resp.StatusCode)
	}
	if resp := call(t, f.h, "GET", "/", nil, "Cookie", "pmpwrk_session="+session.Value); resp.StatusCode != http.StatusOK {
		t.Errorf("with the session: %d", resp.StatusCode)
	}
}

func TestTheLanguageApplies(t *testing.T) {
	f := newFixture(t, scene{})
	call(t, f.h, "POST", "/settings/language", url.Values{"lang": {"de"}})
	if page := body(t, call(t, f.h, "GET", "/", nil, en...)); !strings.Contains(page, `<html lang="de">`) {
		t.Error("the pages do not speak German")
	}
	if !strings.Contains(f.conf(), "Web.Language = de") {
		t.Error("the language is not in the file")
	}
}

func TestQuitAnswersAndQuits(t *testing.T) {
	f := newFixture(t, scene{quit: true})
	resp := call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"quit"}}, en...)
	if page := body(t, resp); !strings.Contains(page, "pmpwrk has quit.") {
		t.Errorf("%d", resp.StatusCode)
	}
	for i := 0; i < 100 && f.quits.Load() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if f.quits.Load() != 1 {
		t.Error("Quit was not called")
	}
	g := newFixture(t, scene{})
	if resp := call(t, g.h, "POST", "/settings/desktop", url.Values{"action": {"quit"}}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("without Quit: %d", resp.StatusCode)
	}
}

func TestTheTestNotificationButtonSends(t *testing.T) {
	sent := 0
	f := newFixture(t, scene{notify: func() error { sent++; return nil }})
	if page := body(t, call(t, f.h, "GET", "/settings", nil, en...)); !strings.Contains(page, `value="notify"`) {
		t.Error("no notify button")
	}
	resp := call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"notify"}}, en...)
	if resp.StatusCode != http.StatusSeeOther || sent != 1 || !strings.Contains(resp.Header.Get("Location"), "done=notified") {
		t.Fatalf("status %d, sent %d, location %q", resp.StatusCode, sent, resp.Header.Get("Location"))
	}
	if page := body(t, call(t, f.h, "GET", "/settings?done=notified", nil, en...)); !strings.Contains(page, "A test notification is on its way.") {
		t.Error("no flash")
	}
}

func TestADeniedTestNotificationSaysSo(t *testing.T) {
	f := newFixture(t, scene{notify: func() error { return desktop.ErrNotifyDenied }})
	resp := call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"notify"}}, en...)
	if page := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, "System Settings under Notifications") {
		t.Errorf("%d: no hint in %q", resp.StatusCode, page)
	}
}

func TestATimedOutTestNotificationSaysSo(t *testing.T) {
	f := newFixture(t, scene{notify: func() error { return desktop.ErrNotifyTimeout }})
	page := body(t, call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"notify"}}, en...))
	if !strings.Contains(page, "gave no answer to the test notification within a few seconds.") {
		t.Errorf("no timeout sentence in %q", page)
	}
}

func TestAFailedTestNotificationShowsItsError(t *testing.T) {
	f := newFixture(t, scene{notify: func() error { return errors.New("boom") }})
	page := body(t, call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"notify"}}, en...))
	if !strings.Contains(page, "The notification could not be sent: boom.") {
		t.Errorf("no error in %q", page)
	}
}

func TestATestNotificationErrorShowsOnlyItsFirstLine(t *testing.T) {
	f := newFixture(t, scene{notify: func() error { return errors.New("first problem.\n  at line 2\nmore") }})
	page := body(t, call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"notify"}}, en...))
	if !strings.Contains(page, "could not be sent: first problem.") || strings.Contains(page, "at line 2") {
		t.Errorf("not cut to one line: %q", page)
	}
}

func TestNoNotifierNoButton(t *testing.T) {
	f := newFixture(t, scene{quit: true})
	if page := body(t, call(t, f.h, "GET", "/settings", nil, en...)); strings.Contains(page, `value="notify"`) {
		t.Error("a notify button without TestNotify")
	}
	if resp := call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"notify"}}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("without TestNotify: %d", resp.StatusCode)
	}
}

// A server that repeats what it was sent must not get it onto the page
// either: its line is quoted, the credentials are not
// (docs/pumpwerk-ui-design.md §3).
func TestAnEchoedPasswordIsNotQuoted(t *testing.T) {
	f := newFixture(t, scene{})
	f.news.RejectAuth(400, "typed-secret is not welcome")
	page := body(t, call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "action", "test", "password", "typed-secret"), en...))
	if !strings.Contains(page, `data-answer="other"`) || !strings.Contains(page, "is not welcome") {
		t.Fatalf("the answer is not quoted:\n%s", page)
	}
	if strings.Contains(page, "typed-secret") {
		t.Error("the page shows the typed password")
	}
}

// A non-secret value from the environment shows what it comes to; an
// unset name is not presented as a value the environment supplied.
func TestEnvironmentValuesShowWhatTheyComeTo(t *testing.T) {
	t.Setenv("PMPWRK_GROUP", "alt.binaries.example")
	conf := strings.NewReplacer(
		"Upload.Group     = alt.binaries.test", "Upload.Group     = ${PMPWRK_GROUP}",
		"Server.User = poster\nServer.Pass = secret\n", "Server.Access = ${PMPWRK_SURELY_UNSET}\n").Replace(baseConf)
	f := newFixture(t, scene{conf: conf})
	page := body(t, call(t, f.h, "GET", "/settings", nil, en...))
	if !strings.Contains(page, "alt.binaries.example") {
		t.Error("the group's value from the environment is not shown")
	}
	access := page[strings.Index(page, "${PMPWRK_SURELY_UNSET}"):]
	access = access[:strings.Index(access, "</div>")]
	if strings.Contains(access, "From the environment.") || !strings.Contains(access, "Not set in the environment.") {
		t.Errorf("an unset name reads as set:\n%s", access)
	}
}

// docs/pumpwerk-ui-design.md §3: one rule for every locked value — a
// locked switch shows its text instead of a switch, a locked shared card
// its controls disabled.
func TestLockedSwitchesAndCards(t *testing.T) {
	t.Setenv("PMPWRK_MODE", "auto")
	t.Setenv("PMPWRK_LANG", "de")
	conf := strings.Replace(baseConf, "Watch.Mode          = manual", "Watch.Mode          = ${PMPWRK_MODE}", 1) +
		"Aftercare.AutoRepost = ${Watch.Mode}\nWeb.Language = ${PMPWRK_LANG}\n"
	f := newFixture(t, scene{conf: conf})
	page := body(t, call(t, f.h, "GET", "/settings", nil, en...))
	for _, gone := range []string{`name="auto"`, `name="autorepost"`} {
		if strings.Contains(page, gone) {
			t.Errorf("a locked switch has its input %s", gone)
		}
	}
	for _, want := range []string{"${PMPWRK_MODE}", "${Watch.Mode}", "${PMPWRK_LANG}", `name="autorescue"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not show %s", want)
		}
	}
	if !strings.Contains(page, `<fieldset class="locked-card" disabled><form class="card" id="language"`) {
		t.Error("the locked language card is not disabled")
	}
	before := f.conf()
	resp := call(t, f.h, "POST", "/settings/language", url.Values{"lang": {"en"}}, en...)
	if page := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, `data-error="invalid"`) {
		t.Errorf("a locked language saved: %d", resp.StatusCode)
	}
	resp = call(t, f.h, "POST", "/settings/source", url.Values{"settle": {"0"}}, en...)
	if resp.StatusCode != http.StatusSeeOther || f.conf() != before {
		t.Errorf("the source card without its locked switch: %d, file changed %v", resp.StatusCode, f.conf() != before)
	}
}

// With the login from the environment the stored password cannot be typed
// again, so a host cannot change on the page: the login would go to it
// (docs/web-design.md §6.1).
func TestALockedLoginKeepsTheHosts(t *testing.T) {
	t.Setenv("US3_ACCESS", "reader:topsecret")
	conf := strings.Replace(baseConf, "Server.User = poster\nServer.Pass = secret\n", "Server.Access = ${US3_ACCESS}\n", 1)
	f := newFixture(t, scene{conf: conf})
	before := f.conf()
	form := with(f.serverForm(), "readhost", "evil.example.invalid")
	form.Del("user")
	form.Del("password")
	for _, action := range []string{"save", "test"} {
		resp := call(t, f.h, "POST", "/settings/server", with(form, "action", action), en...)
		if page := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, `data-error="login-locked"`) {
			t.Errorf("%s: %d, want the change refused", action, resp.StatusCode)
		}
	}
	if f.conf() != before {
		t.Error("the file changed")
	}
	if resp := call(t, f.h, "POST", "/settings/server", with(form, "readhost", "127.0.0.1", "connections", "3")); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("an unchanged host: %d", resp.StatusCode)
	}
	if !strings.Contains(f.conf(), "Server.Access = ${US3_ACCESS}") {
		t.Error("the locked login was rewritten")
	}
}

// The hosts a locked login holds are shown, not offered as inputs a save
// would refuse.
func TestALockedLoginShowsTheHostsReadOnly(t *testing.T) {
	t.Setenv("US3_ACCESS", "reader:topsecret")
	t.Setenv("SECOND_ACCESS", "blockuser:blocksecret")
	conf := strings.Replace(baseConf, "Server.User = poster\nServer.Pass = secret\n", "Server.Access = ${US3_ACCESS}\n", 1) +
		"Second.Check = yes\nSecond.Host = 127.0.0.1\nSecond.Access = ${SECOND_ACCESS}\n"
	f := newFixture(t, scene{conf: conf})
	page := body(t, call(t, f.h, "GET", "/settings", nil, en...))
	server, second := cardOf(t, page, "server"), cardOf(t, page, "second")
	for _, c := range []struct{ card, input string }{{server, "posthost"}, {server, "readhost"}, {second, "secondhost"}} {
		if strings.Contains(c.card, `name="`+c.input+`"`) {
			t.Errorf("%s is an input under a locked login", c.input)
		}
	}
	for _, c := range []struct{ card, input string }{{server, "port"}, {server, "connections"}, {second, "secondport"}} {
		if !strings.Contains(c.card, `name="`+c.input+`"`) {
			t.Errorf("%s is no longer an input", c.input)
		}
	}
	if !strings.Contains(second, "<code>127.0.0.1</code>") || !strings.Contains(server, "tied to the login") {
		t.Errorf("the held hosts are not shown:\n%s\n%s", server, second)
	}
}

func TestALockedPasswordCannotChangeOnThePage(t *testing.T) {
	hash, err := auth.Hash("pw")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PMPWRK_PW", hash)
	f := newFixture(t, scene{conf: baseConf + "Web.Password = ${PMPWRK_PW}\n"})
	var session string
	for _, c := range call(t, f.h, "POST", "/login", url.Values{"password": {"pw"}, "next": {"/"}}).Cookies() {
		if c.Name == "pmpwrk_session" {
			session = "pmpwrk_session=" + c.Value
		}
	}
	page := body(t, call(t, f.h, "GET", "/settings", nil, "Accept-Language", "en", "Cookie", session))
	if !strings.Contains(page, `<fieldset class="locked-card" disabled><form class="card" id="protection"`) || !strings.Contains(page, "${PMPWRK_PW}") {
		t.Error("the locked password card is not disabled or its text not shown")
	}
	if strings.Contains(page, hash) {
		t.Error("the page shows the hash")
	}
	before := f.conf()
	resp := call(t, f.h, "POST", "/settings/password", url.Values{"action": {"remove"}, "current": {"pw"}}, "Accept-Language", "en", "Cookie", session)
	if page := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, `data-error="invalid"`) || f.conf() != before {
		t.Errorf("a locked password changed: %d", resp.StatusCode)
	}
}

func noLoginConf() string {
	return strings.ReplaceAll(strings.ReplaceAll(baseConf, "Server.User = poster\n", ""), "Server.Pass = secret\n", "")
}

func TestSaveWithAUserButNoPasswordIsRefused(t *testing.T) {
	f := newFixture(t, scene{conf: noLoginConf()})
	before := f.conf()
	resp := call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "action", "test"), en...)
	if !strings.Contains(body(t, resp), `data-answer="ok"`) {
		t.Fatalf("test connection: %d", resp.StatusCode)
	}
	resp = call(t, f.h, "POST", "/settings/server", f.serverForm(), en...)
	if page := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, `data-error="password-missing"`) {
		t.Fatalf("%d, want the password asked for", resp.StatusCode)
	}
	if f.conf() != before {
		t.Error("the file changed")
	}
	resp = call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "password", "pw"))
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(f.conf(), "Server.Pass = pw") {
		t.Errorf("with the password: %d\n%s", resp.StatusCode, f.conf())
	}
}

func TestSaveWithoutUserAndPasswordIsAllowed(t *testing.T) {
	f := newFixture(t, scene{conf: noLoginConf()})
	resp := call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "user", "", "connections", "3"))
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("%d: %s", resp.StatusCode, body(t, resp))
	}
	if f.d.Config().Server.Connections != 3 {
		t.Error("the change is not in force")
	}
}

func TestStoredPasswordSurvivesAPortChange(t *testing.T) {
	f := newFixture(t, scene{})
	resp := call(t, f.h, "POST", "/settings/server", with(f.serverForm(), "connections", "2"))
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(f.conf(), "Server.Pass = secret") {
		t.Errorf("%d\n%s", resp.StatusCode, f.conf())
	}
}

func (f *fixture) trayCalls() []bool {
	f.traysMu.Lock()
	defer f.traysMu.Unlock()
	return append([]bool(nil), f.trays...)
}

// Without ShowTray the page has no tray checkbox.
func TestTheTraySwitchNeedsATray(t *testing.T) {
	f := newFixture(t, scene{quit: true})
	if page := body(t, call(t, f.h, "GET", "/settings", nil, en...)); strings.Contains(page, `name="tray"`) {
		t.Error("the tray switch is on the page without ShowTray")
	}
	g := newFixture(t, scene{tray: true})
	if page := body(t, call(t, g.h, "GET", "/settings", nil, en...)); !strings.Contains(page, `name="tray"`) {
		t.Error("the tray switch is missing with ShowTray")
	}
}

// Saving without the checkbox turns the tray off: file, callback, redirect.
func TestTheTraySwitchSavesAndShows(t *testing.T) {
	f := newFixture(t, scene{tray: true})
	resp := call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"save"}}, en...)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/settings?done=saved#desktop" {
		t.Errorf("%d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if !strings.Contains(f.conf(), "Desktop.Tray = no") {
		t.Errorf("the file does not say no:\n%s", f.conf())
	}
	if got := f.trayCalls(); len(got) != 1 || got[0] {
		t.Errorf("ShowTray calls: %v", got)
	}
}

// A Desktop.Tray written with ${…} cannot be saved from the page.
func TestALockedTraySwitchRefusesToSave(t *testing.T) {
	t.Setenv("TRAY_SWITCH_FOR_TEST", "yes")
	f := newFixture(t, scene{tray: true, conf: baseConf + "Desktop.Tray = ${TRAY_SWITCH_FOR_TEST}\n"})
	resp := call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"save"}}, en...)
	if page := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, `data-error="invalid"`) {
		t.Errorf("%d %s", resp.StatusCode, page)
	}
	if got := f.trayCalls(); len(got) != 0 {
		t.Errorf("ShowTray called: %v", got)
	}
}

// Quit keeps working when the tray switch is on the card too.
func TestQuitStillWorksBesideTheTraySwitch(t *testing.T) {
	f := newFixture(t, scene{quit: true, tray: true})
	call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"quit"}}, en...)
	for i := 0; i < 100 && f.quits.Load() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if f.quits.Load() != 1 {
		t.Error("Quit was not called")
	}
	if got := f.trayCalls(); len(got) != 0 {
		t.Errorf("ShowTray called by quit: %v", got)
	}
}

// The start-at-login switch is on the page only with Autostart, and shows
// what the system says.
func TestTheAutostartSwitchNeedsAutostart(t *testing.T) {
	f := newFixture(t, scene{quit: true})
	if page := body(t, call(t, f.h, "GET", "/settings", nil, en...)); strings.Contains(page, `name="autostart"`) {
		t.Error("the autostart switch is on the page without Autostart")
	}
	g := newFixture(t, scene{start: true})
	g.start.on = true
	page := body(t, call(t, g.h, "GET", "/settings", nil, en...))
	if !strings.Contains(page, `name="autostart" checked> Start pmpwrk when I log in`) {
		t.Errorf("the autostart switch is missing or off:\n%s", page)
	}
	if !strings.Contains(page, `id="desktop"`) {
		t.Error("the card is not shown for the autostart switch alone")
	}
	de := body(t, call(t, g.h, "GET", "/settings", nil, "Accept-Language", "de"))
	if !strings.Contains(de, "pmpwrk bei der Anmeldung starten") {
		t.Error("the German label is missing")
	}
}

// Saving the card sets the switch from the form, beside the tray.
func TestTheAutostartSwitchSaves(t *testing.T) {
	f := newFixture(t, scene{start: true, tray: true})
	for _, form := range []url.Values{
		{"action": {"save"}, "autostart": {"on"}},
		{"action": {"save"}},
	} {
		resp := call(t, f.h, "POST", "/settings/desktop", form, en...)
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/settings?done=saved#desktop" {
			t.Errorf("%d to %q", resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if got := f.start.calls(); !slices.Equal(got, []bool{true, false}) {
		t.Errorf("Set calls: %v", got)
	}
	if got := f.trayCalls(); len(got) != 2 {
		t.Errorf("ShowTray calls: %v", got)
	}
	g := newFixture(t, scene{start: true})
	before := g.conf()
	call(t, g.h, "POST", "/settings/desktop", url.Values{"action": {"save"}, "autostart": {"on"}}, en...)
	if got := g.start.calls(); !slices.Equal(got, []bool{true}) {
		t.Errorf("without a tray, Set calls: %v", got)
	}
	if g.conf() != before {
		t.Errorf("the file changed without a tray:\n%s", g.conf())
	}
}

// A tray-only change posts the autostart box as it was: Set is not called.
func TestAnUnchangedAutostartSwitchIsNotSet(t *testing.T) {
	f := newFixture(t, scene{start: true, tray: true})
	f.start.on = true
	call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"save"}, "autostart": {"on"}}, en...)
	f.start.on = false
	call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"save"}}, en...)
	if got := f.start.calls(); len(got) != 0 {
		t.Errorf("Set calls: %v", got)
	}
	if got := f.trayCalls(); len(got) != 2 {
		t.Errorf("ShowTray calls: %v", got)
	}
}

// A failed Set shows at the card, in a whole sentence.
func TestAFailedAutostartShowsAtTheCard(t *testing.T) {
	f := newFixture(t, scene{start: true})
	f.start.fail = errors.New("reg.exe: access denied.")
	resp := call(t, f.h, "POST", "/settings/desktop", url.Values{"action": {"save"}, "autostart": {"on"}}, en...)
	page := body(t, resp)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, "This could not be changed: reg.exe: access denied.") {
		t.Errorf("%d %s", resp.StatusCode, page)
	}
}

// /log exists only with a LogPath, as does the link to it.
func TestTheLogNeedsALogPath(t *testing.T) {
	f := newFixture(t, scene{})
	if resp := call(t, f.h, "GET", "/log", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("without LogPath: %d", resp.StatusCode)
	}
	if page := body(t, call(t, f.h, "GET", "/", nil, en...)); strings.Contains(page, `href="/log"`) {
		t.Error("link without LogPath")
	}
	g := newFixture(t, scene{log: "level=INFO msg=hello\n"})
	resp := call(t, g.h, "GET", "/log", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/plain; charset=utf-8" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("%d %v", resp.StatusCode, resp.Header)
	}
	if got := body(t, resp); got != "level=INFO msg=hello\n" {
		t.Errorf("body %q", got)
	}
	if page := body(t, call(t, g.h, "GET", "/", nil, en...)); !strings.Contains(page, `href="/log"`) {
		t.Error("no link with LogPath")
	}
}

// cardOf is the form with id on a rendered settings page.
func cardOf(t *testing.T, page, id string) string {
	t.Helper()
	i := strings.Index(page, `<form class="card" id="`+id+`"`)
	if i < 0 {
		t.Fatalf("no card %s:\n%s", id, page)
	}
	page = page[i:]
	return page[:strings.Index(page, "</form>")]
}

func serverCard(t *testing.T, page []byte) string { return cardOf(t, string(page), "server") }

// The server card shares its login with the second card; its HTML stays
// as the snapshots have it, in every state of the login.
func TestTheServerCardIsUnchangedByTheSharedLogin(t *testing.T) {
	t.Setenv("US3_ACCESS", "reader:topsecret")
	t.Setenv("PMPWRK_TOKEN", "token-from-the-environment")
	locked := strings.NewReplacer(
		"Server.User = poster\nServer.Pass = secret\n", "Server.Access = ${US3_ACCESS}\n",
		"Api.Token = test-api-token", "Api.Token = ${PMPWRK_TOKEN}").Replace(baseConf)
	for _, c := range []struct {
		snapshot, conf string
		form           func(f *fixture) url.Values
		reject         bool
	}{
		{snapshot: "settings.html"},
		{snapshot: "settings-error.html", form: func(f *fixture) url.Values { return with(f.serverForm(), "port", "0") }},
		{snapshot: "settings-answer.html", form: func(f *fixture) url.Values { return with(f.serverForm(), "action", "test") }, reject: true},
		{snapshot: "settings-desktop.html", conf: noLoginConf()},
		{snapshot: "settings-locked.html", conf: locked},
	} {
		f := newFixture(t, scene{conf: c.conf})
		if c.reject {
			f.news.RejectAuth(481, "Authentication failed")
		}
		resp := call(t, f.h, "GET", "/settings", nil, en...)
		if c.form != nil {
			resp = call(t, f.h, "POST", "/settings/server", c.form(f), en...)
		}
		got := serverCard(t, normalize(f, []byte(body(t, resp))))
		want, err := os.ReadFile(filepath.Join("testdata", "pages", c.snapshot))
		if err != nil {
			t.Fatal(err)
		}
		if w := serverCard(t, lf(want)); got != w {
			t.Errorf("%s: the server card changed: %s", c.snapshot, firstDifference([]byte(w), []byte(got)))
		}
	}
}

// secondForm is the second card filled in for 127.0.0.1, the fixture's
// news server.
func (f *fixture) secondForm() url.Values {
	return url.Values{"secondcheck": {"on"}, "secondhost": {"127.0.0.1"}, "secondport": {f.port},
		"secondconnections": {"2"}, "grace": {"36"}, "seconduser": {"reader"}, "secondpassword": {"read-secret"}, "action": {"save"}}
}

func TestTheSecondCardSavesItsKeys(t *testing.T) {
	f := newFixture(t, scene{conf: baseConf + "Second.Access = old:old-secret\n"})
	resp := call(t, f.h, "POST", "/settings/second", f.secondForm(), en...)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/settings?done=saved#second" {
		t.Fatalf("%d to %q: %s", resp.StatusCode, resp.Header.Get("Location"), body(t, resp))
	}
	c := f.conf()
	for _, want := range []string{"Second.Check = yes", "Second.Host = 127.0.0.1", "Second.Port = " + f.port,
		"Second.Connections = 2", "Second.GraceHours = 36", "Second.Access = reader:read-secret"} {
		if !strings.Contains(c, want) {
			t.Errorf("pmpwrk.conf lacks %q:\n%s", want, c)
		}
	}
	if s := f.d.Config().Second; !s.On() || s.Host != "127.0.0.1" || s.Connections != 2 || s.GraceHours != 36 {
		t.Errorf("not in force: %+v", s)
	}
	page := body(t, call(t, f.h, "GET", "/settings", nil, en...))
	if !strings.Contains(page, `id="second"`) || !strings.Contains(page, `name="secondcheck" checked`) || strings.Contains(page, "read-secret") {
		t.Errorf("the card does not show what was saved, or shows the password:\n%s", page)
	}
	resp = call(t, f.h, "POST", "/settings/second", with(f.secondForm(), "secondcheck", "", "secondpassword", ""))
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(f.conf(), "Second.Check = no") {
		t.Errorf("turning it off: %d\n%s", resp.StatusCode, f.conf())
	}
}

func TestTheSecondCardWantsAHostToTurnOn(t *testing.T) {
	f := newFixture(t, scene{})
	before := f.conf()
	resp := call(t, f.h, "POST", "/settings/second", with(f.secondForm(), "secondhost", ""), en...)
	page := body(t, resp)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, `data-error="host-missing"`) ||
		!strings.Contains(page, "Enter the second provider&#39;s host to turn the check on.") {
		t.Fatalf("%d, want the host asked for", resp.StatusCode)
	}
	if card := cardOf(t, page, "second"); !strings.Contains(card, `data-error="host-missing"`) {
		t.Error("the error is not at the second card")
	}
	if f.conf() != before {
		t.Error("the file changed")
	}
	if resp := call(t, f.h, "POST", "/settings/second", with(f.secondForm(), "secondhost", "", "secondcheck", "")); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("off without a host: %d", resp.StatusCode)
	}
}

func TestTheSecondCardTestsItsOwnHost(t *testing.T) {
	f := newFixture(t, scene{})
	before := f.conf()
	var dialed []config.ServerConfig
	f.s.o.Dial = func(s config.ServerConfig) (*nntp.Conn, error) {
		dialed = append(dialed, s)
		return plainDial(s)
	}
	f.news.RejectAuth(400, "read-secret is not welcome")
	page := body(t, call(t, f.h, "POST", "/settings/second", with(f.secondForm(), "action", "test"), en...))
	if len(dialed) != 1 || dialed[0].PostHost != "127.0.0.1" || dialed[0].Port != atoi(t, f.port) {
		t.Fatalf("dialed %+v", dialed)
	}
	if u, p := dialed[0].Credentials(); u != "reader" || p != "read-secret" {
		t.Errorf("dialed with %q/%q", u, p)
	}
	card := cardOf(t, page, "second")
	if !strings.Contains(card, `data-answer="other"`) || !strings.Contains(card, "is not welcome") {
		t.Errorf("the answer is not at the second card:\n%s", page)
	}
	if strings.Contains(page, "read-secret") {
		t.Error("the page shows the typed password")
	}
	server := serverCard(t, []byte(page))
	if strings.Contains(server, "data-answer") {
		t.Error("the answer stands at the server card too")
	}
	f.news.RejectAuth(0, "")
	f.s.o.Dial = func(s config.ServerConfig) (*nntp.Conn, error) {
		dialed = append(dialed, s)
		return plainDial(s)
	}
	dialed = nil
	call(t, f.h, "POST", "/settings/second", with(f.secondForm(), "action", "test", "secondhost", "localhost"), en...)
	if len(dialed) != 1 || dialed[0].PostHost != "localhost" {
		t.Errorf("dialed %+v, want the form's host", dialed)
	}
	if f.conf() != before {
		t.Error("testing wrote the file")
	}
}

func TestTestingWithoutAHostDialsNothing(t *testing.T) {
	f := newFixture(t, scene{})
	var dialed []config.ServerConfig
	f.s.o.Dial = func(s config.ServerConfig) (*nntp.Conn, error) {
		dialed = append(dialed, s)
		return plainDial(s)
	}
	for _, c := range []struct {
		path, card string
		form       url.Values
	}{
		{"/settings/server", "server", with(f.serverForm(), "action", "test", "posthost", " ", "password", "secret")},
		{"/settings/second", "second", with(f.secondForm(), "action", "test", "secondhost", "")},
	} {
		resp := call(t, f.h, "POST", c.path, c.form, en...)
		page := body(t, resp)
		if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(cardOf(t, page, c.card), `data-error="host-missing"`) ||
			!strings.Contains(page, "Enter the host first.") {
			t.Errorf("%s: %d, want the host asked for", c.card, resp.StatusCode)
		}
	}
	if len(dialed) != 0 {
		t.Errorf("dialed %+v", dialed)
	}
}

func atoi(t *testing.T, s string) int {
	t.Helper()
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// With the second login from the environment the card shows how it is
// written, never its value; what is not the host saves without a
// password, and a new host is refused as on the server card: the login
// would go to it (docs/web-design.md §6.1).
func TestALockedSecondAccessShowsTheRawLine(t *testing.T) {
	t.Setenv("SECOND_ACCESS", "blockuser:blocksecret")
	f := newFixture(t, scene{conf: baseConf + "Second.Check = yes\nSecond.Host = 127.0.0.1\nSecond.Access = ${SECOND_ACCESS}\n"})
	page := body(t, call(t, f.h, "GET", "/settings", nil, en...))
	card := cardOf(t, page, "second")
	if !strings.Contains(card, "${SECOND_ACCESS}") || !strings.Contains(card, "From the environment.") {
		t.Errorf("the raw line is not shown:\n%s", card)
	}
	for _, gone := range []string{"blocksecret", "blockuser", `name="seconduser"`, `name="secondpassword"`} {
		if strings.Contains(page, gone) {
			t.Errorf("the page shows %s", gone)
		}
	}
	form := f.secondForm()
	form.Del("seconduser")
	form.Del("secondpassword")
	before := f.conf()
	for _, action := range []string{"save", "test"} {
		resp := call(t, f.h, "POST", "/settings/second", with(form, "secondhost", "evil.example.invalid", "action", action), en...)
		if page := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, `data-error="login-locked"`) {
			t.Errorf("%s: %d, want the new host refused", action, resp.StatusCode)
		}
	}
	if f.conf() != before {
		t.Error("the file changed")
	}
	if resp := call(t, f.h, "POST", "/settings/second", with(form, "secondconnections", "3")); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("an unchanged host: %d %s", resp.StatusCode, body(t, resp))
	}
	c := f.conf()
	if !strings.Contains(c, "Second.Access = ${SECOND_ACCESS}") || !strings.Contains(c, "Second.Connections = 3") {
		t.Errorf("pmpwrk.conf:\n%s", c)
	}
}

func TestTheSecondPasswordIsAskedAgainForANewHost(t *testing.T) {
	f := newFixture(t, scene{conf: baseConf + "Second.Check = yes\nSecond.Host = 127.0.0.1\nSecond.User = reader\nSecond.Pass = read-secret\n"})
	before := f.conf()
	form := with(f.secondForm(), "secondpassword", "")
	resp := call(t, f.h, "POST", "/settings/second", with(form, "secondhost", "evil.example.invalid"), en...)
	if page := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, `data-error="password-again"`) {
		t.Fatalf("%d, want the password asked for again", resp.StatusCode)
	}
	if f.conf() != before {
		t.Error("the file changed")
	}
	if resp := call(t, f.h, "POST", "/settings/second", with(form, "grace", "48")); resp.StatusCode != http.StatusSeeOther ||
		!strings.Contains(f.conf(), "Second.Pass = read-secret") {
		t.Errorf("an unchanged host keeps the password: %d\n%s", resp.StatusCode, f.conf())
	}
	resp = call(t, f.h, "POST", "/settings/second", with(form, "secondhost", "evil.example.invalid", "secondpassword", "new-secret"))
	if c := f.conf(); resp.StatusCode != http.StatusSeeOther || !strings.Contains(c, "Second.Host = evil.example.invalid") || !strings.Contains(c, "Second.Pass = new-secret") {
		t.Errorf("with the password: %d\n%s", resp.StatusCode, c)
	}
}

// A host a written login holds but that is empty shows as not set, and the
// page that offers no input for it says where to set it, not to enter it.
func TestAnEmptyHeldHostPointsToTheFile(t *testing.T) {
	t.Setenv("SECOND_ACCESS", "blockuser:blocksecret")
	f := newFixture(t, scene{conf: baseConf + "Second.Check = no\nSecond.Host =\nSecond.Access = ${SECOND_ACCESS}\n"})
	card := cardOf(t, body(t, call(t, f.h, "GET", "/settings", nil, en...)), "second")
	if strings.Contains(card, `name="secondhost"`) || !strings.Contains(card, "(not set)") {
		t.Errorf("the empty held host is not shown as not set:\n%s", card)
	}
	form := f.secondForm()
	form.Del("secondhost")
	form.Del("seconduser")
	form.Del("secondpassword")
	for _, action := range []string{"save", "test"} {
		resp := call(t, f.h, "POST", "/settings/second", with(form, "action", action), en...)
		card := cardOf(t, body(t, resp), "second")
		if msg := hostMissing(card); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(msg, "pmpwrk.conf") || strings.Contains(msg, "Enter") {
			t.Errorf("%s: %d, want the file named:\n%s", action, resp.StatusCode, card)
		}
	}

	t.Setenv("US3_ACCESS", "reader:topsecret")
	conf := strings.NewReplacer("Server.User = poster\nServer.Pass = secret\n", "Server.Access = ${US3_ACCESS}\n",
		"Server.PostHost    = 127.0.0.1", "Server.PostHost    =").Replace(baseConf)
	f = newFixture(t, scene{conf: conf})
	server := cardOf(t, body(t, call(t, f.h, "GET", "/settings", nil, en...)), "server")
	if !strings.Contains(server, "(not set)") {
		t.Errorf("the empty held post host is not shown as not set:\n%s", server)
	}
	sf := f.serverForm()
	for _, k := range []string{"posthost", "readhost", "user", "password"} {
		sf.Del(k)
	}
	resp := call(t, f.h, "POST", "/settings/server", with(sf, "action", "test"), en...)
	if card := cardOf(t, body(t, resp), "server"); !strings.Contains(hostMissing(card), "pmpwrk.conf") || strings.Contains(hostMissing(card), "Enter") {
		t.Errorf("server test: %d, want the file named:\n%s", resp.StatusCode, card)
	}
}

// hostMissing is the text of card's host-missing alert, "" without one.
func hostMissing(card string) string {
	_, s, ok := strings.Cut(card, `data-error="host-missing">`)
	if !ok {
		return ""
	}
	s, _, _ = strings.Cut(s, "</div>")
	return s
}

// A password written with ${…} beside a plain user holds the user as it
// holds the hosts: the page shows it as text, and a save that does not
// send it keeps it.
func TestASplitLockedLoginShowsTheUserReadOnly(t *testing.T) {
	t.Setenv("US3_PASS", "topsecret")
	t.Setenv("SECOND_PASS", "blocksecret")
	conf := strings.Replace(baseConf, "Server.Pass = secret\n", "Server.Pass = ${US3_PASS}\n", 1) +
		"Second.Check = yes\nSecond.Host = 127.0.0.1\nSecond.User = reader\nSecond.Pass = ${SECOND_PASS}\n"
	f := newFixture(t, scene{conf: conf})
	page := body(t, call(t, f.h, "GET", "/settings", nil, en...))
	for _, c := range []struct{ card, input, user string }{
		{cardOf(t, page, "server"), "user", "poster"},
		{cardOf(t, page, "second"), "seconduser", "reader"},
	} {
		if strings.Contains(c.card, `name="`+c.input+`"`) || !strings.Contains(c.card, "<code>"+c.user+"</code>") {
			t.Errorf("%s is not shown read-only:\n%s", c.input, c.card)
		}
	}
	before := f.conf()
	sf := f.serverForm()
	sf.Del("user")
	sf.Del("password")
	if resp := call(t, f.h, "POST", "/settings/server", with(sf, "connections", "3"), en...); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("server save without the user: %d %s", resp.StatusCode, body(t, resp))
	}
	form := f.secondForm()
	form.Del("seconduser")
	form.Del("secondpassword")
	if resp := call(t, f.h, "POST", "/settings/second", with(form, "secondconnections", "3"), en...); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("second save without the user: %d %s", resp.StatusCode, body(t, resp))
	}
	c := f.conf()
	for _, want := range []string{"Server.User = poster", "Server.Pass = ${US3_PASS}", "Second.User = reader", "Second.Pass = ${SECOND_PASS}", "Second.Connections = 3"} {
		if !strings.Contains(c, want) {
			t.Errorf("pmpwrk.conf lacks %q:\n%s", want, c)
		}
	}
	if c == before {
		t.Error("nothing was saved")
	}
	resp := call(t, f.h, "POST", "/settings/server", with(sf, "user", "evil"), en...)
	if page := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(page, `data-error="login-locked"`) {
		t.Errorf("a new user from a stale page: %d, want it refused", resp.StatusCode)
	}
}
