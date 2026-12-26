package web

import (
	"bytes"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/webui"
	"github.com/us3tech/us3/internal/turbine/pool"
	"github.com/us3tech/us3/internal/turbine/status"
)

type statusView struct {
	Tiles    tilesView
	Notices  []noticeView
	Standing []noticeView
	Calm     bool   // no warning stands; the headline says so
	DAV      string // the address to copy, as the browser reached us
	Mount    string
	Log      bool
}

type tilesView struct {
	Rate       string // MB/s of the last second
	RateBytes  int64
	Peak, Mean string // MB/s of the last minute
	Bars       []int  // per sample, percent of webui.CurveScale
	Busy       int
	Size       int
	BusyPct    int
	Segments   []bool // one per connection, nil above maxSegments
	Total      string // GB since the start
}

// Above this many connections the segments get too thin to tell apart;
// the meter shows one bar instead (docs/web-design.md §5.3).
const maxSegments = 16

// Older and Now split the bars for the page: the newest one is drawn in
// full accent colour.
func (v tilesView) Older() []int {
	if len(v.Bars) == 0 {
		return nil
	}
	return v.Bars[:len(v.Bars)-1]
}

func (v tilesView) Now() int {
	if len(v.Bars) == 0 {
		return 0
	}
	return v.Bars[len(v.Bars)-1]
}

// Heights is the bars for the script, comma-separated.
func (v tilesView) Heights() string {
	s := make([]string, len(v.Bars))
	for i, h := range v.Bars {
		s[i] = strconv.Itoa(h)
	}
	return strings.Join(s, ",")
}

type noticeView struct {
	Time string
	Text string
	Kind string // "gap", "giveup", "server" or "mount"
	Tag  string
	Key  string // standing notices: "news" or "mount"
}

// crlf turns every line ending an SSE fragment might contain into a plain
// \n before it is split into "data:" lines: EventSource treats a lone \r as
// a line end too, and a title can carry one (review finding 4).
var crlf = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func (s *Server) tiles(lang string) tilesView {
	return newTiles(lang, s.st.Throughput(), s.conns.Stats(), s.st.Total())
}

func newTiles(lang string, tp []int64, st pool.Stats, total int64) tilesView {
	v := tilesView{
		Busy: st.Busy, Size: st.Size,
		Total: decimal(lang, float64(total)/1e9, 2),
	}
	if len(tp) > 0 {
		v.RateBytes = tp[len(tp)-1]
	}
	v.Rate = decimal(lang, float64(v.RateBytes)/1e6, 1)
	scale := webui.CurveScale(tp)
	var peak, sum int64
	v.Bars = make([]int, len(tp))
	for i, b := range tp {
		v.Bars[i] = int(math.Round(float64(b) / scale * 100))
		peak = max(peak, b)
		sum += b
	}
	v.Peak = decimal(lang, float64(peak)/1e6, 1)
	v.Mean = decimal(lang, float64(sum)/float64(max(len(tp), 1))/1e6, 1)
	if st.Size > 0 {
		v.BusyPct = st.Busy * 100 / st.Size
	}
	if st.Size > 0 && st.Size <= maxSegments {
		v.Segments = make([]bool, st.Size)
		for i := range min(st.Busy, st.Size) {
			v.Segments[i] = true
		}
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

// noticeKind is the kind a notice's card carries and the tag it shows
// (docs/web-design.md §5.3).
func noticeKind(lang string, k status.Kind) (kind, tag string) {
	switch k {
	case status.Gap:
		return "gap", i18n.TIn(lang, "Gap")
	case status.GiveUp:
		return "giveup", i18n.TIn(lang, "Incomplete")
	case status.NewsServer:
		return "server", i18n.TIn(lang, "Server")
	case status.Mount:
		return "mount", i18n.TIn(lang, "Folder")
	}
	return "", ""
}

func (s *Server) notices(p *page) (ring, standing []noticeView) {
	view := func(n status.Notice) noticeView {
		v := noticeView{Text: s.noticeText(p, n)}
		v.Kind, v.Tag = noticeKind(p.Lang, n.Kind)
		return v
	}
	for _, n := range s.st.Notices() {
		v := view(n)
		v.Time = n.At.Format("15:04:05")
		ring = append(ring, v)
	}
	for _, n := range s.st.Standing() {
		v := view(n)
		v.Key = "news"
		if n.Kind == status.Mount {
			v.Key = "mount"
		}
		standing = append(standing, v)
	}
	return ring, standing
}

func (s *Server) statusPage(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "status")
	v := statusView{Tiles: s.tiles(p.Lang), DAV: "http://" + r.Host + "/dav/"}
	v.Notices, v.Standing = s.notices(p)
	v.Calm = len(v.Standing) == 0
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
		return send("notices", "notices", statusView{Notices: ring, Standing: standing, Calm: len(standing) == 0})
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
