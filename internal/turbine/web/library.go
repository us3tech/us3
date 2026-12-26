package web

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/shelf"
)

type libraryView struct {
	Link, Title string // the form, kept after an error
	Nodes       []nodeView
	// Summary counts the titles and adds up their sizes; empty for an
	// empty library.
	Summary string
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
	Find string
	Dir  bool
	// Archive is a version 2 entry: a folder to open on its own page, but
	// renamed and removed as the entry it is.
	Archive  bool
	Size     string
	Line     int
	Title    string
	Children []nodeView
	// Count is the number of entries in a folder, its subfolders included.
	Count int
	// Initial and Hue draw an entry's tile; see monogram.
	Initial string
	Hue     int
}

// monogram is the letter and one of eight colours of an entry's tile. The
// colour follows the name alone, so a title keeps it across restarts and
// machines.
func monogram(name string) (initial string, hue int) {
	h := fnv.New32a()
	h.Write([]byte(name))
	hue = int(h.Sum32() % 8)
	r, _ := utf8.DecodeRuneInString(name)
	if r == utf8.RuneError {
		return "?", hue
	}
	return string(unicode.ToUpper(r)), hue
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

// tree is the library as the page lists it, and the summary above it.
func (s *Server) tree(lang string) ([]nodeView, string) {
	root, err := s.sh.Lookup("/")
	if err != nil {
		return nil, ""
	}
	var titles int
	var size int64
	var walk func(n *library.Node, dir string) []nodeView
	walk = func(n *library.Node, dir string) []nodeView {
		var out []nodeView
		for _, c := range n.Children {
			v := nodeView{Name: c.Name, Path: path.Join(dir, c.Name), Dir: c.IsDir()}
			if c.IsDir() {
				before := titles
				v.Children = walk(c, v.Path)
				v.Count = titles - before
			} else {
				info := s.sh.Info(c)
				titles++
				size += info.Size
				v.Line, v.Title = c.Entry.Line, c.Entry.Link.Title
				v.Size = humanSize(lang, info.Size)
				if info.Dir {
					// The name has no extension to strip (Spec §13.1).
					v.Archive, v.Find = true, v.Path
				} else {
					v.Name = strings.TrimSuffix(c.Name, path.Ext(c.Name))
					v.Find = strings.TrimSuffix(v.Path, path.Ext(c.Name))
				}
				v.Initial, v.Hue = monogram(v.Name)
			}
			out = append(out, v)
		}
		return out
	}
	nodes := walk(root, "")
	switch titles {
	case 0:
		return nodes, ""
	case 1:
		return nodes, i18n.TfIn(lang, "1 title · %s", humanSize(lang, size))
	}
	return nodes, i18n.TfIn(lang, "%d titles · %s", titles, humanSize(lang, size))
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
	v.Nodes, v.Summary = s.tree(p.Lang)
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

// notInLibrary answers a path that names no entry: gone since, a folder,
// or a file inside a version 2 entry, which only the entry itself can
// change.
func (s *Server) notInLibrary(w http.ResponseWriter, p *page) {
	p.Error, p.ErrorKind = i18n.TIn(p.Lang, "This entry is no longer in the library."), "gone"
	s.showLibrary(w, p, http.StatusNotFound, libraryView{})
}

func (s *Server) entryPage(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := s.newPage(r, "library")
		e, ok := s.entryAt(r.URL.Query().Get("path"))
		if !ok {
			s.notInLibrary(w, p)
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
	if entry, ok := s.archiveEntry(e.Path); ok && entry != cleanEntry(e.Path) {
		s.notInLibrary(w, p)
		return
	}
	// Line and title pick the line to rewrite; the path must name that same
	// entry, or a form shown for one entry would change another.
	var err error
	if cur, ok := s.entryAt(e.Path); !ok || cur.Line != e.Line || cur.Title != e.Title {
		err = library.ErrGone
	} else {
		err = change(e)
	}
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

// archiveEntry is the version 2 entry name is or lies in, found in the
// library alone: no archive's directory is needed for it.
func (s *Server) archiveEntry(name string) (string, bool) {
	levels := strings.Split(cleanEntry(name), "/")
	for i := len(levels); i >= 1; i-- {
		p := strings.Join(levels[:i], "/")
		n, err := s.sh.Lookup(p)
		if err != nil {
			continue
		}
		return p, !n.IsDir() && n.Entry.Link.Token.Version == 2
	}
	return "", false
}

// folderView is a folder inside a version 2 entry. Its names come from the
// archive: checked by sevenz (Spec §13.3) but chosen by the uploader, so
// they reach the page only through html/template's escaping.
type folderView struct {
	Name   string
	Crumbs []crumb // the entry and the folders down to this one's parent
	Items  []itemView
	DAV    bool
}

type crumb struct{ Name, Path string }

type itemView struct {
	Name, Path, Size string
	Dir, Playable    bool
}

// browse lists a version 2 entry or a folder inside it. The library page
// never does: listing it must not touch the network (Spec §13.8).
func (s *Server) browse(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "library")
	name := cleanEntry(r.URL.Query().Get("path"))
	it, err := s.sh.Resolve(name)
	if err == nil && (!it.Info.Dir || it.Token.Version != 2) {
		err = os.ErrNotExist
	}
	var children []shelf.Info
	if err == nil {
		children, err = s.sh.Children(it)
	}
	if errors.Is(err, os.ErrNotExist) {
		s.notInLibrary(w, p)
		return
	}
	levels := strings.Split(name, "/")
	entryPath, ok := s.archiveEntry(name)
	if !ok {
		entryPath = name
	}
	entry := strings.Count(entryPath, "/") + 1 // levels[:entry] is the library entry
	v := folderView{Name: levels[len(levels)-1], DAV: s.webDAV()}
	if entry == len(levels) {
		v.Name = name
	}
	for i := entry; i < len(levels); i++ {
		c := crumb{Name: levels[i-1], Path: strings.Join(levels[:i], "/")}
		if i == entry {
			c.Name = c.Path
		}
		v.Crumbs = append(v.Crumbs, c)
	}
	p.Data = &v
	if err != nil {
		slog.Warn("archive_unreachable", "entry", name, "err", err)
		p.Error, p.ErrorKind = i18n.TIn(p.Lang, "The contents of this folder could not be fetched from the news server. Try again in a moment."), "unreachable"
		s.render(w, http.StatusBadGateway, "folder", p)
		return
	}
	for _, c := range children {
		item := itemView{Name: c.Name, Path: name + "/" + c.Name, Dir: c.Dir}
		if !c.Dir {
			item.Size, item.Playable = humanSize(p.Lang, c.Size), isMedia(c.Ext)
		}
		v.Items = append(v.Items, item)
	}
	s.render(w, http.StatusOK, "folder", p)
}
