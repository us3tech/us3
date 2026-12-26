// Package webui is what both tools' web interfaces are drawn with: the
// look, the page frame with its bar, the login and quit pages, the settings
// cards they share (docs/shared-webui-design.md §2). An app adds its own
// templates and files; shared names carry the prefix ui- so the two cannot
// collide (§3). The cards and the frame hard-code the paths, field
// names and ids an app must serve (§3, "Handlers the cards post to").
package webui

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/version"
)

// Baked into the binary, as the app's own files: a service that needs a
// directory next to it is one more failure mode on a NAS.
//
//go:embed assets
var assets embed.FS

var shared = func() fs.FS {
	sub, err := fs.Sub(assets, "assets/static")
	if err != nil {
		panic(err) // only if the embed pattern stops matching
	}
	return sub
}()

// Frame is what an app shows of itself in the shared frame.
type Frame struct {
	Name    string   // title, brand, the quit page's sentence: "turbine"
	Icon    string   // the SVG logo's address: "/static/icon.svg"
	IconSVG []byte   // the same SVG, inlined on the quit page
	Styles  []string // the app's stylesheets, after the shared one
	Scripts []string // the app's scripts, after the shared one
	Tabs    []Tab
}

type Tab struct {
	Key   string                   // what NewPage's tab names: "library"
	Href  string                   // "/"
	Label func(lang string) string // i18n.TIn(lang, "Library"): a literal key the catalog test sees
}

type TabView struct {
	Href, Label string
	Current     bool
	Alert       bool // the bar puts a dot after the label
}

// State is what a page asks the app (docs/shared-webui-design.md §3).
type State interface {
	Lang() string    // the language the settings fix; "" lets the browser decide
	Protected() bool // a password is set
}

// Local is what a State may add: an app that listens on a loopback
// address only says so, and the bar's notice names this computer instead
// of the network (docs/pumpwerk-ui-design.md §6).
type Local interface{ Local() bool }

// Alerts is what a State may add: a tab with something to look at gets a
// dot in the bar, asked once as the page is drawn (docs/web-design.md §4).
type Alerts interface{ Alert(tab string) bool }

// Page is what every template gets. T and Tf are methods so templates can
// say {{.T "…"}} — the form the catalog test finds (internal/shared/i18n).
type Page struct {
	Frame     *Frame
	Lang      string
	Tab       string // a Tab.Key; empty on the login and quit pages
	Open      bool   // no password set: the bar shows the notice
	Protected bool   // a password is set: the bar shows a log-out button
	Local     bool   // with Open: the app listens on this computer only
	Flash     string // already translated
	Error     string // already translated
	ErrorKind string // for tests: which error, not its wording
	Data      any
	// Strip is what the app puts between the bar and the page, already
	// rendered: pmpwrk's header strip (docs/pumpwerk-header-design.md §4).
	Strip template.HTML
	// alerts holds, per Tab.Key, what Alerts answered in NewPage; nil on a
	// stream's bare fragment page and on a page without a tab.
	alerts map[string]bool
}

// Card hands a shared card its page and its data:
// {{template "ui-card-…" (card $ .Something)}}.
type Card struct {
	P    *Page
	Data any
}

type Config struct {
	Frame     Frame
	State     State
	Templates fs.FS    // the app's templates
	Patterns  []string // "assets/templates/*.tmpl"
	Funcs     template.FuncMap
	Static    fs.FS // the app's files under /static/
}

// QuitView is the quit page's stylesheet and icon, inline.
type QuitView struct {
	CSS  template.CSS
	Icon template.HTML
}

type UI struct {
	frame  Frame
	state  State
	pages  *template.Template
	static fs.FS
	quit   QuitView
}

// New fails only for a broken build — a template that does not parse, a
// name or file that collides — so an app may panic on its error, as
// template.Must did before.
func New(c Config) (*UI, error) {
	for name, missing := range map[string]bool{
		"Frame.Name": c.Frame.Name == "", "State": c.State == nil,
		"Templates": c.Templates == nil, "Static": c.Static == nil,
	} {
		if missing {
			return nil, fmt.Errorf("webui: Config.%s is missing", name)
		}
	}
	pages, err := Templates(c.Funcs, c.Templates, c.Patterns...)
	if err != nil {
		return nil, err
	}
	if err := disjoint(c.Static, shared); err != nil {
		return nil, err
	}
	css, err := fs.ReadFile(shared, "ui.css")
	if err != nil {
		return nil, err
	}
	return &UI{
		frame: c.Frame, state: c.State, pages: pages, static: overlay{app: c.Static, shared: shared},
		quit: QuitView{
			CSS:  template.CSS(dropFontFace(string(css))),
			Icon: template.HTML(strings.Replace(string(c.Frame.IconSVG), "<svg ", `<svg class="quit-icon" `, 1)),
		},
	}, nil
}

func card(p *Page, data any) Card { return Card{P: p, Data: data} }

// Templates parses the shared templates and the app's into one set. The
// app's are parsed alone first: only so can its own names be told apart
// from the shared ones.
func Templates(funcs template.FuncMap, app fs.FS, patterns ...string) (*template.Template, error) {
	own := template.FuncMap{"card": card}
	for name := range funcs {
		if _, taken := own[name]; taken {
			return nil, fmt.Errorf("webui: the app's function %q replaces a shared one", name)
		}
	}
	probe, err := template.New("").Funcs(own).Funcs(funcs).ParseFS(app, patterns...)
	if err != nil {
		return nil, err
	}
	t, err := template.New("").Funcs(own).Funcs(funcs).ParseFS(assets, "assets/templates/*.tmpl")
	if err != nil {
		return nil, err
	}
	for _, p := range probe.Templates() {
		name := p.Name()
		if strings.HasPrefix(name, "ui-") {
			return nil, fmt.Errorf("webui: the app's template %q uses the shared prefix ui-", name)
		}
		// ParseFS names a file's own template after the file, so an app
		// file called like a shared one would replace it.
		if name != "" && t.Lookup(name) != nil {
			return nil, fmt.Errorf("webui: the app's template %q has the name of a shared one", name)
		}
	}
	return t.ParseFS(app, patterns...)
}

func (p *Page) T(msg string) string            { return i18n.TIn(p.Lang, msg) }
func (p *Page) Tf(msg string, a ...any) string { return i18n.TfIn(p.Lang, msg, a...) }

func (p *Page) Version() string { return version.String() }

func (p *Page) Tabs() []TabView {
	if p.Frame == nil {
		return nil
	}
	out := make([]TabView, len(p.Frame.Tabs))
	for i, t := range p.Frame.Tabs {
		out[i] = TabView{Href: t.Href, Label: t.Label(p.Lang), Current: t.Key == p.Tab, Alert: p.alerts[t.Key]}
	}
	return out
}

// NewPage picks the language: the app's settings, else the browser
// (docs/web-design.md §2.7).
func (u *UI) NewPage(r *http.Request, tab string) *Page {
	lang := u.state.Lang()
	if lang == "" {
		lang = i18n.Negotiate(r.Header.Get("Accept-Language"))
	}
	protected := u.state.Protected()
	p := &Page{Frame: &u.frame, Lang: lang, Tab: tab, Open: !protected, Protected: protected}
	if l, ok := u.state.(Local); ok {
		p.Local = l.Local()
	}
	// Without a tab the page is the login, the quit page or an error: what
	// needs attention is not for a visitor who may not be logged in.
	if a, ok := u.state.(Alerts); ok && tab != "" {
		p.alerts = make(map[string]bool, len(u.frame.Tabs))
		for _, t := range u.frame.Tabs {
			p.alerts[t.Key] = a.Alert(t.Key)
		}
	}
	return p
}

// Render executes into a buffer first, so a template error becomes a 500
// instead of half a page.
func (u *UI) Render(w http.ResponseWriter, code int, name string, p *Page) {
	var b bytes.Buffer
	if err := u.pages.ExecuteTemplate(&b, name, p); err != nil {
		slog.Error("render_failed", "page", name, "err", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	b.WriteTo(w)
}

// Execute renders a fragment, as a stream sends them.
func (u *UI) Execute(w io.Writer, name string, p *Page) error {
	return u.pages.ExecuteTemplate(w, name, p)
}

// Quit draws the page that says the app has quit, with its stylesheet and
// icon inline: by the time a browser would fetch /static/ the caller has
// closed the server (docs/desktop-design.md §2.5). Flush puts the page on
// the wire before that.
func (u *UI) Quit(w http.ResponseWriter, r *http.Request) {
	p := u.NewPage(r, "")
	p.Data = u.quit
	u.Render(w, http.StatusOK, "ui-quit", p)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

// dropFontFace removes the single @font-face rule: its url() names a font
// under /static/, which the quit page must never ask the browser to fetch.
func dropFontFace(css string) string {
	start := strings.Index(css, "@font-face")
	if start < 0 {
		return css
	}
	end := strings.Index(css[start:], "}")
	if end < 0 {
		return css
	}
	return css[:start] + css[start+end+1:]
}
