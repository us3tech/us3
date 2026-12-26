package web

import (
	"net/http"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/webui"
)

// page is what every template gets; the shared frame draws it
// (docs/shared-webui-design.md §3).
type page = webui.Page

// frame is turbine's name, logo, files and tabs in the shared bar.
var frame = webui.Frame{
	Name: "turbine", Icon: "/static/icon.svg", IconSVG: []byte(mustReadAsset("assets/static/icon.svg")),
	Styles: []string{"/static/turbine.css"}, Scripts: []string{"/static/turbine.js"},
	Tabs: []webui.Tab{
		{Key: "library", Href: "/", Label: func(lang string) string { return i18n.TIn(lang, "Library") }},
		{Key: "status", Href: "/status", Label: func(lang string) string { return i18n.TIn(lang, "Status") }},
		{Key: "settings", Href: "/settings", Label: func(lang string) string { return i18n.TIn(lang, "Settings") }},
	},
}

// pageState answers what a page asks of turbine's settings.
type pageState struct{ s *Server }

func (p pageState) Lang() string {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	return p.s.settings.Lang
}

func (p pageState) Protected() bool {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	return p.s.settings.Password != ""
}

// Alert puts the dot on the status tab while a warning stands
// (docs/web-design.md §4).
func (p pageState) Alert(tab string) bool { return tab == "status" && len(p.s.st.Standing()) > 0 }

func (s *Server) newPage(r *http.Request, tab string) *page { return s.ui.NewPage(r, tab) }

func (s *Server) render(w http.ResponseWriter, code int, name string, p *page) {
	s.ui.Render(w, code, name, p)
}
