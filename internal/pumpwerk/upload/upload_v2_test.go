package upload

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/yenc"
)

// v2Files is the reference folder of the sevenz tests: a film with
// subtitles, an empty file, an empty folder and non-ASCII names.
func v2Files() map[string][]byte {
	return map[string][]byte{
		"film.mkv":       payload(3 << 20),
		"film.nfo":       []byte("Ein Film.\n"),
		"Subs/de.srt":    deterministic(1500, 22),
		"Subs/en.srt":    deterministic(1499, 23),
		"leer.txt":       nil,
		"Ünïcödé/日本.txt": []byte("こんにちは\n"),
	}
}

func writeFolder(t *testing.T, files map[string][]byte, emptyDirs ...string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "src")
	for p, b := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range emptyDirs {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func scanFolder(t *testing.T, root string) *sevenz.Tree {
	t.Helper()
	tree, err := sevenz.ScanDir(root)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func v2TokenFor(t *testing.T, tree *sevenz.Tree, recovery uint8) token.Token {
	t.Helper()
	size, err := sevenz.StreamSize(tree.Entries)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := token.NewV2(uint64(size), 128, recovery)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func v2Options(tok token.Token, tree *sevenz.Tree, sp *spool) Options {
	return Options{Token: tok, Tree: tree, Group: "alt.binaries.test",
		From: "p@example.invalid", Workers: 4, Retries: -1,
		RetryPause: time.Millisecond, Poster: sp.conn}
}

// segment decodes one posted data segment.
func (s *spool) segment(t *testing.T, tok token.Token, i int, gen uint8) []byte {
	t.Helper()
	body, err := s.body(tok.SegmentID(uint64(i), gen))
	if err != nil {
		t.Fatalf("segment %d gen %d: %v", i, gen, err)
	}
	data, _, err := yenc.Decode(body)
	if err != nil {
		t.Fatalf("segment %d gen %d: %v", i, gen, err)
	}
	return data
}

// stream puts the generation 0 segments back together.
func (s *spool) stream(t *testing.T, tok token.Token) []byte {
	t.Helper()
	var out []byte
	for i := 0; i < int(tok.NSeg()); i++ {
		out = append(out, s.segment(t, tok, i, 0)...)
	}
	return out
}

// A folder goes up and comes back through the token alone: every file is
// read out of the posted segments, and the stream holds up against 7-Zip
// and par2cmdline.
func TestFullRunUploadAndReadV2(t *testing.T) {
	files := v2Files()
	root := writeFolder(t, files, "Extras")
	tree := scanFolder(t, root)
	tok := v2TokenFor(t, tree, 20)
	sp := newSpool()

	res, err := Run(context.Background(), nil, v2Options(tok, tree, sp))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if res.Segments != int(tok.NSeg()) {
		t.Errorf("%d segments, expected %d", res.Segments, tok.NSeg())
	}
	if res.PAR2Parts == 0 {
		t.Error("no PAR2 articles for recovery=20")
	}

	a, err := sevenz.Open(sevenz.KeysOf(tok), tok.StreamSize(), tok.BlockLen(),
		func(i int) ([]byte, error) {
			body, err := sp.body(tok.SegmentID(uint64(i), 0))
			if err != nil {
				return nil, err
			}
			data, _, err := yenc.Decode(body)
			return data, err
		})
	if err != nil {
		t.Fatalf("open the posted stream: %v", err)
	}
	seen := 0
	for _, e := range a.Entries() {
		if e.Dir {
			continue
		}
		want, ok := files[e.Path]
		if !ok {
			t.Errorf("unexpected entry %q", e.Path)
			continue
		}
		ra, size, err := a.ReaderAt(e.Path)
		if err != nil {
			t.Fatalf("%s: %v", e.Path, err)
		}
		got := make([]byte, size)
		if _, err := ra.ReadAt(got, 0); err != nil && err != io.EOF {
			t.Fatalf("%s: %v", e.Path, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the original", e.Path)
		}
		seen++
	}
	if seen != len(files) {
		t.Errorf("%d files read back, %d uploaded", seen, len(files))
	}

	stream := sp.stream(t, tok)
	if int64(len(stream)) != tok.StreamSize() {
		t.Fatalf("stream is %d bytes, the token says %d", len(stream), tok.StreamSize())
	}
	dir := t.TempDir()
	name := ArticleName(tok)
	if !strings.HasSuffix(name, ".7z") {
		t.Fatalf("article name %q does not end in .7z", name)
	}
	if err := os.WriteFile(filepath.Join(dir, name), stream, 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("7zz", func(t *testing.T) {
		bin := lookupTool(t, "7zz")
		cmd := exec.Command(bin, "t", "-p"+tok.Password(), filepath.Join(dir, name))
		cmd.Stdin = strings.NewReader("")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("7zz t: %v\n%s", err, out)
		}
	})

	t.Run("par2", func(t *testing.T) {
		bin := lookupTool(t, "par2")
		parts := map[string][]byte{}
		for j := 0; j < res.PAR2Parts; j++ {
			body, err := sp.body(tok.PAR2ID(uint64(j), 0))
			if err != nil {
				t.Fatalf("PAR2 article %d: %v", j, err)
			}
			data, part, err := yenc.Decode(body)
			if err != nil {
				t.Fatalf("PAR2 article %d: %v", j, err)
			}
			parts[part.Name] = append(parts[part.Name], data...)
		}
		for n, b := range parts {
			if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command(bin, "verify", name+".par2")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("par2 verify: %v\n%s", err, out)
		}
		if !strings.Contains(string(out), "All files are correct") {
			t.Errorf("no \"All files are correct\":\n%s", out)
		}
	})
}

func lookupTool(t *testing.T, name string) string {
	t.Helper()
	if testing.Short() {
		t.Skipf("%s counter-check does not run under -short", name)
	}
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s not found, skipping the counter-check", name)
	}
	return p
}

// headSpool keeps the subject line the spool throws away.
type headSpool struct {
	*spool
	mu   sync.Mutex
	subj map[string]string // message ID → subject
}

func newHeadSpool() *headSpool { return &headSpool{spool: newSpool(), subj: map[string]string{}} }

func (h *headSpool) conn() (Articles, error) { return &headConn{h: h}, nil }

type headConn struct{ h *headSpool }

func (c *headConn) Close() error { return nil }

func (c *headConn) Post(article string) (string, error) {
	head, _, _ := strings.Cut(article, "\r\n\r\n")
	var id, subj string
	for _, l := range strings.Split(head, "\r\n") {
		if v, ok := strings.CutPrefix(l, "Message-ID: "); ok {
			id = v
		}
		if v, ok := strings.CutPrefix(l, "Subject: "); ok {
			subj = v
		}
	}
	c.h.mu.Lock()
	c.h.subj[id] = subj
	c.h.mu.Unlock()
	return (&spoolConn{s: c.h.spool}).Post(article)
}

// Spec §13.7: segment 0 and every segment carrying header or pointer bytes
// go out under gen 0 and gen 1, byte-identical; nothing else gets a copy.
func TestDirectorySegmentsGoOutTwice(t *testing.T) {
	for _, tc := range []struct {
		name    string
		files   map[string][]byte
		minDirs int // segment 0 and at least this many more
	}{
		{"reference folder", v2Files(), 1},
		{"one segment", map[string][]byte{"a.txt": []byte("tiny\n")}, 1},
		// Segment 0 and a header across two segments at least.
		{"header across segments", manyFiles(4000), 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := scanFolder(t, writeFolder(t, tc.files))
			tok := v2TokenFor(t, tree, 0)
			dirs, err := DirSegments(tok, tree)
			if err != nil {
				t.Fatal(err)
			}
			if !dirs[0] || !dirs[int(tok.NSeg())-1] {
				t.Fatalf("directory segments %v lack segment 0 or the last one", dirs)
			}
			if len(dirs) < tc.minDirs {
				t.Fatalf("%d directory segments; the case needs at least %d", len(dirs), tc.minDirs)
			}

			hs := newHeadSpool()
			o := v2Options(tok, tree, hs.spool)
			o.Poster = hs.conn
			var mu sync.Mutex
			posted := map[[2]int]int{}
			o.OnPosted = func(k source.Kind, i int, gen uint8) {
				mu.Lock()
				posted[[2]int{i, int(gen)}]++
				mu.Unlock()
			}
			var lastTotal atomic.Int64
			o.Progress = func(_, total int, _ string) { lastTotal.Store(int64(total)) }

			res, err := Run(context.Background(), nil, o)
			if err != nil {
				t.Fatal(err)
			}
			nSeg := int(tok.NSeg())
			if res.Segments != nSeg || res.DirCopies != len(dirs) {
				t.Errorf("Segments %d, DirCopies %d; want %d and %d",
					res.Segments, res.DirCopies, nSeg, len(dirs))
			}
			if got := hs.count(); got != nSeg+len(dirs) {
				t.Errorf("%d articles posted, want %d", got, nSeg+len(dirs))
			}
			if lastTotal.Load() != int64(nSeg+len(dirs)) {
				t.Errorf("progress total %d, want %d", lastTotal.Load(), nSeg+len(dirs))
			}
			for i := 0; i < nSeg; i++ {
				id0, id1 := tok.SegmentID(uint64(i), 0), tok.SegmentID(uint64(i), 1)
				if posted[[2]int{i, 0}] != 1 {
					t.Errorf("segment %d gen 0 reported %d times", i, posted[[2]int{i, 0}])
				}
				if !dirs[i] {
					if hs.has(id1) || posted[[2]int{i, 1}] != 0 {
						t.Errorf("segment %d is no directory segment but has a copy", i)
					}
					continue
				}
				if posted[[2]int{i, 1}] != 1 {
					t.Errorf("segment %d gen 1 reported %d times", i, posted[[2]int{i, 1}])
				}
				b0, err0 := hs.body(id0)
				b1, err1 := hs.body(id1)
				if err0 != nil || err1 != nil {
					t.Fatalf("segment %d: %v / %v", i, err0, err1)
				}
				if id0 == id1 {
					t.Errorf("segment %d: both copies share the message ID", i)
				}
				if !bytes.Equal(b0, b1) {
					t.Errorf("segment %d: the two copies differ", i)
				}
				if hs.subj[id0] != hs.subj[id1] {
					t.Errorf("segment %d: subjects %q and %q", i, hs.subj[id0], hs.subj[id1])
				}
			}
			t.Logf("%d segments, directory segments %v", nSeg, dirs)
		})
	}
}

// manyFiles gives a header longer than one 128 KiB segment.
func manyFiles(n int) map[string][]byte {
	m := make(map[string][]byte, n)
	for i := 0; i < n; i++ {
		m[filepath.ToSlash(filepath.Join("d", strings.Repeat("x", 20)+strconv.Itoa(i)+".txt"))] = []byte{byte(i), byte(i >> 8), 1}
	}
	return m
}

func TestV2RunIsDeterministic(t *testing.T) {
	tree := scanFolder(t, writeFolder(t, v2Files(), "Extras"))
	tok := v2TokenFor(t, tree, 15)
	a, b := newSpool(), newSpool()
	if _, err := Run(context.Background(), nil, v2Options(tok, tree, a)); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), nil, v2Options(tok, tree, b)); err != nil {
		t.Fatal(err)
	}
	sameArticles(t, a.articles(), b.articles())
}

func sameArticles(t *testing.T, want, got map[string][]byte) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("%d articles against %d", len(got), len(want))
	}
	for id, body := range want {
		other, ok := got[id]
		if !ok {
			t.Errorf("article %s missing", id)
			continue
		}
		if !bytes.Equal(body, other) {
			t.Errorf("article %s differs between the two runs", id)
		}
	}
}

// For version 2 a further PAR2 pass reopens the files through Tree.Open;
// Options.Reopen is not needed.
func TestV2PassesPostTheSameArticlesAsOnePass(t *testing.T) {
	tree := scanFolder(t, writeFolder(t, v2Files(), "Extras"))
	tok := v2TokenFor(t, tree, 25)
	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery),
		par2.DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	if geo.ParityBlocks < 3 {
		t.Fatalf("%d recovery blocks — too few to split meaningfully", geo.ParityBlocks)
	}

	single := newSpool()
	if _, err := Run(context.Background(), nil, v2Options(tok, tree, single)); err != nil {
		t.Fatalf("single pass: %v", err)
	}

	var opens atomic.Int32
	counted := *tree
	counted.Open = func(p string) (io.ReadCloser, error) {
		opens.Add(1)
		return tree.Open(p)
	}
	split := newSpool()
	o := v2Options(tok, &counted, split)
	o.PAR2Budget = int64(geo.Par2BlockLen)
	if _, err := Run(context.Background(), nil, o); err != nil {
		t.Fatalf("split into passes: %v", err)
	}

	withContent := 0
	for _, e := range tree.Entries {
		if e.Size > 0 {
			withContent++
		}
	}
	if want := int32(withContent * geo.ParityBlocks); opens.Load() != want {
		t.Fatalf("files opened %d times, expected %d — the run did not split "+
			"into one pass per recovery block", opens.Load(), want)
	}
	sameArticles(t, single.articles(), split.articles())
}

func TestV2SelectiveRepost(t *testing.T) {
	tree := scanFolder(t, writeFolder(t, v2Files(), "Extras"))
	tok := v2TokenFor(t, tree, 10)
	dirs, err := DirSegments(tok, tree)
	if err != nil {
		t.Fatal(err)
	}
	if dirs[5] || tok.NSeg() <= 5 {
		t.Fatalf("segment 5 must be an ordinary segment: %v of %d", dirs, tok.NSeg())
	}
	full := newSpool()
	if _, err := Run(context.Background(), nil, v2Options(tok, tree, full)); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name     string
		only     map[int]uint8
		want     [][2]int // index, gen
		segments int
		copies   int
	}{
		{"named generations", map[int]uint8{0: 2, 5: 1}, [][2]int{{0, 2}, {5, 1}}, 2, 0},
		{"directory segment at gen 0", map[int]uint8{0: 0}, [][2]int{{0, 0}, {0, 1}}, 1, 1},
		{"ordinary segment at gen 0", map[int]uint8{5: 0}, [][2]int{{5, 0}}, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp := newSpool()
			o := v2Options(tok, tree, sp)
			o.OnlySegments = tc.only
			res, err := Run(context.Background(), nil, o)
			if err != nil {
				t.Fatal(err)
			}
			if sp.count() != len(tc.want) {
				t.Errorf("%d articles posted, want %d", sp.count(), len(tc.want))
			}
			if res.Segments != tc.segments || res.DirCopies != tc.copies || res.PAR2Parts != 0 {
				t.Errorf("Result %+v, want %d segments and %d copies", res, tc.segments, tc.copies)
			}
			for _, w := range tc.want {
				got, err := sp.body(tok.SegmentID(uint64(w[0]), uint8(w[1])))
				if err != nil {
					t.Fatalf("segment %d gen %d not posted", w[0], w[1])
				}
				orig, err := full.body(tok.SegmentID(uint64(w[0]), 0))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, orig) {
					t.Errorf("segment %d gen %d differs from the first upload", w[0], w[1])
				}
			}
		})
	}
}

func TestV2RefusesATreeOfAnotherSize(t *testing.T) {
	root := writeFolder(t, v2Files())
	tree := scanFolder(t, root)
	tok := v2TokenFor(t, tree, 10)
	other := scanFolder(t, writeFolder(t, map[string][]byte{"film.mkv": payload(1 << 20)}))
	sp := newSpool()
	if _, err := Run(context.Background(), nil, v2Options(tok, other, sp)); err == nil {
		t.Fatal("Run accepted a folder of another size")
	}
	if sp.count() != 0 {
		t.Errorf("%d articles posted before the refusal", sp.count())
	}
	if _, err := DirSegments(tok, other); err == nil {
		t.Error("DirSegments accepted a folder of another size")
	}
}

// A run must say which kind of source it got before it posts anything.
func TestRunRefusesAMismatchedSource(t *testing.T) {
	tree := scanFolder(t, writeFolder(t, v2Files()))
	v2 := v2TokenFor(t, tree, 0)
	v1, err := token.New(1000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		tok  token.Token
		src  io.Reader
		tree *sevenz.Tree
	}{
		{"v2 without a tree", v2, nil, nil},
		{"v2 with a source", v2, bytes.NewReader(nil), tree},
		{"v1 with a tree", v1, bytes.NewReader(make([]byte, 1000)), tree},
		{"v1 without a source", v1, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp := newSpool()
			o := v2Options(tc.tok, tc.tree, sp)
			if _, err := Run(context.Background(), tc.src, o); err == nil {
				t.Fatal("Run accepted the mismatch")
			}
			if sp.count() != 0 {
				t.Errorf("%d articles posted", sp.count())
			}
		})
	}
}

func TestV2AbortsWhenAFileGrows(t *testing.T) {
	root := writeFolder(t, v2Files())
	tree := scanFolder(t, root)
	tok := v2TokenFor(t, tree, 10)
	f, err := os.OpenFile(filepath.Join(root, "film.mkv"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("more")); err != nil {
		t.Fatal(err)
	}
	f.Close()

	_, err = Run(context.Background(), nil, v2Options(tok, tree, newSpool()))
	if !errors.Is(err, sevenz.ErrSizeChanged) {
		t.Fatalf("error %v does not wrap sevenz.ErrSizeChanged", err)
	}
}
