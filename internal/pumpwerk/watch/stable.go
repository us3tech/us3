// Package watch watches the incoming directory and reports files that have
// finished landing.
//
// Detection works by polling, not filesystem events: over SMB and NFS — right
// where these files come from — events are unreliable or missing entirely.
// And it saves a dependency.
//
// "Ready" means: the size hasn't changed since the settle time. A 40 GB movie
// over SMB sits incomplete for minutes; touching it too early would mean
// generating a token with the wrong size — and the size is in the token
// (Spec §1.1).
//
// A subfolder is one candidate too, uploaded as a version 2 stream (Spec
// §13). It is ready once the number of its files and their summed size have
// held still for the settle time, and none of them carries a partial name.
package watch

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Candidate is a file or a folder that appears to have finished landing.
// A folder's Size is the sum of its files.
type Candidate struct {
	Path  string
	Size  int64
	Since time.Time
	Dir   bool
}

// partialSuffixes are extensions that mark a transfer still in progress.
var partialSuffixes = []string{".part", ".tmp", ".filepart", ".crdownload", ".!ut", ".partial"}

type tracked struct {
	size     int64
	files    int // a folder's file count; 0 for a file
	dir      bool
	partial  bool // a folder with a partial file inside
	since    time.Time
	reported bool
	steady   bool // seen twice at the same size
}

type Watcher struct {
	dir    string
	settle time.Duration

	mu    sync.Mutex
	known map[string]*tracked
}

// NewWatcher takes the settle time as configured. A zero settle means "as
// soon as the size was seen twice" — the sensible default (30s) belongs in
// config.Defaults, not here, where it would silently override what someone
// deliberately set to 0.
func NewWatcher(dir string, settle time.Duration) *Watcher {
	if settle < 0 {
		settle = 0
	}
	return &Watcher{dir: dir, settle: settle, known: map[string]*tracked{}}
}

// Ready returns the files whose size has been unchanged since the settle
// time and that haven't been reported yet.
func (w *Watcher) Ready() ([]Candidate, error) {
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return nil, err
	}
	now := time.Now()

	w.mu.Lock()
	defer w.mu.Unlock()

	seen := map[string]bool{}
	var out []Candidate
	for _, e := range entries {
		if skip(e.Name()) {
			continue
		}
		p := filepath.Join(w.dir, e.Name())
		var size int64
		files := 0
		if e.IsDir() {
			var err error
			var partial bool
			files, size, partial, err = fingerprint(p)
			if err == nil && partial {
				// A transfer is still running inside: growing, whatever the sizes say.
				seen[p] = true
				if b, known := w.known[p]; known {
					b.size, b.files, b.dir, b.partial = size, files, true, true
					b.since, b.reported, b.steady = now, false, false
				} else {
					w.known[p] = &tracked{size: size, files: files, dir: true, partial: true, since: now}
				}
				continue
			}
			if err != nil {
				// Something vanished mid-walk: the folder is still changing.
				if b, known := w.known[p]; known {
					seen[p] = true
					b.since, b.reported, b.steady = now, false, false
				}
				continue
			}
		} else {
			info, err := e.Info()
			if err != nil {
				continue
			}
			size = info.Size()
		}
		// An empty file or a folder without content is passed over: a copy
		// tool may create it first and fill it later.
		if size == 0 {
			continue
		}
		seen[p] = true

		b, known := w.known[p]
		switch {
		case !known:
			w.known[p] = &tracked{size: size, files: files, dir: e.IsDir(), since: now}
		case b.size != size || b.files != files || b.dir != e.IsDir() || b.partial:
			// Still growing — the clock starts over.
			b.size, b.files, b.dir, b.partial = size, files, e.IsDir(), false
			b.since, b.reported, b.steady = now, false, false
		default:
			b.steady = true
			if !b.reported && now.Sub(b.since) >= w.settle {
				b.reported = true
				out = append(out, Candidate{Path: p, Size: b.size, Since: b.since, Dir: b.dir})
			}
		}
	}

	// Drop what's disappeared from the tracking map, so it doesn't grow forever.
	for p := range w.known {
		if !seen[p] {
			delete(w.known, p)
		}
	}
	return out, nil
}

// File is a file or folder the watcher tracks, as of its last look.
type File struct {
	Path    string
	Size    int64
	Settled bool // seen at the same size for the settle time
	Dir     bool
	Files   int // a folder's regular files, as the watcher counts them
}

// Files is what the last Ready saw, by name. The source page lists it in
// both modes (docs/pumpwerk-ui-design.md §4).
func (w *Watcher) Files() []File {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	out := make([]File, 0, len(w.known))
	for p, t := range w.known {
		out = append(out, File{Path: p, Size: t.size, Settled: t.steady && now.Sub(t.since) >= w.settle, Dir: t.dir, Files: t.files})
	}
	slices.SortFunc(out, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// Dir is the directory being watched.
func (w *Watcher) Dir() string { return w.dir }

// Forget removes a path from the tracking map — after it's moved to done/.
func (w *Watcher) Forget(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.known, path)
}

// Known is the number of tracked files; for tests and metrics.
func (w *Watcher) Known() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.known)
}

// fingerprint counts the regular files below root and sums their sizes,
// passing over hidden names at every level, as the upload does. partial
// reports a file with a partial name. Links are not followed.
func fingerprint(root string) (files int, size int64, partial bool, err error) {
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		if Hidden(d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if Partial(d.Name()) {
			partial = true
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files++
		size += info.Size()
		return nil
	})
	return files, size, partial, err
}

func skip(name string) bool { return Hidden(name) || Partial(name) }

// Hidden reports a name the watcher and the upload leave out: hidden files
// and the leftovers of some copy tools.
func Hidden(name string) bool { return strings.HasPrefix(name, ".") }

// Partial reports a name that marks a transfer still in progress.
func Partial(name string) bool {
	lower := strings.ToLower(name)
	for _, e := range partialSuffixes {
		if strings.HasSuffix(lower, e) {
			return true
		}
	}
	return false
}
