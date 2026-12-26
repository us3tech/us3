package source

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"

	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/source/sourcetest"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/yenc"
	"github.com/us3tech/us3/internal/shared/zipaes"
)

func serve(t *testing.T, n int) (*nntptest.Server, token.Token, []byte) {
	t.Helper()
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	data := sourcetest.Data(n, 7)
	return srv, sourcetest.Upload(t, srv, data, "mkv"), data
}

// readAll decrypts the whole file through src, the way a player would.
func readAll(t *testing.T, tok token.Token, src *Source) []byte {
	t.Helper()
	l, err := zipaes.NewLayout(tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(zipaes.NewReader(l, tok.BlockLen(), src.SegmentFunc()).SectionReader())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// dialEach hands every call its own connection — the most concurrent a
// Conns can be.
type dialEach struct{ srv *nntptest.Server }

func (d dialEach) Do(fn func(*nntp.Conn) error) error {
	c, err := d.srv.Dial()
	if err != nil {
		return err
	}
	defer c.Close()
	return fn(c)
}

// recording keeps what the source reported to its Conns.
type recording struct {
	c    *nntp.Conn
	errs []error
}

func (r *recording) Do(fn func(*nntp.Conn) error) error {
	err := fn(r.c)
	r.errs = append(r.errs, err)
	return err
}

func TestNewStillReadsOverOneConnection(t *testing.T) {
	srv, tok, data := serve(t, 500_000)
	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got := readAll(t, tok, New(tok, c)); !bytes.Equal(got, data) {
		t.Fatal("file read over one connection differs")
	}
}

// One Source shared by every reader of an entry: that is what the WebDAV
// side does, so its generation cache and counters must hold under load.
func TestPooledSourceIsSafeForConcurrentUse(t *testing.T) {
	srv, tok, data := serve(t, 900_000)
	src := NewPooled(tok, dialEach{srv})

	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := readAll(t, tok, src); !bytes.Equal(got, data) {
				t.Error("concurrent read differs")
			}
		}()
	}
	wg.Wait()
}

// A missing article is an answer, not a broken connection: a pool must not
// throw the connection away and ask again.
func TestMissingArticleIsNotReportedAsTransportFailure(t *testing.T) {
	srv, tok, _ := serve(t, 300_000)
	for gen := uint8(0); gen <= MaxGen; gen++ {
		srv.Remove(tok.SegmentID(1, gen))
	}
	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rec := &recording{c: c}

	if _, _, err := NewPooled(tok, rec).Get(Segment, 1); err == nil {
		t.Fatal("a segment missing in every generation was found")
	}
	for _, err := range rec.errs {
		if err != nil {
			t.Errorf("reported %v to Conns, want nil for a missing article", err)
		}
	}
}

// A dead connection ends the search at once; asking eight more generations
// over it would only repeat the failure.
func TestBrokenConnectionIsReportedToConns(t *testing.T) {
	srv, tok, _ := serve(t, 300_000)
	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	rec := &recording{c: c}
	src := NewPooled(tok, rec)

	if _, _, err := src.Get(Segment, 0); err == nil {
		t.Fatal("read over a closed connection succeeded")
	}
	if len(rec.errs) != 1 || rec.errs[0] == nil || !isTransport(rec.errs[0]) {
		t.Fatalf("Conns saw %v, want one transport error", rec.errs)
	}
	if src.Probes != 1 {
		t.Errorf("%d probes over a dead connection, want 1", src.Probes)
	}
}

// A server fault answers STAT with something other than 223/430 (e.g.
// 503). That is neither a hit nor a miss, so health.Check must see it as
// an error, not as a loss — and a pool must not discard the connection
// over it, since the fault is the server's, not the transport's.
func TestServerFaultOnStatIsAnErrorNotATransportFailure(t *testing.T) {
	srv, tok, _ := serve(t, 300_000)
	srv.FailAll(true)
	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rec := &recording{c: c}

	_, found, err := NewPooled(tok, rec).Locate(Segment, 0)
	if err == nil {
		t.Fatal("a server fault on STAT was not reported as an error")
	}
	if found {
		t.Error("a server fault was reported as found")
	}
	for _, err := range rec.errs {
		if err != nil {
			t.Errorf("reported %v to Conns, want nil for a server fault", err)
		}
	}
}

// The Locate counterpart of TestBrokenConnectionIsReportedToConns: a dead
// connection must be reported to Conns as a transport failure here too.
func TestLocateReportsBrokenConnectionToConns(t *testing.T) {
	srv, tok, _ := serve(t, 300_000)
	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	rec := &recording{c: c}

	if _, _, err := NewPooled(tok, rec).Locate(Segment, 0); err == nil {
		t.Fatal("Locate over a closed connection succeeded")
	}
	if len(rec.errs) != 1 || rec.errs[0] == nil || !isTransport(rec.errs[0]) {
		t.Fatalf("Conns saw %v, want one transport error", rec.errs)
	}
}

// newTestSource builds a small upload and returns a Source over it after
// letting mutate change what the server holds or how it answers.
func newTestSource(t *testing.T, mutate func(srv *nntptest.Server, tok token.Token)) *Source {
	t.Helper()
	srv, tok, _ := serve(t, 300_000)
	mutate(srv, tok)
	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return New(tok, c)
}

// newCountingSource is newTestSource plus a pointer to the running count of
// STAT/ARTICLE requests sent, so a test can prove the negative cache stops
// a repeated search rather than merely trusting it did.
func newCountingSource(t *testing.T, mutate func(srv *nntptest.Server, tok token.Token)) (*Source, *int) {
	t.Helper()
	s := newTestSource(t, mutate)
	return s, &s.Probes
}

// replyAll makes every generation of segment 1 answer the same way: 430
// removes the article, 503 makes the server fail every request, and 0
// leaves a garbled body so ARTICLE answers 220 but yEnc decoding fails.
func replyAll(code int) func(srv *nntptest.Server, tok token.Token) {
	return func(srv *nntptest.Server, tok token.Token) {
		switch code {
		case 430:
			for gen := uint8(0); gen <= MaxGen; gen++ {
				srv.Remove(tok.SegmentID(1, gen))
			}
		case 503:
			srv.FailAll(true)
		case 0:
			for gen := uint8(0); gen <= MaxGen; gen++ {
				id := tok.SegmentID(1, gen)
				srv.Put(id, "Message-ID: "+id+"\r\n\r\nnot yenc data\r\n")
			}
		default:
			panic(fmt.Sprintf("replyAll: unsupported code %d", code))
		}
	}
}

// Spec §8.1: gone in every generation is a loss; a server fault is not.
func TestMissingInEveryGenerationIsFlagged(t *testing.T) {
	s := newTestSource(t, replyAll(430))
	_, _, err := s.Get(Segment, 1)
	if err == nil || !IsMissing(err) {
		t.Fatalf("got %v, want ErrMissing", err)
	}
}

func TestServerFaultIsNotAMissingArticle(t *testing.T) {
	s := newTestSource(t, replyAll(503))
	_, _, err := s.Get(Segment, 1)
	if err == nil || IsMissing(err) {
		t.Fatalf("got %v, want a plain error", err)
	}
}

// A damaged article is a loss too: no generation holds a usable one.
func TestUnusableArticleInEveryGenerationIsAMissingArticle(t *testing.T) {
	s := newTestSource(t, replyAll(0 /* 220 with a broken yEnc body */))
	_, _, err := s.Get(Segment, 1)
	if err == nil || !IsMissing(err) {
		t.Fatalf("got %v, want ErrMissing", err)
	}
}

// Without this, a player that retries the range searches all nine
// generations again every time (docs/spike-fehlstellen.md).
func TestASecondAccessDoesNotSearchAgain(t *testing.T) {
	s, calls := newCountingSource(t, replyAll(430))
	s.Get(Segment, 1)
	first := *calls
	s.Get(Segment, 1)
	if *calls != first {
		t.Errorf("second access made %d more requests", *calls-first)
	}
	if _, _, err := s.Get(Segment, 1); !IsMissing(err) {
		t.Errorf("remembered loss came back as %v", err)
	}
}

// A found article must not be poisoned by the memory of a lost one.
func TestAnotherSegmentIsUnaffected(t *testing.T) {
	s := newTestSource(t, replyAll(430))
	if _, _, err := s.Get(Segment, 1); !IsMissing(err) {
		t.Fatalf("setup: segment 1 not flagged missing: %v", err)
	}
	if _, _, err := s.Get(Segment, 0); err != nil {
		t.Errorf("segment 0 affected by segment 1's loss: %v", err)
	}
}

// Locate signals a definitive loss through its bool return, not an error —
// the counterpart of TestMissingInEveryGenerationIsFlagged for Get.
func TestLocateReportsAMissingSegmentAsNotFound(t *testing.T) {
	s := newTestSource(t, replyAll(430))
	gen, found, err := s.Locate(Segment, 1)
	if err != nil || found || gen != 0 {
		t.Fatalf("got (%d, %v, %v), want (0, false, nil)", gen, found, err)
	}
}

// The negative cache is shared with GetPart: a segment Locate already
// found lost in every generation must not be searched for again either.
func TestLocateDoesNotSearchAgainForARememberedLoss(t *testing.T) {
	s := newTestSource(t, replyAll(430))
	s.Locate(Segment, 1)
	first := s.Probes
	gen, found, err := s.Locate(Segment, 1)
	if err != nil || found || gen != 0 {
		t.Fatalf("second Locate returned (%d, %v, %v), want (0, false, nil)", gen, found, err)
	}
	if s.Probes != first {
		t.Errorf("second Locate made %d more requests", s.Probes-first)
	}
}

// Spec §8.1 defines a loss as 430 in every generation 0…MaxGen. A search
// that starts at a remembered generation covers only part of that range,
// so its empty result must not become a loss: a pooled reader reaches
// backends with different retention, and the segment may well still sit in
// a generation below the remembered one.
func TestAPartialSearchDoesNotConcludeALoss(t *testing.T) {
	srv, tok, _ := serve(t, 300_000)
	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	// Re-post segment 1 under generation 2 and take it out of generation 0:
	// what a repaired segment looks like to a reader.
	want, part, _, err := New(tok, c).GetPart(Segment, 1)
	if err != nil {
		t.Fatal(err)
	}
	body, err := yenc.EncodeToBytes(want, part)
	if err != nil {
		t.Fatal(err)
	}
	put := func(gen uint8) {
		id := tok.SegmentID(1, gen)
		srv.Put(id, "Message-ID: "+id+"\r\n\r\n"+string(body))
	}
	srv.Remove(tok.SegmentID(1, 0))
	put(2)

	s := New(tok, c)
	if _, gen, err := s.Get(Segment, 1); err != nil || gen != 2 {
		t.Fatalf("setup: Get returned generation %d, %v; want generation 2", gen, err)
	}

	// Now the upper generations are gone and generation 0 answers again —
	// what a second backend with different retention looks like.
	for gen := uint8(2); gen <= MaxGen; gen++ {
		srv.Remove(tok.SegmentID(1, gen))
	}
	put(0)

	if _, _, err := s.Get(Segment, 1); IsMissing(err) {
		t.Fatalf("a search that began at generation 2 reported a loss: %v", err)
	}
	got, gen, err := s.Get(Segment, 1)
	if err != nil {
		t.Fatalf("segment 1 is back in generation 0, but Get failed: %v", err)
	}
	if gen != 0 {
		t.Errorf("found in generation %d, want 0", gen)
	}
	if !bytes.Equal(got, want) {
		t.Error("segment 1 came back with different bytes")
	}
}

// Spec §8.1: fetch and the export build a *zipaes.Reader the same way a
// player does but never call FillMissing, so a segment missing in every
// generation must fail the read. This drives that through a real
// nntptest server and a real Reader, not just Source.Get in isolation —
// the separation the plan needs proven is between fetch/export and
// streaming, and both sides of it live one layer above Source.
func TestReaderFailsOnALostSegmentWithoutFillMissing(t *testing.T) {
	srv, tok, _ := serve(t, 300_000)
	replyAll(430)(srv, tok) // segment 1 gone in every generation: a real loss

	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	src := New(tok, c)

	l, err := zipaes.NewLayout(tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
	if err != nil {
		t.Fatal(err)
	}
	r := zipaes.NewReader(l, tok.BlockLen(), src.SegmentFunc())
	if _, err := io.ReadAll(r.SectionReader()); err == nil {
		t.Fatal("read succeeded despite a segment missing in every generation")
	}
}

// Spec §8.1: the counterpart of TestReaderFailsOnALostSegmentWithoutFillMissing
// — switching FillMissing on over the same real loss delivers the lost
// segment as plaintext zeros and leaves the rest of the stream untouched.
func TestReaderFillsALostSegmentWithZerosWhenFillMissingIsOn(t *testing.T) {
	srv, tok, data := serve(t, 300_000)
	replyAll(430)(srv, tok)

	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	src := New(tok, c)

	l, err := zipaes.NewLayout(tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
	if err != nil {
		t.Fatal(err)
	}
	r := zipaes.NewReader(l, tok.BlockLen(), src.SegmentFunc())
	r.FillMissing(IsMissing, 4)

	got, err := io.ReadAll(r.SectionReader())
	if err != nil {
		t.Fatalf("read failed despite FillMissing: %v", err)
	}

	const lostSeg = 1
	bl := int64(tok.BlockLen())
	zipSize := zipaes.ZipSize(int64(len(data)))
	segStart := int64(lostSeg) * bl
	segEnd := min(segStart+bl, zipSize)
	from := max(int64(0), segStart-zipaes.DataStart)
	to := min(int64(len(data)), segEnd-zipaes.DataStart)

	want := append([]byte(nil), data...)
	for i := from; i < to; i++ {
		want[i] = 0
	}
	if !bytes.Equal(got, want) {
		t.Error("the lost segment's bytes are not all zero, or the rest of the stream was altered")
	}
	if r.Filled == 0 {
		t.Error("Filled did not increase")
	}
}

func TestIsTransport(t *testing.T) {
	if !isTransport(io.EOF) || !isTransport(io.ErrUnexpectedEOF) {
		t.Error("EOF not seen as a transport failure")
	}
	if !isTransport(fmt.Errorf("STAT: %w", &nntp.ProtocolError{})) {
		t.Error("a garbled status line not seen as a transport failure")
	}
	if isTransport(&nntp.Error{Op: "STAT", Code: 503, Line: "busy"}) {
		t.Error("a server fault seen as a transport failure")
	}
	if isTransport(errors.New("430 no such article")) {
		t.Error("an NNTP answer seen as a transport failure")
	}
}

// A search that started at a remembered generation and came up empty has not
// seen the generations below it. Falling back to 0 on the next access costs a
// read error in between — and while streaming that error is no ErrMissing, so
// it is not filled: the response breaks off over a segment that is there.
// The fallback therefore belongs in the same pass.
func TestAPartialSearchFallsBackToGenerationZeroAtOnce(t *testing.T) {
	srv, tok, _ := serve(t, 300_000)
	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	want, part, _, err := New(tok, c).GetPart(Segment, 1)
	if err != nil {
		t.Fatal(err)
	}
	body, err := yenc.EncodeToBytes(want, part)
	if err != nil {
		t.Fatal(err)
	}
	put := func(gen uint8) {
		id := tok.SegmentID(1, gen)
		srv.Put(id, "Message-ID: "+id+"\r\n\r\n"+string(body))
	}
	srv.Remove(tok.SegmentID(1, 0))
	put(2)

	s := New(tok, c)
	if _, gen, err := s.Get(Segment, 1); err != nil || gen != 2 {
		t.Fatalf("setup: Get returned generation %d, %v; want generation 2", gen, err)
	}

	// The upper generations vanish, generation 0 answers again.
	for gen := uint8(2); gen <= MaxGen; gen++ {
		srv.Remove(tok.SegmentID(1, gen))
	}
	put(0)

	got, gen, err := s.Get(Segment, 1)
	if err != nil {
		t.Fatalf("the first access after the move failed instead of falling back to 0: %v", err)
	}
	if gen != 0 {
		t.Errorf("found in generation %d, want 0", gen)
	}
	if !bytes.Equal(got, want) {
		t.Error("segment 1 came back with different bytes")
	}
}

// Locate carries health.Check's verdict: a "not found" from a search that
// never looked below the remembered generation would report a segment as
// lost that is sitting in generation 0 — and repost would post it again for
// nothing. So Locate must catch up in the same pass too.
func TestLocateFallsBackToGenerationZeroAtOnce(t *testing.T) {
	srv, tok, _ := serve(t, 300_000)
	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	want, part, _, err := New(tok, c).GetPart(Segment, 1)
	if err != nil {
		t.Fatal(err)
	}
	body, err := yenc.EncodeToBytes(want, part)
	if err != nil {
		t.Fatal(err)
	}
	put := func(gen uint8) {
		id := tok.SegmentID(1, gen)
		srv.Put(id, "Message-ID: "+id+"\r\n\r\n"+string(body))
	}
	srv.Remove(tok.SegmentID(1, 0))
	put(2)

	s := New(tok, c)
	if gen, ok, err := s.Locate(Segment, 1); err != nil || !ok || gen != 2 {
		t.Fatalf("setup: Locate = %d/%v/%v; want generation 2", gen, ok, err)
	}

	for gen := uint8(2); gen <= MaxGen; gen++ {
		srv.Remove(tok.SegmentID(1, gen))
	}
	put(0)

	gen, ok, err := s.Locate(Segment, 1)
	if err != nil {
		t.Fatalf("Locate failed: %v", err)
	}
	if !ok {
		t.Fatal("Locate reported the segment as gone although generation 0 has it")
	}
	if gen != 0 {
		t.Errorf("found in generation %d, want 0", gen)
	}
}

// STAT answers from the index and says 223 for articles whose body is gone;
// HEAD does not (Spec §7.7).
func TestLocateDoesNotTrustAGhost(t *testing.T) {
	s := newTestSource(t, func(srv *nntptest.Server, tok token.Token) {
		for gen := uint8(0); gen <= MaxGen; gen++ {
			srv.Remove(tok.SegmentID(1, gen))
		}
		srv.Ghost(tok.SegmentID(1, 0))
		srv.Add(tok.SegmentID(1, 1))
	})
	gen, found, err := s.Locate(Segment, 1)
	if err != nil || !found || gen != 1 {
		t.Fatalf("got (%d, %v, %v), want (1, true, nil)", gen, found, err)
	}

	only := newTestSource(t, func(srv *nntptest.Server, tok token.Token) {
		for gen := uint8(0); gen <= MaxGen; gen++ {
			srv.Remove(tok.SegmentID(1, gen))
		}
		srv.Ghost(tok.SegmentID(1, 0))
	})
	if _, found, err := only.Locate(Segment, 1); err != nil || found {
		t.Fatalf("ghost only: found=%v err=%v, want not found", found, err)
	}
}

// Locate stops at the lowest generation HEAD knows; a repost needs the
// highest, or it posts under an ID the server already holds (Spec §6).
func TestHighestFindsTheTopGenerationHeadKnows(t *testing.T) {
	srv, tok, _ := serve(t, 300_000)
	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	srv.Add(tok.SegmentID(1, 1), tok.SegmentID(1, 3))

	s := New(tok, c)
	if gen, ok, err := s.Highest(Segment, 1); err != nil || !ok || gen != 3 {
		t.Errorf("Highest = %d/%v/%v; want generation 3", gen, ok, err)
	}
	srv.Remove(tok.SegmentID(2, 0))
	if gen, ok, err := s.Highest(Segment, 2); err != nil || ok {
		t.Errorf("Highest = %d/%v/%v; want nothing found", gen, ok, err)
	}
	srv.FailAll(true)
	if _, _, err := s.Highest(Segment, 1); err == nil {
		t.Error("a server fault came back as an answer")
	}
}

// GetGen asks for one generation and nothing else: a check that counts the
// copies of a segment must not have the generation search find a copy for
// it somewhere else (Spec §13.7).
func TestGetGenFetchesExactlyOneGeneration(t *testing.T) {
	srv, tok, _ := serve(t, 300_000)
	art, ok := srv.Article(tok.SegmentID(1, 0))
	if !ok {
		t.Fatal("segment 1 was not uploaded")
	}
	srv.Put(tok.SegmentID(1, 2), art)
	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s := New(tok, c)

	want, _, err := s.Get(Segment, 1)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetGen(Segment, 1, 2)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("GetGen gen 2 = %d bytes, %v; want the %d bytes of the copy", len(got), err, len(want))
	}
	before := len(srv.Fetched())
	if _, err := s.GetGen(Segment, 1, 1); !IsMissing(err) {
		t.Errorf("GetGen gen 1 = %v; want ErrMissing", err)
	}
	if n := len(srv.Fetched()) - before; n != 1 {
		t.Errorf("GetGen sent %d ARTICLE requests; want exactly 1", n)
	}

	srv.Put(tok.SegmentID(1, 3), "Message-ID: x\r\n\r\nnot yenc data\r\n")
	if _, err := s.GetGen(Segment, 1, 3); !IsMissing(err) {
		t.Errorf("an undecodable copy = %v; want ErrMissing", err)
	}
	srv.FailAll(true)
	if _, err := s.GetGen(Segment, 1, 0); err == nil || IsMissing(err) {
		t.Errorf("a server fault = %v; want a plain error", err)
	}
}
