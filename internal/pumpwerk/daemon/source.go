package daemon

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/pumpwerk/watch"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/sevenz"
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
	Size     int64 // a folder's: the sum of its files
	Dir      bool
	Files    int // a folder's files with content, as far as known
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

// intake is what check learns about a source that may become a job.
type intake struct {
	format  uint8
	size    int64 // the file's, or for version 2 the sum of the entries'
	files   int   // version 2: the entries with content
	skipped int   // version 2: links and special files left out
	dir     bool
}

// check is what a source must be to become a job. A file must not be empty
// and, for version 1, have an extension a token can carry; format is
// Upload.Format and decides a single file's version. A folder is always
// version 2 and must hold at least one file with content (Spec §13.3).
// Enqueue and the source page ask the same.
func check(abs string, format int) (intake, error) {
	st, err := os.Stat(abs)
	if err != nil {
		return intake{}, fmt.Errorf("%s: %w", i18n.T("source"), err)
	}
	if st.IsDir() {
		in, tree, err := scanned(abs, ScanFolder)
		if err != nil {
			return intake{}, err
		}
		if err := unfinished(abs, tree); err != nil {
			return intake{}, err
		}
		in.dir = true
		return in, nil
	}
	if st.Size() == 0 {
		return intake{}, errors.New(i18n.Tf("%s is empty", abs))
	}
	if format == 2 {
		in, _, err := scanned(abs, sevenz.ScanFile)
		return in, err
	}
	if _, err := token.ExtensionOf(abs); err != nil {
		return intake{}, err
	}
	return intake{format: 1, size: st.Size()}, nil
}

func scanned(abs string, scan func(string) (*sevenz.Tree, error)) (intake, *sevenz.Tree, error) {
	// The scan refuses a folder without a file with content (Spec §13.3);
	// its reasons do not name the folder.
	tree, err := scan(abs)
	if err != nil {
		return intake{}, nil, fmt.Errorf("%s: %w", abs, err)
	}
	if _, err := sevenz.StreamSize(tree.Entries); err != nil {
		return intake{}, nil, fmt.Errorf("%s: %w", abs, err)
	}
	in := intake{format: 2, skipped: len(tree.Skipped)}
	in.size, in.files = contentOf(tree)
	return in, tree, nil
}

// unfinished refuses a folder that holds a file with a partial name: the
// watcher holds such a folder back as still arriving, and by hand, or after
// it was enqueued, it is refused for the same reason.
func unfinished(root string, tree *sevenz.Tree) error {
	for _, e := range tree.Entries {
		if !e.Dir && watch.Partial(path.Base(e.Path)) {
			return errors.New(i18n.Tf("%s is still being transferred, so its folder cannot be uploaded yet.",
				filepath.Join(root, filepath.FromSlash(e.Path))))
		}
	}
	return nil
}

// ScanFolder is how every step scans a job's folder, pmpwrk repost included:
// hidden names stay out at every level, by the watcher's own rule, so the
// stream size never differs between enqueue, token, run and repost.
func ScanFolder(root string) (*sevenz.Tree, error) {
	return sevenz.ScanDirFunc(root, func(_ string, d fs.DirEntry) bool { return watch.Hidden(d.Name()) })
}

// contentOf sums the sizes of a tree's files and counts those with content.
func contentOf(tree *sevenz.Tree) (size int64, files int) {
	for _, e := range tree.Entries {
		if !e.Dir && e.Size > 0 {
			size += e.Size
			files++
		}
	}
	return size, files
}

// eligible is check plus containment: a link in the source directory that
// resolves outside it must not be read on the page's behalf. The check is
// by name and so not atomic with the later read, which is why runJob asks
// again right before opening; the directory is the operator's own
// (docs/pumpwerk-ui-design.md §4).
func eligible(dir, abs string, format int) (intake, error) {
	in, err := check(abs, format)
	if err != nil {
		return intake{}, err
	}
	return in, contained(dir, abs)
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
		s := SourceFile{Name: filepath.Base(f.Path), Size: f.Size, Dir: f.Dir, Files: f.Files}
		a := newest[f.Path]
		if a != nil && a.Files > 0 {
			s.Files = a.Files
		}
		switch {
		case a == nil && !f.Settled:
			s.State = FileGrowing
		case a == nil:
			s.State = FileNew
			in, err := eligible(w.Dir(), f.Path, d.Config().Upload.Format)
			if err != nil {
				s.State, s.Reason = FileRefused, err.Error()
			} else if f.Dir {
				s.Files = in.files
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

// LinkTitle is what a job's NZBLNK link and NZB file are called (Spec
// §11.3), from the job alone so that it never changes: a file's name
// without its extension, which a version 1 reader adds back from the token;
// a folder's whole name, dots included, since a version 2 token carries no
// extension (Spec §13.1).
func LinkTitle(a *state.Job) string {
	base := filepath.Base(a.Source)
	if a.Dir {
		return base
	}
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// markFolders sets Dir on version 2 jobs stored before the field existed,
// from their source as it is now; a source that is gone stays a file.
func (d *Service) markFolders(all []*state.Job) error {
	for _, a := range all {
		if a.Version() != 2 || a.Dir {
			continue
		}
		if st, err := os.Stat(a.Source); err == nil && st.IsDir() {
			a.Dir = true
			if err := d.save(a); err != nil {
				return err
			}
		}
	}
	return nil
}

// sourceOf opens a job's source, the one place that decides between a file
// and a tree: the file as a stream for version 1, a fresh scan of the folder
// or the single file for version 2. The caller closes what it gets.
func (d *Service) sourceOf(a *state.Job) (io.ReadCloser, *sevenz.Tree, error) {
	if a.Version() != 2 {
		f, err := os.Open(a.Source)
		if err != nil {
			return nil, nil, err
		}
		return f, nil, nil
	}
	st, err := os.Stat(a.Source)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", i18n.T("source"), err)
	}
	scan := sevenz.ScanFile
	if st.IsDir() {
		scan = ScanFolder
	}
	tree, err := scan(a.Source)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", i18n.T("source"), err)
	}
	if st.IsDir() {
		if err := unfinished(a.Source, tree); err != nil {
			return nil, nil, err
		}
	}
	return nil, tree, nil
}

// sameSource is upload.SameStream plus, for a job that kept one, the
// fingerprint of its tree: a rename of equal length keeps the stream size
// but changes the header, and files of equal size may swap places.
func sameSource(a *state.Job, tok token.Token, tree *sevenz.Tree) error {
	if err := upload.SameStream(tok, tree); err != nil {
		return err
	}
	if a.Tree != "" && sevenz.Fingerprint(tree.Entries) != a.Tree {
		return errors.New(i18n.Tf("The source %s now holds other names or sizes than when its token was made; it is no longer the same source.",
			a.Source))
	}
	return nil
}
