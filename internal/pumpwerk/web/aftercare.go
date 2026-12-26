package web

import (
	"cmp"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// careActions is what the aftercare's buttons ask of the service
// (docs/pumpwerk-aftercare-design.md §3); a test puts a fake in its place.
type careActions interface {
	CheckNow(id string) error
	RepostNow(id string) error
	RescueNow(id string) error
	Acknowledge(id string) error
	Busy(id string) string
}

// stripCells is the strip of an upload of n segments: at most stripWidth
// cells, cell i covering [i*n/c, (i+1)*n/c); a cell is missing when one of its
// segments is in lost. A fixed width keeps a strip of 40 000 articles as
// small as one of 400.
func stripCells(n int, lost state.Ranges) []bool {
	c := min(n, stripWidth)
	cells := make([]bool, c)
	if c == 0 {
		return cells
	}
	cellOf := func(k uint64) int { return int(((k+1)*uint64(c)+uint64(n)-1)/uint64(n)) - 1 }
	for _, r := range lost {
		if r.From >= uint64(n) {
			continue
		}
		for i := cellOf(r.From); i <= cellOf(min(r.To, uint64(n-1))); i++ {
			cells[i] = true
		}
	}
	return cells
}

const stripWidth = 160

type careRow struct {
	ID, Name, Reason, Checked string
	Colour                    daemon.Colour
	Word                      string
}

type careListView struct {
	All  bool
	Top  string
	Rows []careRow
}

type careStrip struct {
	Label, Count string
	Cells        []bool
	// Unknown: checked by an earlier version, whose findings had no ranges
	// (docs/pumpwerk-aftercare-design.md §9 item 19).
	Unknown bool
}

type careView struct {
	ID, Name, Reason, Word            string
	Colour                            daemon.Colour
	Uploaded, Size, Source, LastCheck string
	Folder, Skipped                   string // a version 2 job's file count and what it left out
	Copy                              bool

	Checked bool // a check has been made: strips and cushion exist
	Scale   string
	Thin    string // directory segments down to one copy (Spec §13.7)
	Strips  []careStrip
	NoPAR2  bool
	Unknown string // in place of the cushion, for findings of an earlier version
	Cushion string
	Meter   int
	Over    bool // the loss exceeds the cushion
	Gauge   string

	Repost, Rescue, Check, Ack bool
	Status                     string // the running action, or the deferral
	Busy                       bool   // an action runs: the script fetches the part again
	Live                       bool   // wrapped as a part the script can replace
}

func colourWord(lang string, c daemon.Colour) string {
	switch c {
	case daemon.Green:
		return i18n.TIn(lang, "Complete")
	case daemon.Yellow:
		return i18n.TIn(lang, "Being handled")
	case daemon.Red:
		return i18n.TIn(lang, "Needs you")
	case daemon.Grey:
		return i18n.TIn(lang, "Acknowledged")
	}
	return ""
}

// uploads is every finished upload, newest first: the jobs in aftercare.
func (s *Server) uploads() ([]*state.Job, error) {
	all, err := s.o.Store.All()
	if err != nil {
		return nil, err
	}
	var done []*state.Job
	for _, a := range all {
		if a.Status == state.Done {
			done = append(done, a)
		}
	}
	slices.SortStableFunc(done, func(x, y *state.Job) int { return cmp.Compare(endOf(y), endOf(x)) })
	return done, nil
}

// redUploads is how many uploads need the user, for the header strip.
func (s *Server) redUploads() int {
	cfg, now, n := s.d.Config(), time.Now(), 0
	// The strip has no place for the error; the jobs and aftercare pages
	// answer it themselves.
	uploads, _ := s.uploads()
	for _, a := range uploads {
		if c, _ := daemon.ColourOf(a, cfg, now); c == daemon.Red {
			n++
		}
	}
	return n
}

func (s *Server) careRow(lang string, a *state.Job, c daemon.Colour, r daemon.Reason) careRow {
	row := careRow{ID: a.ID, Name: filepath.Base(a.Source), Reason: daemon.ReasonText(lang, r), Colour: c, Word: colourWord(lang, c)}
	if !a.LastCheck.IsZero() {
		row.Checked = s.when(a.LastCheck)
	}
	return row
}

// careList is the tab: the counts, then red and yellow uploads, red first
// (docs/pumpwerk-aftercare-design.md §2). With all, every upload is a row.
func (s *Server) careList(lang string, all bool) (careListView, error) {
	cfg, now := s.d.Config(), time.Now()
	counts := map[daemon.Colour]int{}
	var red, yellow, rows []careRow
	uploads, err := s.uploads()
	if err != nil {
		return careListView{}, err
	}
	for _, a := range uploads {
		c, r := daemon.ColourOf(a, cfg, now)
		counts[c]++
		row := s.careRow(lang, a, c, r)
		switch {
		case all:
			rows = append(rows, row)
		case c == daemon.Red:
			red = append(red, row)
		case c == daemon.Yellow:
			yellow = append(yellow, row)
		}
	}
	if !all {
		rows = append(red, yellow...)
	}
	return careListView{All: all, Rows: rows,
		Top: i18n.TfIn(lang, "%d complete · %d being handled · %d need you · %d acknowledged",
			counts[daemon.Green], counts[daemon.Yellow], counts[daemon.Red], counts[daemon.Grey])}, nil
}

func (s *Server) careListPage(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "aftercare")
	if r.URL.Query().Get("notice") == "gone" {
		p.Error, p.ErrorKind = i18n.TIn(p.Lang, "This job no longer exists."), "gone"
	}
	v, err := s.careList(p.Lang, false)
	if err != nil {
		storeFailed(w, err)
		return
	}
	p.Data = v
	s.render(w, http.StatusOK, "aftercare", p)
}

func (s *Server) careAllPage(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "aftercare")
	v, err := s.careList(p.Lang, true)
	if err != nil {
		storeFailed(w, err)
		return
	}
	p.Data = v
	s.render(w, http.StatusOK, "aftercare", p)
}

func missingCount(lang string, n int) string {
	switch n {
	case 0:
		return i18n.TIn(lang, "Nothing missing.")
	case 1:
		return i18n.TIn(lang, "One article missing.")
	}
	return i18n.TfIn(lang, "%d articles missing.", n)
}

// careView is an upload's page (docs/pumpwerk-aftercare-design.md §3).
func (s *Server) careView(lang string, a *state.Job, cfg config.Config) careView {
	c, r := daemon.ColourOf(a, cfg, time.Now())
	v := careView{ID: a.ID, Name: filepath.Base(a.Source), Reason: daemon.ReasonText(lang, r), Colour: c, Word: colourWord(lang, c),
		Uploaded: s.when(time.Unix(0, endOf(a))), Size: size(lang, a.Size), Copy: a.Token != "",
		Checked: !a.LastCheck.IsZero()}
	if n := a.NSeg + a.NPar2; n > 0 {
		v.Size = i18n.TfIn(lang, "%s · %s articles", v.Size, grouped(lang, n))
	}
	if a.Version() == 2 {
		v.Folder = i18n.TfIn(lang, "%d files", a.Files)
		if a.Files == 1 {
			v.Folder = i18n.TIn(lang, "One file")
		}
		switch {
		case a.Skipped == 1:
			v.Skipped = i18n.TIn(lang, "One entry was left out: a symbolic link, a special file or a hidden name.")
		case a.Skipped > 1:
			v.Skipped = i18n.TfIn(lang, "%d entries were left out: symbolic links, special files or hidden names.", a.Skipped)
		}
	}
	switch a.Repairable {
	case "source":
		v.Source = i18n.TIn(lang, "There, unchanged.")
	case "par2", "none":
		v.Source = i18n.TIn(lang, "Gone or changed.")
	default:
		v.Source = i18n.TIn(lang, "Not checked yet.")
	}
	v.LastCheck = i18n.TIn(lang, "Not checked yet.")
	if v.Checked {
		v.LastCheck = s.when(a.LastCheck)
		s.strips(lang, a, cfg, &v)
		s.cushion(lang, a, &v)
		switch {
		case a.DirThin == 1:
			v.Thin = i18n.TIn(lang, "One directory segment is down to one copy.")
		case a.DirThin > 1:
			v.Thin = i18n.TfIn(lang, "%d directory segments are down to one copy.", a.DirThin)
		}
	}

	missing := a.SegmentsMissing > 0 || a.PAR2Missing > 0
	// A copy needs neither the source nor PAR2, so the button stands for it
	// whatever became of the source.
	v.Repost = v.Checked && (missing && a.Repairable == "source" || a.DirThin > 0)
	v.Rescue = v.Checked && a.SegmentsMissing > 0 && a.Repairable == "par2"
	v.Check = true
	v.Ack = c == daemon.Red
	paused, _ := s.d.Paused()
	switch busy := s.care.Busy(a.ID); {
	case busy != "":
		// Each would be refused as ErrBusy; Acknowledged reads nothing and
		// stays (§3) — unless it is the action running.
		v.Repost, v.Rescue, v.Check = false, false, false
		v.Ack = v.Ack && busy != daemon.BusyAcknowledging
		v.Status, v.Busy, v.Live = busyText(lang, busy), true, true
	case a.RepostDue && paused:
		v.Status = i18n.TIn(lang, "Deferred while paused.")
	}
	return v
}

func (s *Server) strips(lang string, a *state.Job, cfg config.Config, v *careView) {
	cells := min(a.NSeg, stripWidth)
	switch {
	case cells == 0:
	case cells == a.NSeg:
		v.Scale = i18n.TIn(lang, "One cell is one segment, from the start of the file to its end.")
	default:
		v.Scale = i18n.TfIn(lang, "One cell ≈ %s segments, from the start of the file to its end.", grouped(lang, a.NSeg/cells))
	}
	first := careStrip{Label: i18n.TfIn(lang, "Upload server · %s", cfg.Server.ReadHost),
		Count: missingCount(lang, a.SegmentsMissing), Cells: stripCells(a.NSeg, a.LostSegments)}
	if !a.FindingsKnown {
		first = careStrip{Label: first.Label, Count: unknownText(lang), Unknown: true}
	}
	v.Strips = append(v.Strips, first)
	if cfg.Second.On() {
		second := careStrip{Label: i18n.TfIn(lang, "Second provider · %s", cfg.Second.Host),
			Count: i18n.TIn(lang, "Not checked yet."), Cells: stripCells(a.NSeg, nil)}
		switch {
		case a.SecondLastCheck.IsZero():
		case !a.SecondFindingsKnown:
			second.Count, second.Cells, second.Unknown = unknownText(lang), nil, true
		default:
			// SecondMissing counts PAR2 parts too; the cells show segments.
			second.Count, second.Cells = missingCount(lang, a.SecondLostSegments.Count()), stripCells(a.NSeg, a.SecondLostSegments)
		}
		v.Strips = append(v.Strips, second)
	}
}

// cushion is the PAR2 meter, in blocks on both sides
// (docs/pumpwerk-aftercare-design.md §6, §9 item 8).
func (s *Server) cushion(lang string, a *state.Job, v *careView) {
	if a.NPar2 == 0 {
		v.NoPAR2 = true
		return
	}
	if !a.FindingsKnown {
		v.Unknown = unknownText(lang)
		return
	}
	lost, left := a.CushionLost, a.CushionLeft
	v.Cushion = i18n.TfIn(lang, "%d blocks missing — PAR2 covers up to %d", lost, left)
	if lost == 1 {
		v.Cushion = i18n.TfIn(lang, "1 block missing — PAR2 covers up to %d", left)
	}
	v.Over = lost > left
	switch {
	case lost == 0:
		v.Meter, v.Gauge = 0, "green"
	case v.Over || left <= 0:
		v.Meter, v.Gauge = 100, "red"
	default:
		v.Meter, v.Gauge = max(lost*100/left, 1), "yellow" // a loss shows, however small
	}
}

func unknownText(lang string) string { return i18n.TIn(lang, "Shown after the next check.") }

func busyText(lang, busy string) string {
	switch busy {
	case daemon.BusyChecking:
		return i18n.TIn(lang, "Checking …")
	case daemon.BusyReposting:
		return i18n.TIn(lang, "Reposting …")
	case daemon.BusyRescuing:
		return i18n.TIn(lang, "Rescuing from PAR2 …")
	case daemon.BusyAcknowledging:
		return i18n.TIn(lang, "Acknowledging …")
	}
	return ""
}

// careNotice is a button's answer as the page says it, in the page's
// language: the service's errors carry the process language's text, so
// the kind travels and the sentence is made here. bad marks a refusal.
func careNotice(lang, kind string, a *state.Job, cfg config.Config) (text string, bad bool) {
	switch kind {
	case "checking":
		return busyText(lang, daemon.BusyChecking), false
	case "reposting":
		return busyText(lang, daemon.BusyReposting), false
	case "rescuing":
		return busyText(lang, daemon.BusyRescuing), false
	case "deferred":
		return i18n.TIn(lang, "Deferred while paused."), false
	case "acknowledged":
		return i18n.TIn(lang, "Acknowledged; the upload stays grey until its finding changes."), false
	case "busy":
		return i18n.TIn(lang, "An action for this upload is already running."), true
	case "uploading":
		return i18n.TIn(lang, "An upload is running; try again when it has finished."), true
	case "notdone":
		return i18n.TIn(lang, "The upload has not finished yet."), true
	case "notred":
		return i18n.TIn(lang, "Only an upload that needs attention can be acknowledged."), true
	case "nothing":
		return i18n.TIn(lang, "The last check found nothing missing."), true
	case "nosource":
		return i18n.TIn(lang, "The source is gone or has changed, so the missing articles cannot be reposted from it."), true
	case "sourcethere":
		return i18n.TIn(lang, "The source is there; repost the missing articles from it instead of a rescue from PAR2."), true
	case "beyond":
		return i18n.TIn(lang, "PAR2 can no longer repair the upload."), true
	case "cap":
		return i18n.TfIn(lang, "The cap is reached: %d of %d reposts made.", a.Reposts, cfg.Aftercare.MaxReposts), true
	case "failed":
		return i18n.TIn(lang, "This could not be changed. Reload the page and try again."), true
	}
	return "", false
}

func (s *Server) carePage(w http.ResponseWriter, r *http.Request) {
	a, err := s.o.Store.Read(r.PathValue("id"))
	if err != nil || a.Status != state.Done {
		http.NotFound(w, r)
		return
	}
	p := s.newPage(r, "aftercare")
	cfg := s.d.Config()
	v := s.careView(p.Lang, a, cfg)
	kind := r.URL.Query().Get("notice")
	switch text, bad := careNotice(p.Lang, kind, a, cfg); {
	case bad:
		p.Error, p.ErrorKind = text, kind
	case text != v.Status: // the page says it once
		p.Flash = text
	}
	p.Data = v
	s.render(w, http.StatusOK, "aftercare-upload", p)
}

// careLive is the page's changing part alone, for the script to put in place
// of the old one while an action runs.
func (s *Server) careLive(w http.ResponseWriter, r *http.Request) {
	a, err := s.o.Store.Read(r.PathValue("id"))
	if err != nil || a.Status != state.Done {
		http.NotFound(w, r)
		return
	}
	p := s.newPage(r, "aftercare")
	v := s.careView(p.Lang, a, s.d.Config())
	v.Live = true // the last fetch, after the action, must still replace the busy one
	p.Data = v
	s.render(w, http.StatusOK, "aftercare-live", p)
}

// careAct answers a button with the upload's page and the notice of what
// happened; the work itself runs in the background (§3).
func (s *Server) careAct(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if s.gone(id) {
			http.Redirect(w, r, "/aftercare?notice=gone", http.StatusSeeOther)
			return
		}
		var err error
		started := action
		switch action {
		case "check":
			err, started = s.care.CheckNow(id), "checking"
		case "repost":
			err, started = s.care.RepostNow(id), "reposting"
		case "rescue":
			err, started = s.care.RescueNow(id), "rescuing"
		case "ack":
			err, started = s.care.Acknowledge(id), "acknowledged"
		}
		notice := started
		if err != nil {
			notice = s.refusal(err)
		} else if paused, _ := s.d.Paused(); paused && (action == "repost" || action == "rescue") {
			notice = "deferred"
		}
		http.Redirect(w, r, "/aftercare/"+url.PathEscape(id)+"?notice="+notice, http.StatusSeeOther)
	}
}

// refusal is the notice kind of a button the service refused.
func (s *Server) refusal(err error) string {
	for _, k := range []struct {
		err  error
		kind string
	}{
		{daemon.ErrBusy, "busy"}, {daemon.ErrUploading, "uploading"}, {daemon.ErrNotDone, "notdone"},
		{daemon.ErrNotRed, "notred"}, {daemon.ErrNothingMissing, "nothing"}, {daemon.ErrNoSource, "nosource"},
		{daemon.ErrSourceThere, "sourcethere"}, {daemon.ErrBeyondPAR2, "beyond"},
	} {
		if errors.Is(err, k.err) {
			return k.kind
		}
	}
	// The cap's error carries its numbers in the process language; the page
	// counts them again in its own.
	var capped *daemon.CapError
	if errors.As(err, &capped) {
		return "cap"
	}
	return "failed"
}
