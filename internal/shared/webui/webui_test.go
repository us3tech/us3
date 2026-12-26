package webui

import (
	"html/template"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

type state struct {
	lang      string
	protected bool
}

func (s state) Lang() string    { return s.lang }
func (s state) Protected() bool { return s.protected }

var testFrame = Frame{
	Name: "app", Icon: "/static/app.svg", IconSVG: []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`),
	Styles: []string{"/static/app.css"}, Scripts: []string{"/static/app.js"},
	Tabs: []Tab{
		{Key: "one", Href: "/", Label: func(string) string { return "One" }},
		{Key: "two", Href: "/two", Label: func(lang string) string { return "Two " + lang }},
	},
}

var testApp = fstest.MapFS{
	"t/page.tmpl": {Data: []byte(`{{define "page"}}{{template "ui-top" .}}<p>{{.Data}}</p>{{template "ui-icon-copy"}}{{template "ui-bottom" .}}{{end}}`)},
	"s/app.css":   {Data: []byte("p { color: red; }\n")},
	"s/app.js":    {Data: []byte("\"use strict\";\n")},
}

func testUI(t *testing.T, st State) *UI {
	t.Helper()
	static, err := fs.Sub(testApp, "s")
	if err != nil {
		t.Fatal(err)
	}
	u, err := New(Config{Frame: testFrame, State: st, Templates: testApp, Patterns: []string{"t/*.tmpl"}, Static: static})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func render(t *testing.T, u *UI, tab, acceptLanguage string) string {
	t.Helper()
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept-Language", acceptLanguage)
	p := u.NewPage(r, tab)
	p.Data = "body"
	w := httptest.NewRecorder()
	u.Render(w, http.StatusOK, "page", p)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("render: %d, %q", w.Code, w.Header().Get("Cache-Control"))
	}
	return w.Body.String()
}

// docs/shared-webui-design.md §3: name, logo, tabs and files come from
// the app; the shared stylesheet and script come first.
func TestTheFrameCarriesTheAppsNameTabsAndFiles(t *testing.T) {
	body := render(t, testUI(t, state{}), "two", "de-DE")
	for _, want := range []string{
		`<html lang="de">`,
		"<title>app</title>",
		`<link rel="icon" type="image/svg+xml" href="/static/app.svg">`,
		"<link rel=\"stylesheet\" href=\"/static/ui.css\">\n<link rel=\"stylesheet\" href=\"/static/app.css\">\n",
		"<script src=\"/static/ui.js\" defer></script>\n<script src=\"/static/app.js\" defer></script>\n</head>",
		`<img src="/static/app.svg" alt="" width="20" height="20">app</span>`,
		"    <a href=\"/\">One</a>\n    <a href=\"/two\" aria-current=\"page\">Two de</a>\n  </nav>",
		`<svg class="icon"`,
		"<p>body</p>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

func TestNewPageTakesTheFixedLanguageElseTheBrowsers(t *testing.T) {
	if body := render(t, testUI(t, state{lang: "en"}), "one", "de"); !strings.Contains(body, `<html lang="en">`) {
		t.Error("the fixed language did not win over the browser's")
	}
	if body := render(t, testUI(t, state{}), "one", "fr, de;q=0.5"); !strings.Contains(body, `<html lang="de">`) {
		t.Error("without a fixed language the browser's first known one is not taken")
	}
}

func TestTheBarOffersLogOutOnlyBehindAPassword(t *testing.T) {
	open := render(t, testUI(t, state{}), "one", "en")
	if !strings.Contains(open, `notice-open"`) || strings.Contains(open, `action="/logout"`) {
		t.Error("without a password: want the notice and no log-out button")
	}
	shut := render(t, testUI(t, state{protected: true}), "one", "en")
	if strings.Contains(shut, `notice-open"`) || !strings.Contains(shut, `action="/logout"`) {
		t.Error("with a password: want a log-out button and no notice")
	}
	if strings.Contains(render(t, testUI(t, state{protected: true}), "", "en"), `action="/logout"`) {
		t.Error("a page without a tab (login) offers a log-out button")
	}
}

// Shared names carry ui-; an app template with that prefix would replace a
// shared one without anyone noticing (docs/shared-webui-design.md §3).
func TestAnAppTemplateMayNotUseTheSharedPrefix(t *testing.T) {
	app := fstest.MapFS{"t/x.tmpl": {Data: []byte(`{{define "ui-top"}}mine{{end}}`)}}
	if _, err := Templates(nil, app, "t/*.tmpl"); err == nil || !strings.Contains(err.Error(), `"ui-top"`) {
		t.Errorf("err %v, want one naming ui-top", err)
	}
}

func TestAnAppFuncMayNotReplaceASharedOne(t *testing.T) {
	app := fstest.MapFS{"t/x.tmpl": {Data: []byte(`{{define "x"}}{{end}}`)}}
	if _, err := Templates(template.FuncMap{"card": func() string { return "" }}, app, "t/*.tmpl"); err == nil {
		t.Error("an app function named card was accepted")
	}
}

// A key handed to T through a variable or a field is one the catalog test
// cannot see (internal/shared/i18n callsites_test.go).
func TestSharedTemplatesNameTheirKeysLiterally(t *testing.T) {
	dynamic := regexp.MustCompile(`\.Tf?\s+[^"\s]`)
	err := fs.WalkDir(assets, "assets/templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := assets.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range dynamic.FindAll(b, -1) {
			t.Errorf("%s: %q passes T a key the catalog test cannot see", p, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The quit page is drawn after the server stops answering: nothing on it
// may point at /static/ (docs/desktop-design.md §2.5).
func TestTheQuitPageFetchesNothing(t *testing.T) {
	u := testUI(t, state{})
	w := httptest.NewRecorder()
	u.Quit(w, httptest.NewRequest("POST", "/settings/desktop", nil))
	body := w.Body.String()
	for _, bad := range []string{"/static/", "@font-face", `href="/`, `src="/`} {
		if strings.Contains(body, bad) {
			t.Errorf("the quit page contains %q", bad)
		}
	}
	for _, want := range []string{"<style>", `<svg class="quit-icon"`, "app has quit.", "<title>app</title>", ".card"} {
		if !strings.Contains(body, want) {
			t.Errorf("the quit page lacks %q", want)
		}
	}
}

type localState struct{ state }

func (localState) Local() bool { return true }

func TestNewRefusesAnIncompleteConfig(t *testing.T) {
	static, err := fs.Sub(testApp, "s")
	if err != nil {
		t.Fatal(err)
	}
	full := Config{Frame: testFrame, State: state{}, Templates: testApp, Patterns: []string{"t/*.tmpl"}, Static: static}
	for name, change := range map[string]func(*Config){
		"Frame.Name": func(c *Config) { c.Frame.Name = "" },
		"State":      func(c *Config) { c.State = nil },
		"Templates":  func(c *Config) { c.Templates = nil },
		"Static":     func(c *Config) { c.Static = nil },
	} {
		c := full
		change(&c)
		if _, err := New(c); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("without %s: err %v, want one naming it", name, err)
		}
	}
}

// ParseFS names every file's template after the file: an app file called
// like a shared one would replace that one without a word.
func TestAnAppTemplateFileMayNotShareAName(t *testing.T) {
	app := fstest.MapFS{"t/frame.tmpl": {Data: []byte(`{{define "page"}}{{end}}`)}}
	if _, err := Templates(nil, app, "t/*.tmpl"); err == nil || !strings.Contains(err.Error(), `"frame.tmpl"`) {
		t.Errorf("err %v, want one naming frame.tmpl", err)
	}
}

func TestTheNoticeNamesThisComputerWhenTheAppIsLocal(t *testing.T) {
	if body := render(t, testUI(t, localState{}), "one", "en"); !strings.Contains(body, "No password — reachable from this computer only") {
		t.Errorf("a local app's notice:\n%s", body)
	}
	if body := render(t, testUI(t, state{}), "one", "en"); !strings.Contains(body, "No password — reachable by anyone on the network") {
		t.Errorf("an app without Local lost the network notice:\n%s", body)
	}
}

type alertState struct{ state }

func (alertState) Alert(tab string) bool { return tab == "two" }

func TestTheTabCarriesTheAppsAlert(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	tabs := testUI(t, alertState{}).NewPage(r, "one").Tabs()
	if tabs[0].Alert || !tabs[1].Alert {
		t.Errorf("alerts %v, %v; want only the second tab's", tabs[0].Alert, tabs[1].Alert)
	}
	for i, tab := range testUI(t, state{}).NewPage(r, "one").Tabs() {
		if tab.Alert {
			t.Errorf("tab %d carries an alert from a state without Alerts", i)
		}
	}
	// A stream renders its fragments with a bare page, no frame.
	if tabs := (&Page{Lang: "en"}).Tabs(); tabs != nil {
		t.Errorf("a bare page has tabs %v", tabs)
	}
	// The login page renders the tabs too; a logged-out visitor learns
	// nothing from them.
	for i, tab := range testUI(t, alertState{}).NewPage(r, "").Tabs() {
		if tab.Alert {
			t.Errorf("tab %d carries an alert on a page without a tab", i)
		}
	}
	body := render(t, testUI(t, alertState{}), "one", "en")
	if strings.Count(body, `class="tab-dot"`) != 1 || !strings.Contains(body, "Two en<span class=\"tab-dot\"") {
		t.Errorf("want one dot, after the second tab:\n%s", body)
	}
}

// docs/web-design.md §4: the bar names the state in a word, the sentence
// stands in the tooltip.
func TestTheOpenNoticeIsAShortPill(t *testing.T) {
	body := render(t, testUI(t, state{}), "one", "en")
	for _, want := range []string{`class="pill pill-warning notice-open"`, ">Unprotected<", `title="No password — reachable by anyone on the network"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the open notice lacks %q", want)
		}
	}
	if body := render(t, testUI(t, localState{}), "one", "en"); !strings.Contains(body, `title="No password — reachable from this computer only"`) {
		t.Error("a local app's pill does not name this computer in its title")
	}
}
