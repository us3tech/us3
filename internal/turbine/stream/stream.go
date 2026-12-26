// Package stream serves a US3 file over HTTP with range requests. That's the
// path for players that can open a URL (VLC, Infuse) — the alternative to
// mounting via FUSE, and the only one that needs no kernel module.
package stream

import (
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/zipaes"
	"github.com/us3tech/us3/internal/turbine/shelf"
)

// MIME maps the token's three-letter extension to a media type. If nothing
// matches, it falls back to the generic type — the player then decides for
// itself from the content.
func MIME(ext string) string {
	switch ext {
	case "mkv":
		return "video/x-matroska"
	case "mp4":
		return "video/mp4"
	case "avi":
		return "video/x-msvideo"
	case "mov":
		return "video/quicktime"
	case "m4v":
		return "video/x-m4v"
	case "mpg":
		return "video/mpeg"
	case "mts":
		return "video/mp2t"
	case "wmv":
		return "video/x-ms-wmv"
	}
	return "application/octet-stream"
}

// FileHeaders sets what every response carrying a file's bytes sends, on
// every front end (docs/webdav-design.md §5). The type comes from MIME
// alone, never from Go's table or the content: names inside a version 2
// archive are the uploader's, and the share runs on the web interface's
// origin, where a page or script from an archive must not run. Naming it
// also spares the segment ServeContent would read to sniff.
func FileHeaders(h http.Header, name string) {
	ctype := MIME(extOf(name))
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	// A media type under nosniff opens only in the browser's own player,
	// which runs no page script; sandboxed, Chrome's player loads nothing
	// (TestAVideoOpenedDirectlyStillLoads).
	if ctype == MIME("") {
		h.Set("Content-Security-Policy", "sandbox")
	}
}

// Handler serves the decrypted video as a range-capable HTTP handler. A
// version 2 token is a folder (Spec §13.8): the handler is a *Folder, and
// opening it fetches the directory.
// http.ServeContent handles Range, If-Range and 206 itself; the reader only
// fetches the segments the range actually touches (Spec §8). depth is how
// far it reads ahead, and belongs to the width of the pool behind src: on a
// single connection read-ahead buys nothing (docs/spike-readahead.md).
func Handler(tok token.Token, src *source.Source, depth int) (http.Handler, error) {
	if tok.Version == 2 {
		a, err := shelf.OpenArchive(tok, "stream", nil, src.SegmentFunc(), depth, shelf.Hooks{})
		if err != nil {
			return nil, err
		}
		return &Folder{a: a}, nil
	}
	l, err := zipaes.NewLayout(tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
	if err != nil {
		return nil, err
	}
	name := "stream." + tok.Extension

	// SegmentFunc is created once, not on every fetch — otherwise every
	// segment would allocate a new closure.
	r := zipaes.NewReader(l, tok.BlockLen(), src.SegmentFunc())
	// Spec §8.1: streaming fills a definitive loss; fetch and the export do
	// not, and they never call this.
	r.FillMissing(source.IsMissing, zipaes.DefaultMaxRun)
	// One gap, one line: a filled segment never enters the reader's cache,
	// so a player retrying the range asks for it dozens of times over
	// (docs/spike-fehlstellen.md). Concurrent reads share the set. Reported
	// from OnFill, not from the fetch: a prefetch that misses serves nobody.
	var (
		mu     sync.Mutex
		logged = map[int]bool{}
	)
	r.OnFill(func(i int) {
		mu.Lock()
		first := !logged[i]
		logged[i] = true
		mu.Unlock()
		if first {
			slog.Warn("segment_missing_filled", "entry", name, "segment", i)
		}
	})
	r.ReadAhead(depth)

	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		FileHeaders(w.Header(), name)
		http.ServeContent(w, req, name, time.Time{}, r.SectionReader())
	}), nil
}

// Folder serves a version 2 archive: a list for every folder, each file
// under its path with range requests.
//
// Not http.FileServer: it would serve an index.html from the archive in
// place of the list, and name types by the system's table or by sniffing
// (FileHeaders).
type Folder struct {
	a *sevenz.Archive
}

// Media is the path of the archive's one media file, anywhere in it; ok is
// false when there is none or more than one.
func (f *Folder) Media() (p string, ok bool) {
	for _, e := range f.a.Entries() {
		if e.Dir || MIME(extOf(e.Path)) == MIME("") {
			continue
		}
		if ok {
			return "", false
		}
		p, ok = e.Path, true
	}
	return p, ok
}

func extOf(p string) string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(p), "."))
}

// URLPath is the absolute, percent-escaped address path of p in the archive.
func URLPath(p string) string {
	if p == "" || p == "." {
		return "/"
	}
	levels := strings.Split(p, "/")
	for i, l := range levels {
		levels[i] = url.PathEscape(l)
	}
	return "/" + strings.Join(levels, "/")
}

func (f *Folder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	// Archive paths are NFC (Spec §13.3); macOS clients may send them
	// decomposed.
	p := norm.NFC.String(strings.Trim(req.URL.Path, "/"))
	if p == "" {
		p = "."
	}
	file, err := f.a.Open(p)
	if err != nil {
		http.NotFound(w, req)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		http.NotFound(w, req)
		return
	}
	if info.IsDir() {
		f.list(w, req, p, file)
		return
	}
	// A trailing slash names a folder; on a file the relative addresses a
	// client would resolve against it are wrong.
	if strings.HasSuffix(req.URL.Path, "/") {
		http.NotFound(w, req)
		return
	}
	r, size, err := f.a.ReaderAt(p)
	if err != nil {
		http.NotFound(w, req)
		return
	}
	FileHeaders(w.Header(), p)
	http.ServeContent(w, req, path.Base(p), time.Time{}, io.NewSectionReader(r, 0, size))
}

type row struct {
	Name, Href string
	Dir        bool
	Size       int64
}

var listPage = template.Must(template.New("list").Parse(`<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>{{.Title}}</title></head>
<body><h1>{{.Title}}</h1><ul>
{{- if .Up}}<li><a href="{{.Up}}">..</a></li>{{end}}
{{- range .Rows}}
<li><a href="{{.Href}}">{{.Name}}{{if .Dir}}/{{end}}</a>{{if not .Dir}} ({{.Size}}){{end}}</li>
{{- end}}
</ul></body></html>
`))

func (f *Folder) list(w http.ResponseWriter, req *http.Request, p string, file fs.File) {
	d, ok := file.(fs.ReadDirFile)
	if !ok {
		slog.Warn("folder_not_listable", "path", req.URL.Path)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	entries, err := d.ReadDir(-1)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	data := struct {
		Title string
		Up    string
		Rows  []row
	}{Title: "/"}
	if p != "." {
		data.Title = "/" + p + "/"
		data.Up = URLPath(path.Dir(p))
		if data.Up != "/" {
			data.Up += "/"
		}
	}
	for _, e := range entries {
		inner := e.Name()
		if p != "." {
			inner = p + "/" + inner
		}
		r := row{Name: e.Name(), Href: URLPath(inner), Dir: e.IsDir()}
		if r.Dir {
			r.Href += "/"
		} else if info, err := e.Info(); err == nil {
			r.Size = info.Size()
		}
		data.Rows = append(data.Rows, r)
	}
	slices.SortFunc(data.Rows, func(a, b row) int { return strings.Compare(a.Name, b.Name) })
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := listPage.Execute(w, data); err != nil {
		slog.Warn("folder_list_failed", "err", err)
	}
}
