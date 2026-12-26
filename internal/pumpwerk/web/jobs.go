package web

import (
	"bytes"
	"cmp"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nzb"
	"github.com/us3tech/us3/internal/shared/nzblnk"
	"github.com/us3tech/us3/internal/shared/token"
)

type jobsView struct {
	Log      bool // /log is served: the page links to it
	NoServer bool // no user set: posting fails until the server card is filled in
	Running  *runningView
	Queue    []queueRow
	Finished []finishedRow
}

type runningView struct {
	ID, Name, Size, Line string
	Percent              int
	Notice               string
}

type queueRow struct {
	ID, Name, Size, ETA string // ETA "" while there is no estimate
	Pos, Up, Down       int    // Up and Down: the positions ↑ and ↓ post, counted from 0
	First, Last         bool
	Notice              string
}

type finishedRow struct {
	ID, Name, Size, When, Line string
	Second                     string // "" while the check is off or has not begun
	SecondBad                  bool
	Copy, Retry                bool
	Care                       bool // an upload: its name links to the aftercare page
	Notice                     string
}

// progressLine is the running job's line under its bar, in lang; the
// event stream sends the same line (docs/pumpwerk-ui-design.md §1).
func progressLine(lang string, st daemon.Status) string {
	if st.Current == nil || st.Total == 0 {
		return i18n.TIn(lang, "Preparing the upload.")
	}
	pct, posted, total := percent(st.Posted, st.Total), grouped(lang, st.Posted), grouped(lang, st.Total)
	if tok, err := token.ParseToken(st.Current.Token); err == nil && tok.Recovery > 0 {
		return i18n.TfIn(lang, "%d %% · %s of %s articles · PAR2 alongside (%d %%)", pct, posted, total, tok.Recovery)
	}
	return i18n.TfIn(lang, "%d %% · %s of %s articles", pct, posted, total)
}

func (s *Server) finishedLine(lang string, a *state.Job) string {
	switch a.Status {
	case state.Failed:
		return i18n.TfIn(lang, "Failed: %s", a.Error)
	case state.Stopped:
		return i18n.TIn(lang, "Stopped.")
	case state.Rejected:
		return i18n.TfIn(lang, "Cannot be uploaded: %s", a.Error)
	}
	if a.LastCheck.IsZero() {
		return i18n.TIn(lang, "Not checked yet.")
	}
	when := s.when(a.LastCheck)
	if a.SegmentsMissing == 0 && a.PAR2Missing == 0 {
		return i18n.TfIn(lang, "Complete at the check on %s.", when)
	}
	switch a.Repairable {
	case "source":
		return i18n.TfIn(lang, "%d segments and %d PAR2 parts missing at the check on %s; repairable from the source.", a.SegmentsMissing, a.PAR2Missing, when)
	case "par2":
		return i18n.TfIn(lang, "%d segments and %d PAR2 parts missing at the check on %s; repairable from PAR2.", a.SegmentsMissing, a.PAR2Missing, when)
	}
	return i18n.TfIn(lang, "%d segments and %d PAR2 parts missing at the check on %s; no longer repairable.", a.SegmentsMissing, a.PAR2Missing, when)
}

// since is how long after the upload: the strip's span below 48 hours,
// whole days above.
func since(lang string, d time.Duration) string {
	if d < 48*time.Hour {
		return span(d)
	}
	return i18n.TfIn(lang, "%d days", int(d/(24*time.Hour)))
}

// secondLine is the line under a finished job about the second provider
// (docs/pumpwerk-second-provider-design.md §5); bad marks a finding or a
// check that could not be made.
func (s *Server) secondLine(lang string, a *state.Job, cfg config.Config) (line string, bad bool) {
	if !cfg.Second.On() || a.SecondState == "" {
		return "", false
	}
	host := a.SecondHost
	if host == "" {
		host = cfg.Second.Host
	}
	clock := func(t time.Time) string { return t.In(s.o.Location).Format("15:04") }
	switch a.SecondState {
	case state.SecondWaiting:
		next := clock(daemon.SecondNext(a, cfg.Second.Grace()))
		if a.SecondError != "" {
			return i18n.TfIn(lang, "Waiting for %s: the last check did not go through (%s); next check at %s.", host, reason(a.SecondError), next), false
		}
		if a.SecondLastCheck.IsZero() {
			return i18n.TfIn(lang, "Waiting for %s; first check at %s.", host, next), false
		}
		return i18n.TfIn(lang, "Waiting for %s: %d articles not there yet; next check at %s.", host, a.SecondMissing, next), false
	case state.SecondOK:
		return i18n.TfIn(lang, "Confirmed at %s %s after the upload.", host, since(lang, a.SecondConfirmed.Sub(a.SecondSince))), false
	case state.SecondProblem:
		return i18n.TfIn(lang, "%d articles missing at %s %s after the upload.", a.SecondMissing, host, since(lang, a.SecondLastCheck.Sub(a.SecondSince))), true
	case state.SecondUnchecked:
		return i18n.TfIn(lang, "Not checked at %s: %s.", host, reason(a.SecondError)), true
	}
	return "", false
}

// reason is an error text set into a sentence that ends with its own period.
func reason(err string) string {
	return strings.TrimRight(strings.TrimSpace(err), ". ")
}

func jobNotice(lang, kind string) string {
	switch kind {
	case "queued":
		return i18n.TIn(lang, "This job is already in the queue or running.")
	case "uploaded":
		return i18n.TIn(lang, "This job is uploaded; there is nothing to retry.")
	case "refused":
		return i18n.TIn(lang, "This job was turned down; retrying would not change that.")
	case "waiting":
		return i18n.TIn(lang, "This job is no longer waiting.")
	case "ended":
		return i18n.TIn(lang, "This job is no longer running.")
	}
	return ""
}

// endOf is when a job ended, or was created if it never did.
func endOf(a *state.Job) int64 {
	if a.Finished.IsZero() {
		return a.Created.UnixNano()
	}
	return a.Finished.UnixNano()
}

// jobs is the page's data. noticeID gets the notice text at its row.
func (s *Server) jobs(lang, noticeID, notice string) (jobsView, error) {
	st := s.d.Status()
	all, err := s.o.Store.All()
	if err != nil {
		return jobsView{}, err
	}
	byID := map[string]*state.Job{}
	for _, a := range all {
		byID[a.ID] = a
	}
	cfg := s.d.Config()
	user, _ := cfg.Server.Credentials()
	v := jobsView{NoServer: user == "", Log: s.o.LogPath != ""}
	if c := st.Current; c != nil {
		v.Running = &runningView{ID: c.ID, Name: filepath.Base(c.Source), Size: amount(lang, c.Size, c.Version() == 2, c.Files),
			Percent: percent(st.Posted, st.Total), Line: progressLine(lang, st)}
		if c.ID == noticeID {
			v.Running.Notice = notice
		}
	}
	queue := s.d.Queue()
	for i, id := range queue {
		a := byID[id]
		if a == nil {
			continue
		}
		r := queueRow{ID: id, Name: filepath.Base(a.Source), Size: amount(lang, a.Size, a.Version() == 2, a.Files),
			Pos: i + 1, Up: i - 1, Down: i + 1, First: i == 0, Last: i == len(queue)-1}
		if i < len(st.QueueETAs) && st.QueueETAs[i] > 0 {
			r.ETA = about(lang, st.QueueETAs[i])
		}
		if id == noticeID {
			r.Notice = notice
		}
		v.Queue = append(v.Queue, r)
	}
	var ended []*state.Job
	for _, a := range all {
		if a.Status == state.Done || a.Status == state.Failed || a.Status == state.Stopped || a.Status == state.Rejected {
			ended = append(ended, a)
		}
	}
	slices.SortStableFunc(ended, func(x, y *state.Job) int { return cmp.Compare(endOf(y), endOf(x)) }) // newest first
	for _, a := range ended {
		r := finishedRow{ID: a.ID, Name: filepath.Base(a.Source), Size: amount(lang, a.Size, a.Version() == 2, a.Files),
			When: s.when(time.Unix(0, endOf(a))), Line: s.finishedLine(lang, a),
			Care: a.Status == state.Done, Copy: a.Status == state.Done && a.Token != "", Retry: a.Status == state.Failed || a.Status == state.Stopped}
		r.Second, r.SecondBad = s.secondLine(lang, a, cfg)
		if a.ID == noticeID {
			r.Notice = notice
		}
		v.Finished = append(v.Finished, r)
	}
	return v, nil
}

// storeFailed answers a page whose jobs could not be read: an empty list
// in its place would claim there are none.
func storeFailed(w http.ResponseWriter, err error) {
	slog.Error("store_read_failed", "err", err)
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}

func (s *Server) jobsPage(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "jobs")
	q := r.URL.Query()
	id, kind := q.Get("job"), q.Get("notice")
	if kind == "gone" {
		p.Error, p.ErrorKind = i18n.TIn(p.Lang, "This job no longer exists."), "gone"
	}
	v, err := s.jobs(p.Lang, id, jobNotice(p.Lang, kind))
	if err != nil {
		storeFailed(w, err)
		return
	}
	p.Data = v
	s.render(w, http.StatusOK, "jobs", p)
}

// jobsParts is the three lists as one fragment, for the script to put in
// place of the old ones (docs/pumpwerk-ui-design.md §1).
func (s *Server) jobsParts(w http.ResponseWriter, r *http.Request) {
	p := s.ui.NewPage(r, "jobs")
	v, err := s.jobs(p.Lang, "", "")
	if err != nil {
		storeFailed(w, err)
		return
	}
	p.Data = v
	s.render(w, http.StatusOK, "parts", p)
}

// back answers an action with the page it came from; a refused one names
// its notice for the row (docs/pumpwerk-ui-design.md §7) — on the source
// page the row is the job's file.
func (s *Server) back(w http.ResponseWriter, r *http.Request, id, notice string) {
	target := "/"
	if r.PostFormValue("from") == "source" {
		target = "/source"
		if notice != "" {
			if a, err := s.o.Store.Read(id); err == nil && notice != "gone" {
				target += "?file=" + url.QueryEscape(filepath.Base(a.Source)) + "&notice=" + notice
			} else {
				target += "?notice=jobgone"
			}
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	if notice != "" {
		target += "?job=" + url.QueryEscape(id) + "&notice=" + notice
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// gone checks first that the job exists at all; a notice for a row that
// is not there would say nothing.
func (s *Server) gone(id string) bool {
	_, err := s.o.Store.Read(id)
	return err != nil
}

func (s *Server) cancel(do func(id string) error, notice string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		switch {
		case s.gone(id):
			s.back(w, r, id, "gone")
		case do(id) != nil:
			s.back(w, r, id, notice)
		default:
			s.back(w, r, id, "")
		}
	}
}

func (s *Server) retry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.gone(id) {
		s.back(w, r, id, "gone")
		return
	}
	if err := s.d.Retry(id); err != nil {
		a, _ := s.o.Store.Read(id)
		notice := "queued"
		switch {
		case a == nil:
			notice = "gone"
		case a.Status == state.Done:
			notice = "uploaded"
		case a.Status == state.Rejected:
			notice = "refused"
		}
		s.back(w, r, id, notice)
		return
	}
	s.back(w, r, id, "")
}

func (s *Server) move(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	pos, err := strconv.Atoi(r.PostFormValue("pos"))
	if err != nil {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	switch {
	case s.gone(id):
		s.back(w, r, id, "gone")
	case s.d.Move(id, pos) != nil:
		s.back(w, r, id, "waiting")
	default:
		s.back(w, r, id, "")
	}
}

// uploaded is a finished job's token, or false: link, token and NZB exist
// for nothing else.
func (s *Server) uploaded(id string) (*state.Job, token.Token, bool) {
	a, err := s.o.Store.Read(id)
	if err != nil || a.Status != state.Done || a.Token == "" {
		return nil, token.Token{}, false
	}
	tok, err := token.ParseToken(a.Token)
	return a, tok, err == nil
}

// link is the one way a link or token leaves a page: fetched on a click,
// never written into the HTML, so neither ends up in the browser's
// history or a screenshot (docs/pumpwerk-ui-design.md §5). Nothing here
// logs it.
func (s *Server) link(w http.ResponseWriter, r *http.Request) {
	a, tok, ok := s.uploaded(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	out := nzblnk.Link{Title: daemon.LinkTitle(a), Token: tok}.String()
	if r.PostFormValue("what") == "token" {
		out = a.Token
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, out)
}

// nzbFile is what pmpwrk nzb writes for the same token, with the job's
// group and sender (docs/pumpwerk-ui-design.md §5).
func (s *Server) nzbFile(w http.ResponseWriter, r *http.Request) {
	a, tok, ok := s.uploaded(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	cfg := s.d.Config()
	group, from := a.Group, a.From
	if group == "" {
		group = cfg.Upload.Group
	}
	if from == "" {
		from = cfg.Upload.From
	}
	var b bytes.Buffer
	if err := nzb.Write(&b, tok, nzb.Options{Group: group, Poster: from, Name: tok.ArticleName(), WithPassword: true}); err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-nzb")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": daemon.LinkTitle(a) + ".nzb"}))
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b.Bytes())
}
