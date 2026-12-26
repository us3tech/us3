package shelf

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/source/sourcetest"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/zipaes"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/pool"
)

func writeLibrary(t *testing.T, links ...library.Link) string {
	t.Helper()
	var lines []string
	for _, l := range links {
		lines = append(lines, l.String())
	}
	path := filepath.Join(t.TempDir(), "library")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func testToken(t *testing.T) token.Token {
	t.Helper()
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	return sourcetest.Upload(t, news, sourcetest.Data(300_000, 1), "mkv")
}

func TestInfoComesFromTheToken(t *testing.T) {
	tok := testToken(t)
	s := New(library.Open(writeLibrary(t, library.Link{Title: "Film", Token: tok})), nil)

	n, err := s.Lookup("Film.mkv")
	if err != nil {
		t.Fatal(err)
	}
	got := s.Info(n)
	want := Info{Name: "Film.mkv", Size: 300_000, Mod: time.Unix(int64(tok.Created), 0), Ext: "mkv"}
	if got != want {
		t.Errorf("Info = %+v, want %+v", got, want)
	}
}

func TestLookupOfAMissingNameIsNotExist(t *testing.T) {
	s := New(library.Open(filepath.Join(t.TempDir(), "library")), nil)
	_, err := s.Lookup(".grab")
	var pe *os.PathError
	if !errors.As(err, &pe) || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v, want *os.PathError wrapping ErrNotExist", err)
	}
}

func TestReaderIsCachedPerToken(t *testing.T) {
	tok := testToken(t)
	opened := 0
	open := func(tk token.Token, name string, _ *Known) (Volume, error) {
		opened++
		l, err := zipaes.NewLayout(tk.Password(), tk.Salt(), int64(tk.FileSize), tk.Extension)
		if err != nil {
			return Volume{}, err
		}
		return Volume{File: zipaes.NewReader(l, tk.BlockLen(), nil)}, nil
	}
	s := New(library.Open(writeLibrary(t, library.Link{Title: "Film", Token: tok})), open)

	it := resolve(t, s, "Film.mkv")
	a, _ := s.ReaderAt(it)
	b, _ := s.ReaderAt(it)
	if a != b || opened != 1 {
		t.Errorf("opened %d readers for one token, want 1 shared", opened)
	}
}

type heard struct {
	mu     sync.Mutex
	gaps   []int
	gaveUp []int
	total  int
	names  []string
}

func hooksFor(h *heard, fetched *atomic.Int64) Hooks {
	return Hooks{
		Fetched: func(n int) { fetched.Add(int64(n)) },
		Gap: func(name string, seg, total int) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.gaps, h.total, h.names = append(h.gaps, seg), total, append(h.names, name)
		},
		GiveUp: func(name string, seg, total int) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.gaveUp, h.total = append(h.gaveUp, seg), total
		},
	}
}

func newsWith(t *testing.T, size int) (*nntptest.Server, token.Token, []byte, *pool.Pool) {
	t.Helper()
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	data := sourcetest.Data(size, 3)
	tok := sourcetest.Upload(t, news, data, "mkv")
	p := pool.New(news.Dial, 2, time.Minute)
	t.Cleanup(func() { p.Close() })
	return news, tok, data, p
}

func TestHooksHearFetchedBytesAndAGapOnce(t *testing.T) {
	news, tok, data, p := newsWith(t, 1_000_000)
	news.Remove(tok.SegmentID(2, 0))
	var fetched atomic.Int64
	h := &heard{}
	v, err := PooledWith(p, func() int { return 0 }, hooksFor(h, &fetched))(tok, "Film.mkv", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := v.File

	// Twice: a player retrying the range must not report the gap twice.
	for range 2 {
		if _, err := r.ReadAt(make([]byte, len(data)), 0); err != nil {
			t.Fatal(err)
		}
	}
	// The removed segment is never fetched, on either read: that many bytes
	// of the film's ciphertext never came from the news server.
	want := int64(len(data)) - int64(tok.BlockLen())
	if fetched.Load() < want {
		t.Errorf("fetched %d bytes, want at least %d (the film minus its one lost segment)", fetched.Load(), want)
	}
	if len(h.gaps) != 1 || h.gaps[0] != 2 || h.total != r.NSeg() || h.names[0] != "Film.mkv" {
		t.Errorf("gaps %v of %d named %v, want [2] of %d named Film.mkv", h.gaps, h.total, h.names, r.NSeg())
	}
}

func TestHooksHearAGiveUp(t *testing.T) {
	news, tok, data, p := newsWith(t, 1_000_000)
	for i := 2; i <= 6; i++ {
		news.Remove(tok.SegmentID(uint64(i), 0))
	}
	var fetched atomic.Int64
	h := &heard{}
	v, err := PooledWith(p, func() int { return 0 }, hooksFor(h, &fetched))(tok, "Film.mkv", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := v.File
	if _, err := r.ReadAt(make([]byte, len(data)), 0); err == nil {
		t.Fatal("expected the read to fail on five lost segments in a row")
	}
	if len(h.gaveUp) != 1 || h.gaveUp[0] != 6 {
		t.Errorf("gave up on %v, want [6]", h.gaveUp)
	}
}

// A cached segment is not fetched again, so it is not counted again: the
// counter measures the news server, not the player (docs/web-design.md §5.1).
func TestACachedReadCountsNothing(t *testing.T) {
	_, tok, _, p := newsWith(t, 300_000)
	var fetched atomic.Int64
	v, err := PooledWith(p, func() int { return 0 }, hooksFor(&heard{}, &fetched))(tok, "Film.mkv", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := v.File
	buf := make([]byte, 1000)
	r.ReadAt(buf, 0)
	first := fetched.Load()
	r.ReadAt(buf, 0)
	if fetched.Load() != first {
		t.Errorf("a cached read counted %d more bytes", fetched.Load()-first)
	}
}

func TestPooledWithAsksTheDepthOnEveryOpen(t *testing.T) {
	_, tok, _, p := newsWith(t, 300_000)
	asked := 0
	open := PooledWith(p, func() int { asked++; return 2 }, Hooks{})
	open(tok, "a.mkv", nil)
	open(tok, "b.mkv", nil)
	if asked != 2 {
		t.Errorf("depth asked %d times, want once per open", asked)
	}
}
