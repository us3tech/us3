// Package shelf is the library as a front end sees it: a tree of entries
// whose sizes and times come from their tokens, and the readers behind them.
// dav and mount are two front ends on it (docs/fuse-design.md §2.3).
package shelf

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/us3tech/us3/internal/shared/segwin"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/zipaes"
	"github.com/us3tech/us3/internal/turbine/library"
)

// Volume is what an Opener builds: the reader of a version 1 entry or the
// archive of a version 2 entry. Exactly one field is set.
type Volume struct {
	File    *zipaes.Reader  // v1
	Archive *sevenz.Archive // v2
}

// Opener builds the volume for one entry. Only a read or a look into a
// version 2 entry calls it; listing the library is answered from the tokens
// alone. name is the library entry's name — used only to log a filled gap,
// never the token or anything derived from it (Spec §9.1). known is what
// the shelf kept from an earlier open of the same v2 token, nil when it has
// none: with it the archive opens without fetching (Spec §13.8, step 5)
// and without deriving the key again.
type Opener func(tok token.Token, name string, known *Known) (Volume, error)

// Known is a v2 token's directory and keys, as an earlier open found them.
type Known struct {
	Entries []sevenz.Entry
	Keys    sevenz.Keys
}

// Hooks tell a caller what the readers do, without shelf knowing who
// listens: web wires them to its status page (docs/web-design.md §5.1).
// Any field may be nil.
type Hooks struct {
	// Fetched is told the size of every segment that came from the news
	// server — not of what a player read, which the cache may serve.
	Fetched func(n int)
	// Gap is told once per reader and segment about a lost segment served
	// as zeros, as segment of total within what name names. For a version 1
	// entry that is the entry and all its segments. Inside an archive it is
	// "<entry>/<path>" of the first file the segment carries and the
	// segments that file spans, counted from its first; a segment that
	// carries no file is placed in the entry's stream.
	Gap func(name string, segment, total int)
	// GiveUp is told once per reader and segment about a lost segment in a
	// run too long to fill, placed as for Gap: the read fails from there
	// (Spec §8.1).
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
	return func(tok token.Token, name string, known *Known) (Volume, error) {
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
		if tok.Version == 2 {
			a, err := OpenArchive(tok, name, known, fetch, depth(), h)
			return Volume{Archive: a}, err
		}
		l, err := zipaes.NewLayout(tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
		if err != nil {
			return Volume{}, err
		}
		r := zipaes.NewReader(l, tok.BlockLen(), fetch)
		// Spec §8.1: streaming fills a definitive loss; fetch and the
		// export do not, and they never call this.
		r.FillMissing(source.IsMissing, zipaes.DefaultMaxRun)
		entry := func(i int) (string, int, int) { return name, i, r.NSeg() }
		r.OnFill(report("segment_missing_filled", h.Gap, entry))
		r.OnGiveUp(report("segment_missing_gave_up", h.GiveUp, entry))
		r.ReadAhead(depth())
		return Volume{File: r}, nil
	}
}

// OpenArchive opens a version 2 stream the way every front end reads it,
// turbine stream included.
func OpenArchive(tok token.Token, name string, known *Known, fetch segwin.FetchFunc, depth int, h Hooks) (*sevenz.Archive, error) {
	var (
		a   *sevenz.Archive
		err error
	)
	if known != nil {
		a, err = sevenz.OpenKnown(known.Keys, known.Entries, tok.BlockLen(), fetch)
	} else {
		a, err = sevenz.Open(sevenz.KeysOf(tok), tok.StreamSize(), tok.BlockLen(), fetch)
	}
	if err != nil {
		return nil, err
	}
	w := a.Window()
	// Data segments as in version 1; the archive never fills its directory
	// segments (Spec §13.9).
	w.FillMissing(source.IsMissing, zipaes.DefaultMaxRun)
	file := func(i int) (string, int, int) {
		if p, ok := a.SegmentFile(i); ok {
			if first, last, ok := a.FileSegments(p); ok {
				return name + "/" + p, i - first, last - first + 1
			}
		}
		return name, i, int(tok.NSeg())
	}
	w.OnFill(report("segment_missing_filled", h.Gap, file))
	w.OnGiveUp(report("segment_missing_gave_up", h.GiveUp, file))
	w.ReadAhead(depth)
	return a, nil
}

// report logs a lost segment and tells hook, once per segment. The log
// keeps the segment's number in the stream; where places it for hook.
func report(event string, hook func(string, int, int), where func(i int) (name string, seg, total int)) func(int) {
	first := firstTime()
	return func(i int) {
		if !first(i) {
			return
		}
		name, seg, total := where(i)
		slog.Warn(event, "entry", name, "segment", i)
		if hook != nil {
			hook(name, seg, total)
		}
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

// errNoVolume is an Opener that broke its contract, not a state a user
// can reach.
var errNoVolume = errors.New("shelf: the opener built no volume of the token's version")

// keep is how many entries hold on to their volume. Each caches up to 16
// segments of up to a megabyte: a few keep a player's seeking cheap without
// letting a walk through the library fill the memory.
const keep = 4

// keepDirs and keepDirEntries bound the directories of version 2 entries
// that stay known: a scanner that opens one folder after another must not
// fetch each again once four volumes were open since (Spec §13.8, step 5).
// A typical folder costs a few KiB, but one may hold 65,535 entries behind
// a header of up to 64 MiB (Spec §13.3); the sum of entries keeps the worst
// case near what a few such folders cost, about 100 B per entry plus names.
const (
	keepDirs       = 256
	keepDirEntries = 262_144
)

type Shelf struct {
	lib  *library.Library
	open Opener

	mu      sync.Mutex
	volumes []cached              // least recently used first
	dirs    map[string]*directory // by token, within dirLimit and dirBudget
	tick    uint64                // orders dirs by last use
	kept    int                   // entries in dirs

	dirLimit, dirBudget int                // keepDirs and keepDirEntries; tests lower them
	opening             map[string]*openOp // by token
}

type cached struct {
	key string
	v   Volume
}

// openOp is one running open; everyone who needs the same token waits on it
// and shares its result, as segwin does for a segment.
type openOp struct {
	done chan struct{}
	v    Volume
	err  error
}

// directory is a v2 entry's list with an index over it: a WebDAV PROPFIND
// resolves every child of a folder, and a scan per child would be quadratic
// in the size of the folder.
type directory struct {
	entries []sevenz.Entry
	keys    sevenz.Keys
	at      map[string]int // path -> index in entries; -1 for a folder that only follows from paths; "" is the root
	used    uint64
}

func newDirectory(entries []sevenz.Entry, keys sevenz.Keys) *directory {
	d := &directory{entries: entries, keys: keys, at: map[string]int{"": -1}}
	for i, e := range entries {
		d.at[e.Path] = i
		for p := e.Path; ; {
			j := strings.LastIndexByte(p, '/')
			if j < 0 {
				break
			}
			p = p[:j]
			if _, ok := d.at[p]; ok {
				break
			}
			d.at[p] = -1
		}
	}
	return d
}

// Info is what a front end shows of a node, all of it without the network.
type Info struct {
	Name string
	Size int64
	Mod  time.Time
	Dir  bool
	Ext  string
}

// Item is a resolved path: a library folder, a library entry, or a file or
// folder inside the archive of a version 2 entry.
type Item struct {
	Info  Info
	Node  *library.Node // nil below a v2 entry
	Token token.Token   // zero value for a library folder
	Inner string        // path inside the archive; "" at its root and for v1

	entry string // the library entry's name, for Opener
}

// New loads the library immediately: a request that never touches the root
// first must still find its entry.
func New(lib *library.Library, open Opener) *Shelf {
	s := &Shelf{lib: lib, open: open, dirs: map[string]*directory{}, opening: map[string]*openOp{},
		dirLimit: keepDirs, dirBudget: keepDirEntries}
	s.Refresh()
	return s
}

func notExist(name string) error {
	// *os.PathError: x/net/webdav's handlePropfindError (webdav.go:660)
	// skips the entry instead of aborting the whole PROPFIND response
	// only for that concrete type.
	return &os.PathError{Op: "open", Path: name, Err: os.ErrNotExist}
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
		return nil, notExist(name)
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

// Info of a version 2 entry is a folder with the size of its stream: what
// it holds is known only once its directory is fetched (Spec §13.8).
func (s *Shelf) Info(n *library.Node) Info {
	if n.IsDir() {
		return Info{Name: n.Name, Dir: true, Mod: s.lib.ModTime()}
	}
	tok := n.Entry.Link.Token
	mod := time.Unix(int64(tok.Created), 0)
	if tok.Version == 2 {
		return Info{Name: n.Name, Size: tok.StreamSize(), Mod: mod, Dir: true}
	}
	return Info{Name: n.Name, Size: int64(tok.FileSize), Mod: mod, Ext: tok.Extension}
}

// Resolve finds the longest beginning of name that is a library node. The
// library alone decides what is there; an archive only answers for the path
// below its own entry, looked up in NFC as the archive stores it
// (Spec §13.3). A v2 entry itself resolves without the network, a path
// below it fetches its directory once.
func (s *Shelf) Resolve(name string) (Item, error) {
	p := strings.Trim(path.Clean("/"+name), "/")
	// Lookup rereads the library on a miss, so an entry added or removed
	// since is seen before an archive answers for the path.
	if n, err := s.Lookup(p); err == nil {
		return s.itemOf(n), nil
	}
	levels := strings.Split(p, "/")
	for i := len(levels) - 1; i >= 1; i-- {
		n, ok := s.lib.Lookup(strings.Join(levels[:i], "/"))
		if !ok {
			continue
		}
		if n.IsDir() || n.Entry.Link.Token.Version != 2 {
			return Item{}, notExist(name)
		}
		return s.inside(n, norm.NFC.String(strings.Join(levels[i:], "/")), name)
	}
	return Item{}, notExist(name)
}

func (s *Shelf) itemOf(n *library.Node) Item {
	it := Item{Info: s.Info(n), Node: n, entry: n.Name}
	if !n.IsDir() {
		it.Token = n.Entry.Link.Token
	}
	return it
}

func (s *Shelf) inside(n *library.Node, inner, name string) (Item, error) {
	tok := n.Entry.Link.Token
	d, err := s.directory(tok, n.Name)
	if err != nil {
		return Item{}, err
	}
	i, ok := d.at[inner]
	if !ok {
		return Item{}, notExist(name)
	}
	info := Info{Name: path.Base(inner), Mod: time.Unix(int64(tok.Created), 0), Dir: true}
	if i >= 0 && !d.entries[i].Dir {
		info.Dir, info.Size, info.Ext = false, d.entries[i].Size, extOf(inner)
	}
	return Item{Info: info, Token: tok, Inner: inner, entry: n.Name}, nil
}

// extOf is the extension of a path in an archive, lower case and without
// the dot: the token of a v2 entry carries none (Spec §13.1).
func extOf(p string) string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(p), "."))
}

// Children lists a folder, sorted by name. Inside an archive it needs the
// directory, which may cost the network once.
func (s *Shelf) Children(it Item) ([]Info, error) {
	if !it.Info.Dir {
		return nil, &os.PathError{Op: "readdir", Path: it.Info.Name, Err: syscall.ENOTDIR}
	}
	if it.Node != nil && it.Node.IsDir() {
		out := make([]Info, len(it.Node.Children))
		for i, c := range it.Node.Children {
			out[i] = s.Info(c)
		}
		return out, nil
	}
	d, err := s.directory(it.Token, it.entry)
	if err != nil {
		return nil, err
	}
	prefix := ""
	if it.Inner != "" {
		prefix = it.Inner + "/"
	}
	mod := time.Unix(int64(it.Token.Created), 0)
	seen := map[string]bool{}
	out := []Info{}
	for _, e := range d.entries {
		rest, ok := strings.CutPrefix(e.Path, prefix)
		if !ok {
			continue
		}
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			if name := rest[:j]; !seen[name] {
				seen[name] = true
				out = append(out, Info{Name: name, Mod: mod, Dir: true})
			}
			continue
		}
		i := Info{Name: rest, Mod: mod, Dir: e.Dir}
		if !e.Dir {
			i.Size, i.Ext = e.Size, extOf(rest)
		}
		out = append(out, i)
	}
	slices.SortFunc(out, func(a, b Info) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// ReaderAt serves a file: a v1 entry or a file inside an archive.
func (s *Shelf) ReaderAt(it Item) (io.ReaderAt, error) {
	if it.Info.Dir || it.Token.Blob == nil {
		return nil, &os.PathError{Op: "read", Path: it.Info.Name, Err: syscall.EISDIR}
	}
	v, err := s.volume(it.Token, it.entry)
	if err != nil {
		return nil, err
	}
	switch {
	case it.Token.Version == 2 && v.Archive != nil:
		r, _, err := v.Archive.ReaderAt(it.Inner)
		return r, err
	case it.Token.Version != 2 && v.File != nil:
		return v.File, nil
	}
	return nil, errNoVolume
}

// directory returns the kept directory of a v2 token or opens the archive
// for it.
func (s *Shelf) directory(tok token.Token, name string) (*directory, error) {
	key := tok.String()
	s.mu.Lock()
	if d := s.dirs[key]; d != nil {
		s.touch(d)
		s.mu.Unlock()
		return d, nil
	}
	s.mu.Unlock()

	v, err := s.volume(tok, name)
	if err != nil {
		return nil, err
	}
	if v.Archive == nil {
		return nil, errNoVolume
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.dirs[key]
	if d == nil {
		// The volume outlived its directory in the other store.
		d = newDirectory(v.Archive.Entries(), v.Archive.Keys())
		s.keepDir(key, d)
	}
	return d, nil
}

// volume returns the cached volume of tok or opens it, once for all who ask
// at the same time. A failed open is not kept: the next call tries again.
func (s *Shelf) volume(tok token.Token, name string) (Volume, error) {
	key := tok.String()
	s.mu.Lock()
	for i, c := range s.volumes {
		if c.key == key {
			s.volumes = append(append(s.volumes[:i:i], s.volumes[i+1:]...), c)
			s.mu.Unlock()
			return c.v, nil
		}
	}
	if op, ok := s.opening[key]; ok {
		s.mu.Unlock()
		<-op.done
		return op.v, op.err
	}
	op := &openOp{done: make(chan struct{})}
	s.opening[key] = op
	var known *Known
	if d := s.dirs[key]; d != nil {
		known = &Known{Entries: d.entries, Keys: d.keys}
	}
	s.mu.Unlock()

	opened := false
	defer func() {
		if opened {
			return
		}
		// The opener panicked: its panic goes on to this caller, the
		// waiters get an error, and the next call opens afresh.
		op.v, op.err = Volume{}, errNoVolume
		s.mu.Lock()
		delete(s.opening, key)
		s.mu.Unlock()
		close(op.done)
	}()
	// Opened outside the lock: one entry's network must not hold up
	// another's.
	op.v, op.err = s.open(tok, name, known)
	opened = true
	var d *directory
	if op.err == nil && op.v.Archive != nil && known == nil {
		d = newDirectory(op.v.Archive.Entries(), op.v.Archive.Keys())
	}

	s.mu.Lock()
	delete(s.opening, key)
	if op.err == nil {
		if len(s.volumes) == keep {
			s.volumes = s.volumes[1:]
		}
		s.volumes = append(s.volumes, cached{key, op.v})
		if d != nil {
			s.keepDir(key, d)
		}
	}
	s.mu.Unlock()
	close(op.done)
	return op.v, op.err
}

func (s *Shelf) touch(d *directory) {
	s.tick++
	d.used = s.tick
}

// keepDir stores d and drops the least recently used directories until
// both dirLimit and dirBudget hold. d itself always stays, even alone over
// the budget: a folder that large must still be usable. Called with s.mu
// held.
func (s *Shelf) keepDir(key string, d *directory) {
	if old := s.dirs[key]; old != nil {
		s.kept -= len(old.entries)
	}
	s.touch(d)
	s.dirs[key] = d
	s.kept += len(d.entries)
	for len(s.dirs) > 1 && (len(s.dirs) > s.dirLimit || s.kept > s.dirBudget) {
		oldest := ""
		for k, x := range s.dirs {
			if k != key && (oldest == "" || x.used < s.dirs[oldest].used) {
				oldest = k
			}
		}
		s.kept -= len(s.dirs[oldest].entries)
		delete(s.dirs, oldest)
	}
}
