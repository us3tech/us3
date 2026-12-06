package web

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/webui"
	"github.com/us3tech/us3/internal/turbine/status"
)

type statusView struct {
	Tiles    tilesView
	Notices  []noticeView
	Standing []noticeView
	DAV      string // the address to copy, as the browser reached us
	Mount    string
	Log      bool
}

type tilesView struct {
	Rate      string // MB/s of the last second
	RateBytes int64
	Busy      int
	Size      int
	BusyPct   int
	Total     string // GB since the start
	Curve     webui.CurveView
}

type noticeView struct {
	Time string
	Text string
	Key  string // standing notices: "news" or "mount"
	Warn bool
}

// crlf turns every line ending an SSE fragment might contain into a plain
// \n before it is split into "data:" lines: EventSource treats a lone \r as
// a line end too, and a title can carry one (review finding 4).
var crlf = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func (s *Server) tiles(lang string) tilesView {
	tp := s.st.Throughput()
	st := s.conns.Stats()
	v := tilesView{
		RateBytes: tp[len(tp)-1], Busy: st.Busy, Size: st.Size,
		Total: decimal(lang, float64(s.st.Total())/1e9, 2),
		Curve: webui.Curve(tp, 0),
	}
	v.Rate = decimal(lang, float64(v.RateBytes)/1e6, 1)
	if st.Size > 0 {
		v.BusyPct = st.Busy * 100 / st.Size
	}
	return v
}

func decimal(lang string, f float64, places int) string {
	s := fmt.Sprintf("%.*f", places, f)
	if lang == "de" {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

func (s *Server) noticeText(p *page, n status.Notice) string {
	switch n.Kind {
	case status.Gap:
		return i18n.TfIn(p.Lang, "%s: a short stretch at %d %% was missing and was skipped.", n.Title, n.Percent)
	case status.GiveUp:
		return i18n.TfIn(p.Lang, "%s cannot be played from %d %% on — the file is incomplete on Usenet.", n.Title, n.Percent)
	case status.NewsServer:
		s.mu.Lock()
		pass := s.access.Pass
		s.mu.Unlock()
		return webui.ExplainHiding(p.Lang, n.Err, pass)
	case status.Mount:
		return i18n.TfIn(p.Lang, "Mount folder %s is not available.", n.Folder)
	}
	return ""
}

func (s *Server) notices(p *page) (ring, standing []noticeView) {
	for _, n := range s.st.Notices() {
		ring = append(ring, noticeView{Time: n.At.Format("15:04:05"), Text: s.noticeText(p, n), Warn: n.Kind == status.GiveUp})
	}
	for _, n := range s.st.Standing() {
		key := "news"
		if n.Kind == status.Mount {
			key = "mount"
		}
		standing = append(standing, noticeView{Text: s.noticeText(p, n), Key: key, Warn: true})
	}
	return ring, standing
}

func (s *Server) statusPage(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "status")
	v := statusView{Tiles: s.tiles(p.Lang), DAV: "http://" + r.Host + "/dav/"}
	v.Notices, v.Standing = s.notices(p)
	v.Log = s.o.LogPath != ""
	// A mount that failed keeps its mountStop until the next remount; its
	// standing notice is what tells (final review finding 4).
	standing := s.mountStanding()
	s.mu.Lock()
	if s.mountStop != nil && !standing {
		v.Mount = s.settings.Mount
	}
	webdav := s.settings.WebDAV
	s.mu.Unlock()
	if !webdav {
		v.DAV = ""
	}
	p.Data = v
	s.render(w, http.StatusOK, "status", p)
}

// statusEvents sends the tiles once a second and the notices at once
// (docs/web-design.md §5.2), as fragments of the templates the page was
// rendered with.
func (s *Server) statusEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	s.streams.Add(1)
	defer s.streams.Add(-1)
	p := s.newPage(r, "status")
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")

	send := func(event, name string, data any) bool {
		var b bytes.Buffer
		if err := s.ui.Execute(&b, name, &page{Lang: p.Lang, Data: data}); err != nil {
			return false
		}
		// A lone \r — from a title with one, via the form or a link's t=
		// parameter, which html/template does not escape — breaks the SSE
		// framing otherwise: EventSource reads \r as a line end too, not just
		// \n (review finding 4).
		body := crlf.Replace(b.String())
		fmt.Fprintf(w, "event: %s\n", event)
		for _, line := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
			fmt.Fprintf(w, "data: %s\n", line)
		}
		_, err := fmt.Fprint(w, "\n")
		flusher.Flush()
		return err == nil
	}
	sendNotices := func() bool {
		ring, standing := s.notices(p)
		return send("notices", "notices", statusView{Notices: ring, Standing: standing})
	}

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	changed := s.st.Changed() // before reading, or a change in between goes unseen
	if !send("tiles", "tiles", statusView{Tiles: s.tiles(p.Lang)}) || !sendNotices() {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if !s.auth.Admitted(r) {
				return
			}
			if !send("tiles", "tiles", statusView{Tiles: s.tiles(p.Lang)}) {
				return
			}
		case <-changed:
			changed = s.st.Changed()
			if !sendNotices() {
				return
			}
		}
	}
}
