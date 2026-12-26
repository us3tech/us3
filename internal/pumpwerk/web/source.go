package web

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/shared/i18n"
)

type sourceView struct {
	Dir     string // "" without a source directory
	Manual  bool
	Locked  bool // Watch.Mode is written with ${…}: only the file switches it
	Settle  int
	New     int // files a switch to automatic would enqueue
	DoneDir string
	Files   []sourceRow
	Addable bool // at least one file can be chosen
	Error   string
	Kind    string
}

type sourceRow struct {
	Name, Size, State, Kind string // Kind is the daemon's state, for the badge's colour
	Addable                 bool
	RetryID                 string // a stopped or failed file's job
	Notice                  string
}

func fileState(lang string, f daemon.SourceFile) string {
	switch f.State {
	case daemon.FileGrowing:
		return i18n.TIn(lang, "Still being written")
	case daemon.FileNew:
		return i18n.TIn(lang, "New")
	case daemon.FileQueued:
		return i18n.TfIn(lang, "In the queue · position %d", f.Position)
	case daemon.FileUploading:
		return i18n.TIn(lang, "Uploading")
	case daemon.FileStopped:
		return i18n.TIn(lang, "Stopped")
	case daemon.FileFailed:
		return i18n.TIn(lang, "Failed")
	case daemon.FileRefused:
		return i18n.TfIn(lang, "Cannot be uploaded: %s", f.Reason)
	}
	return i18n.TIn(lang, "Uploaded")
}

// fileNotice is the sentence at a file's or folder's row: an add that was
// refused, or a Retry posted from this page (whose kinds are the jobs page's).
func fileNotice(lang, kind string, folder bool) string {
	if folder {
		switch kind {
		case "taken":
			return i18n.TIn(lang, "This folder already has a job.")
		case "retry":
			return i18n.TIn(lang, "This folder comes back through Retry.")
		case "growing":
			return i18n.TIn(lang, "This folder is still being written.")
		case "refused":
			return i18n.TIn(lang, "This folder cannot be uploaded.")
		}
	}
	switch kind {
	case "taken":
		return i18n.TIn(lang, "This file already has a job.")
	case "retry":
		return i18n.TIn(lang, "This file comes back through Retry.")
	case "growing":
		return i18n.TIn(lang, "This file is still being written.")
	case "refused":
		return i18n.TIn(lang, "This file cannot be uploaded.")
	case "auto":
		return i18n.TIn(lang, "Files are not added by hand while the source is automatic.")
	}
	return jobNotice(lang, kind)
}

// source is the page's data; the row of noticeFile gets the notice of
// noticeKind.
func (s *Server) source(lang, noticeFile, noticeKind string) sourceView {
	cfg := s.d.Config()
	_, locked := cfg.Locked("Watch.Mode")
	v := sourceView{Dir: cfg.InDir, Manual: cfg.Watch.Mode == config.ModeManual, Locked: locked,
		Settle: cfg.Watch.SettleSeconds, DoneDir: cfg.DoneDir}
	for _, f := range s.d.Sources() {
		r := sourceRow{Name: f.Name, Size: amount(lang, f.Size, f.Dir, f.Files), State: fileState(lang, f), Kind: string(f.State),
			Addable: v.Manual && f.State == daemon.FileNew}
		if f.State == daemon.FileStopped || f.State == daemon.FileFailed {
			r.RetryID = f.JobID
		}
		if f.State == daemon.FileNew {
			v.New++
		}
		if f.Name == noticeFile {
			r.Notice = fileNotice(lang, noticeKind, f.Dir)
		}
		v.Addable = v.Addable || r.Addable
		v.Files = append(v.Files, r)
	}
	return v
}

func (s *Server) sourcePage(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "source")
	q := r.URL.Query()
	switch q.Get("notice") {
	case "gone":
		p.Error, p.ErrorKind = i18n.TIn(p.Lang, "This file is no longer in the source directory."), "gone"
	case "jobgone":
		p.Error, p.ErrorKind = i18n.TIn(p.Lang, "This job no longer exists."), "gone"
	}
	p.Data = s.source(p.Lang, q.Get("file"), q.Get("notice"))
	s.render(w, http.StatusOK, "source", p)
}

// sourceFiles is the file list as a fragment, for the script to put in
// place of the old one.
func (s *Server) sourceFiles(w http.ResponseWriter, r *http.Request) {
	p := s.ui.NewPage(r, "source")
	p.Data = s.source(p.Lang, "", "")
	s.render(w, http.StatusOK, "files", p)
}

// addFiles adds one file ("+") or the chosen ones; the first that cannot
// be added stops there with its notice (docs/pumpwerk-ui-design.md §7).
// The names go to daemon.Add as they came: it alone decides what is a
// file of the source directory, so nothing here ever opens a path.
func (s *Server) addFiles(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	names := r.PostForm["file"]
	if one, ok := r.PostForm["one"]; ok {
		names = one
	}
	for _, name := range names {
		_, err := s.d.Add(name)
		if err == nil {
			continue
		}
		kind := "gone"
		var ae *daemon.AddError
		if errors.As(err, &ae) {
			switch {
			case ae.Auto:
				kind = "auto"
			case ae.State == "":
			case ae.State == daemon.FileGrowing:
				kind = "growing"
			case ae.State == daemon.FileRefused:
				kind = "refused"
			case ae.State == daemon.FileStopped, ae.State == daemon.FileFailed:
				kind = "retry"
			default:
				kind = "taken"
			}
		}
		http.Redirect(w, r, "/source?file="+url.QueryEscape(name)+"&notice="+kind, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/source", http.StatusSeeOther)
}

func (s *Server) setMode(w http.ResponseWriter, r *http.Request) {
	mode := r.PostFormValue("mode")
	if mode != config.ModeAuto && mode != config.ModeManual {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	if _, err := s.save(map[string]string{"Watch.Mode": mode}); err != nil {
		p := s.newPage(r, "source")
		v := s.source(p.Lang, "", "")
		v.Kind, v.Error = explainSave(p.Lang, err)
		p.Data = v
		s.render(w, http.StatusUnprocessableEntity, "source", p)
		return
	}
	http.Redirect(w, r, "/source", http.StatusSeeOther)
}
