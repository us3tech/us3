package web

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/us3tech/us3/internal/turbine/dav"
)

// play serves a film to whoever holds its ticket (docs/playback-design.md
// §1.3). Logs carry the library path only: r.URL.Path holds the ticket.
func (s *Server) play(w http.ResponseWriter, r *http.Request) {
	p := cleanEntry(r.PathValue("path"))
	if !s.webDAV() || !s.tickets.use(r.PathValue("ticket"), p) {
		slog.Debug("play_refused", "entry", p)
		http.NotFound(w, r)
		return
	}
	if err := dav.ServeEntry(w, r, s.files, p); err != nil {
		slog.Warn("play_failed", "entry", p, "err", err)
		http.NotFound(w, r)
	}
}

// escapePath escapes each segment on its own: a "#" or "%" in a title
// would otherwise end or garble the path, and "/" must stay a separator.
func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return strings.Join(segs, "/")
}

// playTicket answers the script with a play address (docs/playback-design.md
// §2). The address is not logged: it holds the ticket.
func (s *Server) playTicket(w http.ResponseWriter, r *http.Request) {
	p, ok := s.playable(r.PostFormValue("path"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, playAddress(r, s.tickets.issue(p), p))
}

// playlist is the play button without script: a GET, so a plain download
// link carries it; the system opens the file with its player.
func (s *Server) playlist(w http.ResponseWriter, r *http.Request) {
	p, ok := s.playable(r.URL.Query().Get("path"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	// A title holds no line break (library.Link.Path cleans every level
	// through safeRune), so it cannot end the EXTINF line early.
	title := titleOf(path.Base(p))
	w.Header().Set("Content-Type", "audio/x-mpegurl")
	w.Header().Set("Content-Disposition", disposition(title+".m3u"))
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, "#EXTM3U\n#EXTINF:-1,%s\n%s\n", title, playAddress(r, s.tickets.issue(p), p))
}

// playable is a film's cleaned path, while WebDAV is on: play needs it
// (docs/playback-design.md §1.4).
func (s *Server) playable(p string) (string, bool) {
	if !s.webDAV() {
		return "", false
	}
	p = cleanEntry(p)
	n, err := s.sh.Lookup(p)
	if p == "" || err != nil || n.IsDir() {
		return "", false
	}
	return p, true
}

// playAddress uses the host the viewer reached turbine under, so it works
// from the viewer's device (docs/playback-design.md §1.3). A TLS reverse
// proxy in front is not seen; turbine itself speaks plain HTTP.
func playAddress(r *http.Request, id, p string) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host + "/play/" + id + "/" + escapePath(p)
}

// disposition carries both forms of RFC 6266: filename* so umlauts
// survive, and a plain ASCII filename for clients that know only that.
func disposition(filename string) string {
	fallback := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' || r == '%' {
			return '_'
		}
		return r
	}, filename)
	var enc strings.Builder
	for i := 0; i < len(filename); i++ {
		c := filename[i]
		// attr-char, RFC 8187 §3.2.1
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("!#$&+-.^_`|~", c) >= 0 {
			enc.WriteByte(c)
			continue
		}
		fmt.Fprintf(&enc, "%%%02X", c)
	}
	return `attachment; filename="` + fallback + `"; filename*=UTF-8''` + enc.String()
}
