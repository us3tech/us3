package web

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"syscall"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/library"
)

type libraryView struct {
	Link, Title string // the form, kept after an error
	Nodes       []nodeView
	// LinksHint offers to claim nzblnk: links when System can and has not
	// (docs/desktop-design.md §4.4); always false without Options.System.
	LinksHint bool
	// DAV offers the stream link: it points at /dav/, which answers only
	// while WebDAV is on.
	DAV bool
}

// nodeView is what a template sees of a node — its path, line and title
// identify an entry in the forms; the token never leaves the server.
type nodeView struct {
	Name string
	Path string
	// Find is what the filter matches: folders and title, without the
	// extension.
	Find     string
	Dir      bool
	Size     string
	Line     int
	Title    string
	Children []nodeView
}

type entryView struct {
	Path, Title, New string
	Line             int
}

// nodeArg carries the page into the recursive template, whose dot is the
// node.
type nodeArg struct {
	P *page
	N nodeView
}

func pair(p *page, n nodeView) nodeArg { return nodeArg{p, n} }

func (s *Server) tree(lang string) []nodeView {
	root, err := s.sh.Lookup("/")
	if err != nil {
		return nil
	}
	var walk func(n *library.Node, dir string) []nodeView
	walk = func(n *library.Node, dir string) []nodeView {
		var out []nodeView
		for _, c := range n.Children {
			v := nodeView{Name: c.Name, Path: path.Join(dir, c.Name), Dir: c.IsDir()}
			if c.IsDir() {
				v.Children = walk(c, v.Path)
			} else {
				v.Line, v.Title = c.Entry.Line, c.Entry.Link.Title
				v.Name = strings.TrimSuffix(c.Name, path.Ext(c.Name))
				v.Find = strings.TrimSuffix(v.Path, path.Ext(c.Name))
				v.Size = humanSize(lang, s.sh.Info(c).Size)
			}
			out = append(out, v)
		}
		return out
	}
	return walk(root, "")
}

func (s *Server) libraryPage(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "library")
	q := r.URL.Query()
	p.Flash = flash(p, q)
	if q.Get("error") == "links" {
		p.Error, p.ErrorKind = i18n.TIn(p.Lang, "turbine could not become the handler for nzblnk: links."), "links"
	}
	v := libraryView{}
	if s.o.System != nil {
		st := s.systemState(p.Lang)
		v.LinksHint = st.CanLinks && !st.Links
	}
	s.showLibrary(w, p, http.StatusOK, v)
}

func (s *Server) showLibrary(w http.ResponseWriter, p *page, code int, v libraryView) {
	v.Nodes = s.tree(p.Lang)
	s.mu.Lock()
	v.DAV = s.settings.WebDAV
	s.mu.Unlock()
	p.Data = v
	s.render(w, code, "library", p)
}

// flash turns the query a form redirected to into a sentence. The title
// travels in the URL; it is what the viewer typed or saw, never a token.
func flash(p *page, q url.Values) string {
	title := q.Get("title")
	switch q.Get("done") {
	case "added":
		return i18n.TfIn(p.Lang, "%s is in the library.", title)
	case "numbered":
		return i18n.TfIn(p.Lang, "There is already a film under this name; this one is now called %s and can be renamed.", title)
	case "already":
		return i18n.TfIn(p.Lang, "This film is already in the library, as %s.", title)
	case "renamed":
		return i18n.TfIn(p.Lang, "Renamed to %s.", title)
	case "removed":
		return i18n.TfIn(p.Lang, "%s was removed from the library.", title)
	case "links":
		return i18n.TIn(p.Lang, "nzblnk: links open with turbine now.")
	}
	return ""
}

func (s *Server) addLink(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "library")
	form := libraryView{Link: strings.TrimSpace(r.PostFormValue("link")), Title: strings.TrimSpace(r.PostFormValue("title"))}
	fail := func(code int, kind, msg string) {
		p.Error, p.ErrorKind = msg, kind
		s.showLibrary(w, p, code, form)
	}
	l, err := library.ParseLink(form.Link)
	if library.IsForeign(err) {
		fail(http.StatusUnprocessableEntity, "foreign", i18n.TIn(p.Lang, "This is not a US3 link."))
		return
	}
	if err != nil {
		fail(http.StatusUnprocessableEntity, "unreadable", i18n.TIn(p.Lang, "This link cannot be read. Copy it again, whole."))
		return
	}
	if form.Title != "" {
		l.Title = form.Title
	}
	if l.Path() == "" {
		fail(http.StatusUnprocessableEntity, "notitle", i18n.TIn(p.Lang, "The title is empty. Give the film a name."))
		return
	}
	got, added, err := library.Append(s.o.LibraryPath, l)
	if err != nil {
		slog.Warn("library_append_failed", "err", err)
		fail(http.StatusUnprocessableEntity, "unwritable", unsaved(p, err))
		return
	}
	s.sh.Refresh()
	done := "added"
	switch {
	case !added:
		done = "already"
	case got.Title != l.Title:
		done = "numbered"
	}
	http.Redirect(w, r, "/?done="+done+"&title="+url.QueryEscape(got.Title), http.StatusSeeOther)
}

// unsaved says why the library file could not be written, as a whole
// sentence per cause (docs/web-design.md §6.2).
func unsaved(p *page, err error) string {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return i18n.TIn(p.Lang, "The library could not be saved: no permission to write.")
	case errors.Is(err, syscall.ENOSPC):
		return i18n.TIn(p.Lang, "The library could not be saved: the disk is full.")
	}
	return i18n.TfIn(p.Lang, "The library could not be saved: %v.", err)
}

// entryAt finds what the forms name: an entry by its path.
func (s *Server) entryAt(p string) (entryView, bool) {
	n, err := s.sh.Lookup(p)
	if err != nil || n.IsDir() {
		return entryView{}, false
	}
	return entryView{Path: p, Title: n.Entry.Link.Title, New: n.Entry.Link.Title, Line: n.Entry.Line}, true
}

func (s *Server) entryPage(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := s.newPage(r, "library")
		e, ok := s.entryAt(r.URL.Query().Get("path"))
		if !ok {
			p.Error, p.ErrorKind = i18n.TIn(p.Lang, "This entry is no longer in the library."), "gone"
			s.showLibrary(w, p, http.StatusNotFound, libraryView{})
			return
		}
		p.Data = e
		s.render(w, http.StatusOK, name, p)
	}
}

// entryLink is the one way a token leaves the server (docs/web-design.md
// §2.5): on an explicit copy request, never inside a page. The link is not
// logged.
func (s *Server) entryLink(w http.ResponseWriter, r *http.Request) {
	n, err := s.sh.Lookup(r.PostFormValue("path"))
	if err != nil || n.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, n.Entry.Link.String())
}

func (s *Server) renameEntry(w http.ResponseWriter, r *http.Request) {
	s.changeEntry(w, r, "rename", func(e entryView) error {
		return library.Rename(s.o.LibraryPath, e.Line, e.Title, e.New)
	}, func(e entryView) string { return "/?done=renamed&title=" + url.QueryEscape(strings.TrimSpace(e.New)) })
}

func (s *Server) removeEntry(w http.ResponseWriter, r *http.Request) {
	s.changeEntry(w, r, "remove", func(e entryView) error {
		return library.Remove(s.o.LibraryPath, e.Line, e.Title)
	}, func(e entryView) string { return "/?done=removed&title=" + url.QueryEscape(e.Title) })
}

func (s *Server) changeEntry(w http.ResponseWriter, r *http.Request, name string, change func(entryView) error, next func(entryView) string) {
	p := s.newPage(r, "library")
	line, _ := strconv.Atoi(r.PostFormValue("line"))
	e := entryView{Path: r.PostFormValue("path"), Title: r.PostFormValue("title"), New: r.PostFormValue("new"), Line: line}
	err := change(e)
	if err == nil {
		s.sh.Refresh()
		http.Redirect(w, r, next(e), http.StatusSeeOther)
		return
	}
	code, kind, msg := http.StatusUnprocessableEntity, "unwritable", unsaved(p, err)
	switch {
	case errors.Is(err, library.ErrGone):
		code, kind, msg = http.StatusConflict, "gone", i18n.TIn(p.Lang, "This entry has changed in the meantime. Look at the library again.")
	case errors.Is(err, library.ErrTaken):
		code, kind, msg = http.StatusConflict, "taken", i18n.TIn(p.Lang, "There is already a film under this name.")
	case errors.Is(err, library.ErrNoTitle):
		kind, msg = "notitle", i18n.TIn(p.Lang, "The title is empty. Give the film a name.")
	case errors.Is(err, library.ErrBusy):
		code, kind, msg = http.StatusConflict, "busy", i18n.TIn(p.Lang, "The library file keeps changing. Try again in a moment.")
	default:
		slog.Warn("library_rewrite_failed", "err", err)
	}
	p.Error, p.ErrorKind, p.Data = msg, kind, e
	if kind == "gone" {
		s.showLibrary(w, p, code, libraryView{})
		return
	}
	s.render(w, code, name, p)
}

// humanSize uses decimal units, as file managers do, and the decimal
// comma where the language writes one.
func humanSize(lang string, n int64) string {
	var s string
	switch {
	case n >= 10_000_000_000:
		s = fmt.Sprintf("%.1f GB", float64(n)/1e9)
	case n >= 1_000_000_000:
		s = fmt.Sprintf("%.2f GB", float64(n)/1e9)
	case n >= 1_000_000:
		s = fmt.Sprintf("%.0f MB", float64(n)/1e6)
	case n >= 1_000:
		s = fmt.Sprintf("%.0f kB", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d B", n)
	}
	if lang == "de" {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}
