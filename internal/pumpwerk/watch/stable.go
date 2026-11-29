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
package watch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Candidate is a file that appears to have finished landing.
type Candidate struct {
	Path  string
	Size  int64
	Since time.Time
}

// partialSuffixes are extensions that mark a transfer still in progress.
var partialSuffixes = []string{".part", ".tmp", ".filepart", ".crdownload", ".!ut", ".partial"}

type tracked struct {
	size     int64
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
		if e.IsDir() || skip(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() == 0 {
			continue
		}
		p := filepath.Join(w.dir, e.Name())
		seen[p] = true

		b, known := w.known[p]
		switch {
		case !known:
			w.known[p] = &tracked{size: info.Size(), since: now}
		case b.size != info.Size():
			// Still growing — the clock starts over.
			b.size, b.since, b.reported, b.steady = info.Size(), now, false, false
		default:
			b.steady = true
			if !b.reported && now.Sub(b.since) >= w.settle {
				b.reported = true
				out = append(out, Candidate{Path: p, Size: b.size, Since: b.since})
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

// File is a file the watcher tracks, as of its last look.
type File struct {
	Path    string
	Size    int64
	Settled bool // seen at the same size for the settle time
}

// Files is what the last Ready saw, by name. The source page lists it in
// both modes (docs/pumpwerk-ui-design.md §4).
func (w *Watcher) Files() []File {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	out := make([]File, 0, len(w.known))
	for p, t := range w.known {
		out = append(out, File{Path: p, Size: t.size, Settled: t.steady && now.Sub(t.since) >= w.settle})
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

func skip(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true // hidden files and the leftovers of some copy tools
	}
	lower := strings.ToLower(name)
	for _, e := range partialSuffixes {
		if strings.HasSuffix(lower, e) {
			return true
		}
	}
	return false
}
