package web

import (
	"net/http"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/webui"
)

// frame is pmpwrk's name, logo, files and tabs in the shared bar; New
// fills in the logo's SVG.
var frame = webui.Frame{
	Name: "pmpwrk", Icon: "/static/icon.svg",
	Styles: []string{"/static/pumpwerk.css"}, Scripts: []string{"/static/pumpwerk.js"},
	Tabs: []webui.Tab{
		{Key: "jobs", Href: "/", Label: func(lang string) string { return i18n.TIn(lang, "Jobs") }},
		{Key: "source", Href: "/source", Label: func(lang string) string { return i18n.TIn(lang, "Source") }},
		{Key: "aftercare", Href: "/aftercare", Label: func(lang string) string { return i18n.TIn(lang, "Aftercare") }},
		{Key: "settings", Href: "/settings", Label: func(lang string) string { return i18n.TIn(lang, "Settings") }},
	},
}

// pageState answers what a page asks of pmpwrk's settings.
type pageState struct{ s *Server }

func (p pageState) Lang() string    { return p.s.d.Config().Web.Language }
func (p pageState) Protected() bool { return p.s.d.Config().Web.Password != "" }
func (p pageState) Local() bool     { return p.s.local }

// newPage is a whole page: with a tab it carries the strip
// (docs/pumpwerk-header-design.md §4). A fragment takes s.ui.NewPage, and
// so does a handler that only wants the language.
func (s *Server) newPage(r *http.Request, tab string) *webui.Page {
	p := s.ui.NewPage(r, tab)
	if tab != "" {
		// The tab's address, not the request's: a form answered with its
		// page in place came by a POST route the button cannot return to.
		s.renderStrip(p, tabHref(tab))
		switch r.URL.Query().Get("strip") {
		case "unsaved":
			p.Error, p.ErrorKind = i18n.TIn(p.Lang, "The pause holds, but it could not be saved; a restart would forget it."), "pause"
		case "unremoved":
			p.Error, p.ErrorKind = i18n.TIn(p.Lang, "The upload goes on, but the saved pause could not be removed; a restart would pause again."), "resume"
		}
	}
	return p
}

func tabHref(key string) string {
	for _, t := range frame.Tabs {
		if t.Key == key {
			return t.Href
		}
	}
	return "/"
}

func (s *Server) render(w http.ResponseWriter, code int, name string, p *webui.Page) {
	s.ui.Render(w, code, name, p)
}
