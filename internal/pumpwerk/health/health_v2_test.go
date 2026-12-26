package health

import (
	"bytes"
	"context"
	"errors"
	mrand "math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
)

// v2Upload posts a small folder as a version 2 stream into a fresh nntptest
// server, every directory segment under generations 0 and 1 (Spec §13.7).
// It returns the directory segments in ascending order.
func v2Upload(t *testing.T) (*nntptest.Server, token.Token, []int) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "src")
	film := make([]byte, 1<<20)
	mrand.NewChaCha8([32]byte{1}).Read(film)
	files := map[string][]byte{
		"film.mkv":    film,
		"film.nfo":    []byte("A film.\n"),
		"Subs/de.srt": []byte("1\n00:00:01,000 --> 00:00:02,000\nHallo\n"),
	}
	for p, b := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tree, err := sevenz.ScanDir(root)
	if err != nil {
		t.Fatal(err)
	}
	size, err := sevenz.StreamSize(tree.Entries)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := token.NewV2(uint64(size), 128, 10)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	if _, err := upload.Run(context.Background(), nil, v2PostOptions(srv, tok, tree)); err != nil {
		t.Fatalf("upload: %v", err)
	}
	set, err := upload.DirSegments(tok, tree)
	if err != nil {
		t.Fatal(err)
	}
	var dirs []int
	for i := range set {
		dirs = append(dirs, i)
	}
	slices.Sort(dirs)
	if len(dirs) < 2 || dirs[len(dirs)-1] != int(tok.NSeg())-1 || int(tok.NSeg()) < 4 {
		t.Fatalf("directory segments %v of %d: the folder no longer makes the stream this test needs",
			dirs, tok.NSeg())
	}
	return srv, tok, dirs
}

func v2PostOptions(srv *nntptest.Server, tok token.Token, tree *sevenz.Tree) upload.Options {
	return upload.Options{Token: tok, Tree: tree, Group: "alt.binaries.test",
		From: "t <t@example.invalid>", Workers: 4, Retries: -1,
		Poster: func() (upload.Articles, error) { return srv.Dial() }}
}

// copyTo puts the stored article of segment i, generation from, under
// generation to as well — a repost, byte for byte.
func copyTo(t *testing.T, srv *nntptest.Server, tok token.Token, i uint64, from, to uint8) {
	t.Helper()
	art, ok := srv.Article(tok.SegmentID(i, from))
	if !ok || art == "" {
		t.Fatalf("segment %d has no article under generation %d", i, from)
	}
	srv.Put(tok.SegmentID(i, to), art)
}

// bodyGone leaves the index entry of an article but takes its body, the
// case HEAD lies about (Spec §7.7).
func bodyGone(srv *nntptest.Server, ids ...string) {
	srv.Remove(ids...)
	srv.Add(ids...)
}

func checkV2(t *testing.T, srv *nntptest.Server, tok token.Token, o Options) Report {
	t.Helper()
	o.Token, o.Dial = tok, srv.Dial
	if o.Workers == 0 {
		o.Workers = 2
	}
	rep, err := Check(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestV2CheckFindsNothingOnAFreshUpload(t *testing.T) {
	srv, tok, _ := v2Upload(t)
	rep := checkV2(t, srv, tok, Options{})
	if !rep.Complete() || rep.NeedsCopies() || len(rep.Repaired) != 0 {
		t.Errorf("report %+v; want complete with nothing to copy", rep)
	}
}

// Spec §13.7: one copy left is still complete, but wants a second one. Gen 1
// is gone from this server without a trace, yet the copy goes to gen 2: the
// upload used gen 1, and a peer may still hold it (Spec §6).
func TestV2CheckFindsAThinDirectory(t *testing.T) {
	srv, tok, dirs := v2Upload(t)
	srv.Remove(tok.SegmentID(0, 1))

	var (
		mu         sync.Mutex
		done, tot  int
		progressed bool
	)
	rep := checkV2(t, srv, tok, Options{Progress: func(d, n int) {
		mu.Lock()
		done, tot, progressed = d, n, true
		mu.Unlock()
	}})
	want := []Item{{Kind: source.Segment, Index: 0, Gen: 2, Found: true}}
	if !slices.Equal(rep.DirThin, want) {
		t.Errorf("DirThin = %+v; want %+v", rep.DirThin, want)
	}
	if len(rep.SegmentsLost) != 0 || !rep.Complete() || !rep.NeedsCopies() {
		t.Errorf("lost %v, Complete %v, NeedsCopies %v; want nothing lost, complete, copies needed",
			rep.SegmentsLost, rep.Complete(), rep.NeedsCopies())
	}
	if !progressed || done != tot {
		t.Errorf("progress ended at %d/%d", done, tot)
	}
	plan := rep.Repost()
	if len(plan.Copies) != 1 || plan.Copies[0] != 2 || len(plan.Segments) != 0 || len(plan.Stuck) != 0 {
		t.Errorf("plan %+v; want segment 0 copied under generation 2 and nothing else", plan)
	}

	// The last directory segment is probed in every generation too.
	last := dirs[len(dirs)-1]
	var asked []uint8
	for _, id := range srv.Fetched() {
		for g := uint8(0); g <= source.MaxGen; g++ {
			if id == tok.SegmentID(uint64(last), g) && !slices.Contains(asked, g) {
				asked = append(asked, g)
			}
		}
	}
	if len(asked) != source.MaxGen+1 {
		t.Errorf("segment %d was fetched in generations %v; want all of 0…%d", last, asked, source.MaxGen)
	}
}

// The copy goes one above the highest generation the server knows, body or
// not, and never below 2.
func TestV2CheckCopiesAboveTheHighestKnownGeneration(t *testing.T) {
	srv, tok, dirs := v2Upload(t)
	last := uint64(dirs[len(dirs)-1])
	srv.Remove(tok.SegmentID(last, 0))

	rep := checkV2(t, srv, tok, Options{})
	want := []Item{{Kind: source.Segment, Index: last, Gen: 2, Found: true}}
	if !slices.Equal(rep.DirThin, want) {
		t.Errorf("DirThin = %+v; want %+v", rep.DirThin, want)
	}
	// Found under generation 1 only: that is what Repaired has always meant.
	if len(rep.Repaired) != 1 || rep.Repaired[0].Index != last || rep.Repaired[0].Gen != 1 {
		t.Errorf("Repaired = %+v; want segment %d in generation 1", rep.Repaired, last)
	}

	for _, c := range []struct {
		name string
		gone func(*nntptest.Server, token.Token)
		want uint8
	}{
		{"body gone, HEAD still answers", func(srv *nntptest.Server, tok token.Token) {
			bodyGone(srv, tok.SegmentID(0, 1))
		}, 2},
		{"a higher generation known by HEAD alone", func(srv *nntptest.Server, tok token.Token) {
			srv.Remove(tok.SegmentID(0, 1))
			srv.Add(tok.SegmentID(0, 3))
		}, 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, tok, _ := v2Upload(t)
			c.gone(srv, tok)
			rep := checkV2(t, srv, tok, Options{})
			want := []Item{{Kind: source.Segment, Index: 0, Gen: c.want, Found: true}}
			if !slices.Equal(rep.DirThin, want) {
				t.Errorf("DirThin = %+v; want %+v", rep.DirThin, want)
			}
		})
	}
}

func TestV2CheckCountsALostDirectorySegmentAsLost(t *testing.T) {
	srv, tok, _ := v2Upload(t)
	bodyGone(srv, tok.SegmentID(0, 0), tok.SegmentID(0, 1))

	rep := checkV2(t, srv, tok, Options{})
	if !slices.Equal(rep.SegmentsLost, []uint64{0}) || len(rep.DirThin) != 0 || rep.NeedsCopies() {
		t.Errorf("lost %v, DirThin %+v; want segment 0 lost and nothing thin", rep.SegmentsLost, rep.DirThin)
	}
	if g, ok := rep.SegmentsLostGen[0]; !ok || g != 1 {
		t.Errorf("SegmentsLostGen = %v; want segment 0 seen under generation 1", rep.SegmentsLostGen)
	}
	if plan := rep.Repost(); plan.Segments[0] != 2 || len(plan.Copies) != 0 {
		t.Errorf("plan %+v; want segment 0 reposted under generation 2", plan)
	}
}

// Lost without a trace in every generation, a directory segment still goes
// back above both generations the upload used; an ordinary segment of the
// same upload goes to gen 1 as in version 1.
func TestV2CheckPlansALostDirectorySegmentAtGenerationTwo(t *testing.T) {
	srv, tok, dirs := v2Upload(t)
	if dirs[1] == 1 {
		t.Fatal("segment 1 is a directory segment; the test needs a data segment there")
	}
	srv.Remove(tok.SegmentID(0, 0), tok.SegmentID(0, 1), tok.SegmentID(1, 0))

	rep := checkV2(t, srv, tok, Options{})
	if !slices.Equal(rep.SegmentsLost, []uint64{0, 1}) || len(rep.SegmentsLostGen) != 0 {
		t.Fatalf("lost %v (%v); want segments 0 and 1 with no trace", rep.SegmentsLost, rep.SegmentsLostGen)
	}
	plan := rep.Repost()
	if plan.Segments[0] != 2 || plan.Segments[1] != 1 || len(plan.Segments) != 2 {
		t.Errorf("plan %v; want segment 0 under generation 2 and segment 1 under 1", plan.Segments)
	}
}

func TestV2CheckAfterARepost(t *testing.T) {
	srv, tok, _ := v2Upload(t)
	copyTo(t, srv, tok, 0, 1, 2)
	srv.Remove(tok.SegmentID(0, 0))

	rep := checkV2(t, srv, tok, Options{})
	if !rep.Complete() || rep.NeedsCopies() || len(rep.DirThin) != 0 {
		t.Errorf("report %+v; want nothing to do", rep)
	}
}

// When the server still knows the segment under source.MaxGen, there is no
// generation left for a copy.
func TestV2CheckCannotCopyAboveMaxGen(t *testing.T) {
	srv, tok, _ := v2Upload(t)
	srv.Remove(tok.SegmentID(0, 1))
	srv.Add(tok.SegmentID(0, source.MaxGen))

	rep := checkV2(t, srv, tok, Options{})
	if len(rep.DirThin) != 1 || rep.DirThin[0].Index != 0 {
		t.Fatalf("DirThin = %+v; want segment 0", rep.DirThin)
	}
	plan := rep.Repost()
	want := []Item{{Kind: source.Segment, Index: 0, Gen: source.MaxGen, Found: true}}
	if len(plan.Copies) != 0 || len(plan.Stuck) != 0 || !slices.Equal(plan.CopiesStuck, want) {
		t.Errorf("plan %+v; want segment 0 in CopiesStuck at generation %d, Stuck empty", plan, source.MaxGen)
	}
}

// Without a readable last segment the pointer cannot be read, and segment 0
// and the last one stand in for the directory.
func TestV2CheckWithoutTheLastSegment(t *testing.T) {
	srv, tok, dirs := v2Upload(t)
	last := uint64(dirs[len(dirs)-1])
	srv.Remove(tok.SegmentID(last, 0), tok.SegmentID(last, 1))
	srv.Remove(tok.SegmentID(0, 1))

	rep := checkV2(t, srv, tok, Options{})
	if !slices.Equal(rep.SegmentsLost, []uint64{last}) {
		t.Errorf("lost %v; want segment %d", rep.SegmentsLost, last)
	}
	want := []Item{{Kind: source.Segment, Index: 0, Gen: 2, Found: true}}
	if !slices.Equal(rep.DirThin, want) {
		t.Errorf("DirThin = %+v; want %+v", rep.DirThin, want)
	}
	if plan := rep.Repost(); plan.Segments[int(last)] != 2 {
		t.Errorf("plan %v; want segment %d under generation 2", plan.Segments, last)
	}
}

// Without the pointer the directory's extent is unknown: a lost segment
// may be a header segment the first upload posted under generations 0 and
// 1, so every lost segment gets the floor of generation 2.
func TestV2RepostWithoutThePointerKeepsEveryLostSegmentAtTwo(t *testing.T) {
	srv, tok, dirs := v2Upload(t)
	last := uint64(dirs[len(dirs)-1])
	data := uint64(1)
	for slices.Contains(dirs, int(data)) {
		data++
	}
	if data >= last {
		t.Fatalf("no segment outside the directory segments %v", dirs)
	}
	srv.Remove(tok.SegmentID(last, 0), tok.SegmentID(last, 1), tok.SegmentID(data, 0))

	plan := checkV2(t, srv, tok, Options{}).Repost()
	for _, i := range []uint64{data, last} {
		if g := plan.Segments[int(i)]; g != 2 {
			t.Errorf("segment %d planned under generation %d; want 2", i, g)
		}
	}
}

func TestCopyThinPostsTheSurvivingBytes(t *testing.T) {
	srv, tok, dirs := v2Upload(t)
	last := uint64(dirs[len(dirs)-1])
	bodyGone(srv, tok.SegmentID(0, 1))
	srv.Remove(tok.SegmentID(last, 0))

	rep := checkV2(t, srv, tok, Options{})
	plan := rep.Repost()
	if len(plan.Copies) != 2 {
		t.Fatalf("plan %+v; want two copies", plan)
	}
	conn, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	res, err := CopyThin(context.Background(), source.New(tok, conn),
		v2PostOptions(srv, tok, nil), plan)
	if err != nil {
		t.Fatal(err)
	}
	if res.Segments != 2 {
		t.Errorf("posted %d segments; want 2", res.Segments)
	}
	for _, c := range []struct {
		i        uint64
		from, to uint8
	}{{0, 0, 2}, {last, 1, 2}} {
		a, _ := srv.Article(tok.SegmentID(c.i, c.from))
		b, _ := srv.Article(tok.SegmentID(c.i, c.to))
		if body(a) == "" || body(a) != body(b) {
			t.Errorf("segment %d: the copy under generation %d differs from generation %d", c.i, c.to, c.from)
		}
	}

	rep = checkV2(t, srv, tok, Options{})
	if !rep.Complete() || rep.NeedsCopies() {
		t.Errorf("after the copies: %+v; want two copies of every directory segment", rep)
	}
}

func body(article string) string {
	_, b, _ := bytes.Cut([]byte(article), []byte("\r\n\r\n"))
	return string(b)
}

func TestCopyThinWithNothingToCopy(t *testing.T) {
	res, err := CopyThin(context.Background(), nil, upload.Options{}, RepostPlan{})
	if err != nil || res != (upload.Result{}) {
		t.Errorf("CopyThin = %+v, %v; want nothing posted", res, err)
	}
}

// Version 1 knows no directory segments: no extra request, nothing thin.
func TestV1CheckIsUnchanged(t *testing.T) {
	srv, tok := uploaded(t, 600_000, 10, nil)
	rep, err := Check(context.Background(), Options{Token: tok, Workers: 2, Sample: 1,
		Dial: func() (*nntp.Conn, error) { return srv.Dial() }})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.DirThin) != 0 || rep.NeedsCopies() || !rep.Complete() {
		t.Errorf("report %+v; want complete and nothing thin", rep)
	}
	n := rep.Segments + rep.PAR2Parts
	if h, f := len(srv.Heads()), len(srv.Fetched()); h != n || f != n || rep.BodiesChecked != n {
		t.Errorf("%d HEAD, %d ARTICLE, %d bodies counted; want %d each", h, f, rep.BodiesChecked, n)
	}
}

// The directory phase keeps the rule of every other one: a cancelled check
// returns the zero report, never a half finding.
func TestV2CheckDiscardsThePartialFindingOnCancel(t *testing.T) {
	srv, tok, _ := v2Upload(t)
	bodyGone(srv, tok.SegmentID(0, 1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var heads int
	rep, err := Check(ctx, Options{Token: tok, Workers: 1, Dial: srv.Dial,
		Progress: func(done, total int) {
			if heads == 0 {
				heads = total
			}
			if done == heads+1 {
				cancel()
			}
		}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error is %v, expected context.Canceled", err)
	}
	if !empty(rep) || rep.DirThin != nil || rep.BodiesChecked != 0 {
		t.Errorf("report is %+v, expected the zero value", rep)
	}
}
