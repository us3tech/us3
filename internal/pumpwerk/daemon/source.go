package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/token"
)

// FileState is what the source page says about a file
// (docs/pumpwerk-ui-design.md §4).
type FileState string

const (
	FileGrowing   FileState = "growing"   // still being written
	FileNew       FileState = "new"       // settled, no job: can be added
	FileQueued    FileState = "queued"    // Position in the queue
	FileUploading FileState = "uploading" // the running job
	FileStopped   FileState = "stopped"   // comes back through Retry
	FileFailed    FileState = "failed"    // comes back through Retry
	FileRefused   FileState = "refused"   // cannot be uploaded: Reason
	FileUploaded  FileState = "uploaded"  // done but still here: no done directory, or the move failed
)

type SourceFile struct {
	Name     string
	Size     int64
	State    FileState
	Position int
	JobID    string
	Reason   string
}

// AddError is why Add took no file. State "" means the name is no file of
// the source directory at all.
type AddError struct {
	Name  string
	State FileState
	Auto  bool // the source is automatic: the watcher enqueues, nobody adds
}

func (e *AddError) Error() string {
	if e.Auto {
		return i18n.Tf("%s cannot be added by hand while the source is automatic.", e.Name)
	}
	if e.State == "" {
		return i18n.Tf("%s is not a file of the source directory.", e.Name)
	}
	return i18n.Tf("%s cannot be added now.", e.Name)
}

// check is what a source must be to become a job: a file, not empty, with
// an extension a token can carry. Enqueue and the source page ask the same.
func check(abs string) (os.FileInfo, error) {
	st, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("source"), err)
	}
	if st.IsDir() {
		return nil, errors.New(i18n.Tf("%s is a directory", abs))
	}
	if st.Size() == 0 {
		return nil, errors.New(i18n.Tf("%s is empty", abs))
	}
	if _, err := token.ExtensionOf(abs); err != nil {
		return nil, err
	}
	return st, nil
}

// eligible is check plus containment: a link in the source directory that
// resolves outside it must not be read on the page's behalf. The check is
// by name and so not atomic with the later read, which is why runJob asks
// again right before opening; the directory is the operator's own
// (docs/pumpwerk-ui-design.md §4).
func eligible(dir, abs string) error {
	if _, err := check(abs); err != nil {
		return err
	}
	return contained(dir, abs)
}

func contained(dir, abs string) error {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(root, real); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New(i18n.Tf("%s leads out of the source directory.", abs))
	}
	return nil
}

// Sources lists the source directory as its page shows it, from the
// watcher's last look: every file at the top level, without partial and
// hidden ones. Nil while nothing is watched.
func (d *Service) Sources() []SourceFile {
	d.mu.Lock()
	w, queue := d.watcher, slices.Clone(d.queue)
	current := ""
	if d.current != nil {
		current = d.current.ID
	}
	d.mu.Unlock()
	if w == nil {
		return nil
	}
	newest := map[string]*state.Job{}
	if all, err := d.store.All(); err == nil {
		for _, a := range all { // newest first
			if newest[a.Source] == nil {
				newest[a.Source] = a
			}
		}
	}
	var out []SourceFile
	for _, f := range w.Files() {
		s := SourceFile{Name: filepath.Base(f.Path), Size: f.Size}
		a := newest[f.Path]
		switch {
		case a == nil && !f.Settled:
			s.State = FileGrowing
		case a == nil:
			s.State = FileNew
			if err := eligible(w.Dir(), f.Path); err != nil {
				s.State, s.Reason = FileRefused, err.Error()
			}
		case a.ID == current || a.Status == state.Running:
			s.State = FileUploading
		case a.Status == state.Pending:
			s.State, s.Position = FileQueued, slices.Index(queue, a.ID)+1
		case a.Status == state.Stopped:
			s.State = FileStopped
		case a.Status == state.Failed:
			s.State = FileFailed
		case a.Status == state.Rejected:
			s.State, s.Reason = FileRefused, a.Error
		default:
			s.State = FileUploaded
		}
		if a != nil {
			s.JobID = a.ID
		}
		out = append(out, s)
	}
	return out
}

// Add enqueues a file of the source directory by name, the source page's
// one way in: only a file that sits there, has settled and has no job.
// addMu keeps two clicks, and Apply's switch to automatic, from making two
// jobs of one file. Only the manual mode adds by hand: in automatic mode the
// watcher's next round would enqueue the same file again.
func (d *Service) Add(name string) (*state.Job, error) {
	d.addMu.Lock()
	defer d.addMu.Unlock()
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return nil, &AddError{Name: name}
	}
	if d.Config().Watch.Mode != config.ModeManual {
		return nil, &AddError{Name: name, Auto: true}
	}
	d.mu.Lock()
	w := d.watcher
	d.mu.Unlock()
	for _, f := range d.Sources() {
		if f.Name != name {
			continue
		}
		if f.State != FileNew {
			return nil, &AddError{Name: name, State: f.State}
		}
		return d.Enqueue(filepath.Join(w.Dir(), name))
	}
	return nil, &AddError{Name: name}
}
