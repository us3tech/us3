// Package shelf is the library as a front end sees it: a tree of entries
// whose sizes and times come from their tokens, and the readers behind them.
// dav and mount are two front ends on it (docs/fuse-design.md §2.3).
package shelf

import (
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/zipaes"
	"github.com/us3tech/us3/internal/turbine/library"
)

// Opener builds the reader for one entry. Only a read calls it; listing is
// answered from the token alone. name is the library entry's name — used
// only to log a filled gap, never the token or anything derived from it
// (Spec §9.1).
type Opener func(tok token.Token, name string) (*zipaes.Reader, error)

// Hooks tell a caller what the readers do, without shelf knowing who
// listens: web wires them to its status page (docs/web-design.md §5.1).
// Any field may be nil.
type Hooks struct {
	// Fetched is told the size of every segment that came from the news
	// server — not of what a player read, which the cache may serve.
	Fetched func(n int)
	// Gap is told once per reader and segment about a lost segment served
	// as zeros; total is the entry's number of segments.
	Gap func(name string, segment, total int)
	// GiveUp is told once per reader and segment about a lost segment in a
	// run too long to fill: the read fails from there (Spec §8.1).
	GiveUp func(name string, segment, total int)
}

// Pooled opens entries over shared connections. depth is how far each reader
// reads ahead; it belongs to the pool's width, since reading further ahead
// than the pool is wide buys no throughput and only makes a real read queue
// behind the prefetches (docs/spike-readahead.md).
func Pooled(conns source.Conns, depth int) Opener {
	return PooledWith(conns, func() int { return depth }, Hooks{})
}

// PooledWith asks depth on every open: a pool swapped for one of another
// width (docs/web-design.md §2.3) changes how far the next reader reads
// ahead.
func PooledWith(conns source.Conns, depth func() int, h Hooks) Opener {
	return func(tok token.Token, name string) (*zipaes.Reader, error) {
		l, err := zipaes.NewLayout(tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
		if err != nil {
			return nil, err
		}
		// SegmentFunc is created once, not on every fetch — otherwise every
		// segment would allocate a new closure.
		fetch := source.NewPooled(tok, conns).SegmentFunc()
		if h.Fetched != nil {
			segment := fetch
			fetch = func(i int) ([]byte, error) {
				s, err := segment(i)
				if err == nil {
					h.Fetched(len(s))
				}
				return s, err
			}
		}
		r := zipaes.NewReader(l, tok.BlockLen(), fetch)
		// Spec §8.1: streaming fills a definitive loss; fetch and the
		// export do not, and they never call this.
		r.FillMissing(source.IsMissing, zipaes.DefaultMaxRun)
		total := r.NSeg()
		filled, gaveUp := firstTime(), firstTime()
		r.OnFill(func(i int) {
			if filled(i) {
				slog.Warn("segment_missing_filled", "entry", name, "segment", i)
				if h.Gap != nil {
					h.Gap(name, i, total)
				}
			}
		})
		r.OnGiveUp(func(i int) {
			if gaveUp(i) {
				slog.Warn("segment_missing_gave_up", "entry", name, "segment", i)
				if h.GiveUp != nil {
					h.GiveUp(name, i, total)
				}
			}
		})
		r.ReadAhead(depth())
		return r, nil
	}
}

// firstTime reports true the first time it sees i. One gap, one line: a
// filled segment never enters the reader's cache, so a player retrying the
// range asks for it dozens of times over (docs/spike-fehlstellen.md).
// Concurrent reads share the set.
func firstTime() func(i int) bool {
	var (
		mu   sync.Mutex
		seen = map[int]bool{}
	)
	return func(i int) bool {
		mu.Lock()
		defer mu.Unlock()
		if seen[i] {
			return false
		}
		seen[i] = true
		return true
	}
}

// keep is how many entries hold on to their reader. Each caches up to 16
// segments of up to a megabyte: a few keep a player's seeking cheap without
// letting a walk through the library fill the memory.
const keep = 4

type Shelf struct {
	lib  *library.Library
	open Opener

	mu      sync.Mutex
	readers []cached // least recently used first
}

type cached struct {
	key string
	r   *zipaes.Reader
}

// Info is what a front end shows of a node, all of it without the network.
type Info struct {
	Name string
	Size int64
	Mod  time.Time
	Dir  bool
	Ext  string
}

// New loads the library immediately: a request that never touches the root
// first must still find its entry.
func New(lib *library.Library, open Opener) *Shelf {
	s := &Shelf{lib: lib, open: open}
	s.Refresh()
	return s
}

// Lookup rereads the library whenever the answer could be stale for a
// folder: a client can stay inside one subfolder indefinitely (a media
// server pointed at "/Series/", a Finder window left open), so refreshing
// only on the root would hide new entries from it forever. A file's own
// lookup skips the reread — that path runs once per entry of every listing.
func (s *Shelf) Lookup(name string) (*library.Node, error) {
	n, ok := s.lib.Lookup(name)
	if !ok || n.IsDir() {
		s.Refresh()
		n, ok = s.lib.Lookup(name)
	}
	if !ok {
		// *os.PathError: x/net/webdav's handlePropfindError (webdav.go:660)
		// skips the entry instead of aborting the whole PROPFIND response
		// only for that concrete type.
		return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrNotExist}
	}
	return n, nil
}

// Refresh costs one os.Stat when nothing changed.
func (s *Shelf) Refresh() {
	problems, err := s.lib.Refresh()
	if err != nil {
		slog.Warn("library_unreadable", "err", err)
	}
	for _, p := range problems {
		slog.Warn("library_line_skipped", "line", p.Line, "err", p.Err)
	}
}

func (s *Shelf) Info(n *library.Node) Info {
	if n.IsDir() {
		return Info{Name: n.Name, Dir: true, Mod: s.lib.ModTime()}
	}
	tok := n.Entry.Link.Token
	return Info{Name: n.Name, Size: int64(tok.FileSize),
		Mod: time.Unix(int64(tok.Created), 0), Ext: tok.Extension}
}

// Reader takes its arguments in the order Opener does: the two are easy to
// swap by accident, and both are strings away from a silent mix-up.
func (s *Shelf) Reader(tok token.Token, name string) (*zipaes.Reader, error) {
	key := tok.String()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.readers {
		if c.key == key {
			s.readers = append(append(s.readers[:i:i], s.readers[i+1:]...), c)
			return c.r, nil
		}
	}
	r, err := s.open(tok, name)
	if err != nil {
		return nil, err
	}
	if len(s.readers) == keep {
		s.readers = s.readers[1:]
	}
	s.readers = append(s.readers, cached{key, r})
	return r, nil
}
