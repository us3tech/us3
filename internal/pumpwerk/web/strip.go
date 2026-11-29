package web

import (
	"bytes"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/webui"
	"github.com/us3tech/us3/internal/shared/webui/auth"
)

// stripView is the header strip on every page
// (docs/pumpwerk-header-design.md §4). Every text is worded here; the
// script only puts them in place.
type stripView struct {
	State                string // uploading, reposting, paused, ready
	Paused               bool
	Back                 string // the page the button returns to without a script
	Title, Line, Since   string
	Lanes                []laneView
	Conn                 string
	Curve                webui.CurveView
	Rate                 string
	File, Queue, Running string // "" leaves the row out
	Red                  int    // uploads that need the user; 0 leaves the link out
	NeedYou              string // the link's text
}

type laneView struct {
	Busy, Full            bool
	ElapsedMS, ExpectedMS int64
}

// fullBelow: an article quicker than this would only flicker; its bar
// stands full instead.
const fullBelow = 250 * time.Millisecond

func lanesOf(ls []daemon.Lane) []laneView {
	out := make([]laneView, len(ls))
	for i, l := range ls {
		out[i] = laneView{Busy: l.Busy, Full: l.Busy && l.Expected < fullBelow,
			ElapsedMS: l.Elapsed.Milliseconds(), ExpectedMS: l.Expected.Milliseconds()}
	}
	return out
}

// span is a duration as the strip writes it: seconds below ten minutes,
// hours and minutes above. The units read the same in both languages.
func span(d time.Duration) string {
	d = d.Round(time.Second)
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", s)
	case d < 10*time.Minute:
		return fmt.Sprintf("%d min %d s", m, s)
	case d < time.Hour:
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %d min", h, m)
}

func left(lang string, d time.Duration) string {
	if d <= 0 {
		return i18n.TIn(lang, "estimating …")
	}
	return i18n.TfIn(lang, "%s left", span(d))
}

func about(lang string, d time.Duration) string {
	if d <= 0 {
		return "–"
	}
	return i18n.TfIn(lang, "about %s", span(d))
}

func (s *Server) strip(lang, from string) stripView {
	st := s.d.Status()
	v := stripOf(lang, st, s.d.Lanes(), s.d.Throughput(), s.d.Since(st.RunningSince), s.o.Location, from)
	// The count is part of the fragment too (GET /strip), so the script's
	// refresh keeps an existing link current; the second-by-second event
	// carries texts only and leaves it alone
	// (docs/pumpwerk-aftercare-design.md §2).
	if v.Red = s.redUploads(); v.Red == 1 {
		v.NeedYou = i18n.TIn(lang, "1 upload needs you")
	} else if v.Red > 1 {
		v.NeedYou = i18n.TfIn(lang, "%d uploads need you", v.Red)
	}
	return v
}

// stripOf words the strip from the service's numbers alone, so every state
// can be tested without bringing the service into it.
func stripOf(lang string, st daemon.Status, ls []daemon.Lane, tp []int64, running time.Duration, loc *time.Location, from string) stripView {
	busy := 0
	for _, l := range ls {
		if l.Busy {
			busy++
		}
	}
	v := stripView{Back: from, Paused: st.Paused, Lanes: lanesOf(ls),
		Conn:  i18n.TfIn(lang, "%d of %d connections active", busy, len(ls)),
		Curve: webui.Curve(tp, 5000),
		Rate:  decimal(lang, float64(st.Rate)/1e6, 1) + " MB/s"}
	switch {
	case st.Paused:
		v.State, v.Title = "paused", i18n.TIn(lang, "Paused")
		v.Line = i18n.TIn(lang, "Goes on at the next article; nothing is posted twice.")
		v.Since = i18n.TfIn(lang, "Since %s", st.PausedSince.In(loc).Format("15:04"))
	case st.Current != nil:
		v.State = "uploading"
		v.Title = i18n.TfIn(lang, "Uploading · %s", filepath.Base(st.Current.Source))
		v.Line = i18n.TfIn(lang, "Article %s of %s · group %s", grouped(lang, st.Posted), grouped(lang, st.Total), st.Current.Group)
	case st.Repost != nil:
		v.State = "reposting"
		v.Title = i18n.TfIn(lang, "Reposting · %s", st.Repost.Name)
		v.Line = i18n.TfIn(lang, "Article %s of %s", grouped(lang, st.Repost.Posted), grouped(lang, st.Repost.Total))
	default:
		v.State, v.Title = "ready", i18n.TIn(lang, "Ready")
		switch st.Pending {
		case 0:
			v.Line = i18n.TIn(lang, "The queue is empty.")
		case 1:
			v.Line = i18n.TIn(lang, "One file is waiting.")
		default:
			v.Line = i18n.TfIn(lang, "%d files are waiting.", st.Pending)
		}
	}
	if st.Current != nil {
		v.File, v.Running = left(lang, st.FileETA), span(running)
	}
	if st.Pending > 0 {
		if st.Pending == 1 {
			v.Queue = i18n.TfIn(lang, "%s · one file", about(lang, st.QueueETA))
		} else {
			v.Queue = i18n.TfIn(lang, "%s · %d files", about(lang, st.QueueETA), st.Pending)
		}
	}
	if st.Paused {
		if v.File != "" {
			v.File = i18n.TIn(lang, "paused")
		}
		if v.Queue != "" {
			v.Queue = i18n.TIn(lang, "paused")
		}
		if v.Running != "" {
			v.Running = i18n.TfIn(lang, "paused since %s", st.PausedSince.In(loc).Format("15:04"))
		}
	}
	return v
}

// renderStrip puts the strip into p, for the frame to place under the bar.
func (s *Server) renderStrip(p *webui.Page, from string) {
	sp := *p
	sp.Data = s.strip(p.Lang, from)
	var b bytes.Buffer
	if err := s.ui.Execute(&b, "strip", &sp); err != nil {
		slog.Error("render_failed", "page", "strip", "err", err)
		return
	}
	p.Strip = template.HTML(b.String())
}

// stripPart is the strip as a fragment, for the script after a change.
func (s *Server) stripPart(w http.ResponseWriter, r *http.Request) {
	from := auth.Inside(r.URL.Query().Get("from"))
	p := s.ui.NewPage(r, "")
	p.Data = s.strip(p.Lang, from)
	s.render(w, http.StatusOK, "strip", p)
}

// pauseOrContinue answers the button; without a script it goes back to
// the page it came from (auth.Inside keeps the target on this site). A
// failed write names its kind in the query, for the page's notice.
func (s *Server) pauseOrContinue(act func() error, failed string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		back := auth.Inside(r.PostFormValue("back"))
		if err := act(); err != nil {
			sep := "?"
			if strings.Contains(back, "?") {
				sep = "&"
			}
			back += sep + "strip=" + failed
		}
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
}
