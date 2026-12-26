// Package upload wires the building blocks into a single run: source file →
// ZIP/AES (version 1) or folder → 7z (version 2) → segments → yEnc → NNTP,
// with PAR2 alongside.
//
// The source is read exactly once. What comes out of it flows straight
// through; nothing touches disk.
package upload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/yenc"
	"github.com/us3tech/us3/internal/shared/zipaes"
)

// Articles is everything the uploader needs from a connection. *nntp.Conn
// satisfies it; a fake stands in for it in tests.
type Articles interface {
	Post(article string) (serverID string, err error)
	Close() error
}

// Poster opens a connection that accepts articles. Each worker gets its own.
type Poster func() (Articles, error)

type Options struct {
	Token   token.Token
	Group   string
	From    string
	Workers int
	Poster  Poster

	// Retries is the number of extra attempts per article when posting fails.
	// 0 means the default (4); set -1 for "exactly one attempt". Each retry
	// reconnects — a failed POST has usually already left the connection
	// unusable.
	Retries int

	// RetryPause is the wait before the first retry; it doubles with every
	// further one. 0 means the default (2s).
	RetryPause time.Duration

	// Progress is called after every article sent.
	Progress func(done, total int, phase string)

	// OnlySegments limits the run to the named segments and posts them under
	// the given generation (index → gen). If the map is nil, the whole stream
	// goes out.
	//
	// The point: as long as the source file still exists, a lost segment
	// doesn't need reconstructing from PAR2 — the ZIP stream is bit-identical
	// from source and token alone. One pass is enough; only what's missing
	// gets posted.
	OnlySegments map[int]uint8

	// OnlyPAR2 limits the PAR2 part the same way. If it's nil while
	// OnlySegments is set, PAR2 isn't computed at all.
	OnlyPAR2 map[int]uint8

	// PAR2Budget caps the memory the recovery blocks may take. 0 means no
	// cap: the whole set is accumulated in one pass, as it always was.
	//
	// A set larger than the budget is computed in several passes over the
	// source, each holding only its own slice of blocks
	// (docs/daemon-analysis.md §9). Spilling the blocks to disk instead was
	// measured and dropped: every data block touches every recovery block,
	// which would be terabytes of I/O.
	PAR2Budget int64

	// Reopen yields the source again from the beginning. Required as soon
	// as PAR2Budget forces more than one pass — the stream is reproducible
	// byte for byte from source and token (Spec §6, §13.5), so every pass
	// sees the same data blocks. Version 2 ignores it: a further pass opens
	// the files again through Tree.Open.
	Reopen func() (io.ReadCloser, error)

	// OnPosted reports every article that reached the server — by kind and
	// index, not just as a counter. The state store rebuilds its progress
	// from this, so the callback fires only after the POST, and exactly once
	// per article. An article the server rejects as a duplicate still counts
	// as arrived: it's already there.
	//
	// Called concurrently from multiple workers; the receiver must lock
	// itself.
	//
	// A directory segment of version 2 goes out twice (Spec §13.7); each
	// copy is reported with its own generation.
	OnPosted func(kind source.Kind, index int, gen uint8)

	// Tree is the folder of a version 2 upload; Run's src must then be nil.
	// A version 1 upload takes src and leaves Tree nil.
	Tree *sevenz.Tree
}

// selective reports whether only part of the upload is being renewed.
func (o Options) selective() bool { return o.OnlySegments != nil || o.OnlyPAR2 != nil }

type Result struct {
	Segments  int // indices, not articles
	DirCopies int // second copies of directory segments (Spec §13.7)
	PAR2Parts int
	Bytes     int64 // actual article bytes sent
	Duration  time.Duration
}

// Run transfers src as a complete US3 upload. A cancelled ctx ends the run
// once the article in flight is done — aborting mid-POST would leave half an
// article sitting in Usenet.
func Run(ctx context.Context, src io.Reader, o Options) (Result, error) {
	start := time.Now()
	var res Result

	tok := o.Token
	blockLen := tok.BlockLen()
	if o.Workers < 1 {
		o.Workers = 1
	}
	if o.Retries == 0 {
		o.Retries = 4
	} else if o.Retries < 0 {
		o.Retries = 0
	}
	if o.RetryPause == 0 {
		o.RetryPause = 2 * time.Second
	}
	if o.Group == "" || o.From == "" {
		return res, errors.New(i18n.T("group and sender are required"))
	}
	if err := checkSource(src, o); err != nil {
		return res, err
	}
	var layout *sevenz.Layout
	var dirs map[int]bool
	if tok.Version == 2 {
		var err error
		if layout, err = v2Layout(tok, o.Tree); err != nil {
			return res, err
		}
		dirs = dirSegments(tok, layout)
	}

	nSeg := int(tok.NSeg())
	name := ArticleName(tok)

	// PAR2 runs alongside the upload, fed by the same byte stream.
	var p2 *par2.Encoder
	var p2async *asyncWriter
	var geo par2.Geometry
	var perPass int
	needPAR2 := tok.Recovery > 0 && (!o.selective() || len(o.OnlyPAR2) > 0)
	if needPAR2 {
		var err error
		geo, err = par2.NewGeometry(tok.StreamSize(), blockLen, int(tok.Recovery), par2.DefaultTargetBlocks)
		if err != nil {
			return res, fmt.Errorf("%s: %w", i18n.T("PAR2 geometry"), err)
		}
		if perPass, err = blocksPerPass(geo, o); err != nil {
			return res, err
		}
		// The first pass rides along with the upload; any further one only
		// recomputes its own slice from a fresh read of the source.
		if p2, err = par2.NewEncoderRange(geo, ArticleName(tok),
			par2.Range{From: 0, To: min(perPass, geo.ParityBlocks)}); err != nil {
			return res, fmt.Errorf("%s: %w", i18n.T("PAR2 encoder"), err)
		}
		p2async = newAsyncWriter(p2, 8)
		// The asyncWriter's goroutine holds the encoder, and its recovery
		// blocks are the dominant memory cost: recovery% of the file size,
		// several gigabytes for a 4K film (docs/daemon-analysis.md §1). If Run
		// ends early — read error, ZIP error, pool error, or cancellation —
		// without this defer the goroutine would sit in `chan receive` until
		// the process exits. A daemon leaked gigabytes this way on every
		// aborted job. close is idempotent, so the regular path may call it
		// too.
		defer p2async.close()
	}

	// Workers for the data segments.
	expect := nSeg
	if o.OnlySegments != nil {
		expect = len(o.OnlySegments)
	}
	copies := 0
	for i := range dirs {
		if g, want := o.OnlySegments[i]; o.OnlySegments == nil || (want && g == 0) {
			copies++
		}
	}
	pool, err := newPool(ctx, o, name, expect+copies, i18n.T("data"))
	if err != nil {
		return res, err
	}

	// The stream, ZIP or 7z, flows into the segmenter and, if wanted, into
	// the PAR2 encoder at the same time.
	seg := &segmenter{size: blockLen, emit: func(i int, b []byte) error {
		gen := uint8(0)
		if o.OnlySegments != nil {
			g, want := o.OnlySegments[i]
			if !want {
				return nil
			}
			gen = g
		}
		j := job{id: tok.SegmentID(uint64(i), gen), index: i, data: b,
			kind: source.Segment, gen: gen, articleNo: i,
			total: nSeg, begin: int64(i)*int64(blockLen) + 1, stream: tok.StreamSize()}
		if err := pool.submit(j); err != nil {
			return err
		}
		// The copy differs only in its message ID; both workers merely read b.
		if dirs[i] && gen == 0 {
			j.id, j.gen = tok.SegmentID(uint64(i), 1), 1
			return pool.submit(j)
		}
		return nil
	}}
	var sink io.Writer = seg
	if p2async != nil {
		sink = io.MultiWriter(seg, p2async)
	}

	if err := writeStream(ctx, sink, src, o, layout); err != nil {
		// Not every error arriving here comes from the source: submit
		// returns ctx.Err() or a worker's own error, and that propagates up
		// through seg.Write and the stream writer to here. Ask the pool for
		// its reason first — otherwise the message sends the operator to
		// check the disk while the network was the actual problem.
		//
		// Asked before abort, and that order is the point: abort waits for
		// the workers, a worker still in flight fails on its way out, and
		// fail keeps the first error it is given. Reversed, a dying source
		// would be reported as a network fault.
		reason := pool.reason()
		pool.abort()
		if reason != nil {
			return res, reason
		}
		return res, err
	}
	if err := ctx.Err(); err != nil {
		pool.abort()
		return res, err
	}
	if err := seg.flush(); err != nil {
		pool.abort()
		return res, err
	}
	if err := pool.wait(); err != nil {
		return res, fmt.Errorf("%s: %w", i18n.T("data segments"), err)
	}
	res.Segments = expect
	res.DirCopies = copies
	res.Bytes += pool.bytes

	if err := ctx.Err(); err != nil {
		return res, err
	}

	// Only once the stream is through are the recovery blocks final.
	if needPAR2 && p2async != nil {
		if err := p2async.close(); err != nil {
			return res, fmt.Errorf("%s: %w", i18n.T("PAR2 computation"), err)
		}
		if err := p2.Close(); err != nil {
			return res, fmt.Errorf("%s: %w", i18n.T("close PAR2"), err)
		}
		stream, err := p2.Stream()
		if err != nil {
			return res, fmt.Errorf("%s: %w", i18n.T("PAR2 stream"), err)
		}
		// Everything past the first slice needs its own pass over the
		// source. The partial streams concatenate into exactly the stream a
		// single pass would have produced (par2.NewEncoderRange).
		for from := perPass; from < geo.ParityBlocks; from += perPass {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			part, err := recoveryPass(ctx, o, geo,
				par2.Range{From: from, To: min(from+perPass, geo.ParityBlocks)}, layout)
			if err != nil {
				return res, err
			}
			stream = append(stream, part...)
		}
		// The stream is split into index and volume files before it goes
		// out. Classic clients don't recognize a PAR2 set as a single
		// .par2 file — they expect the recovery packets in volXX+YY files
		// (Spec §8.7). Message IDs keep numbering forward across the split.
		files, err := par2.SplitOrdered(stream, name)
		if err != nil {
			return res, fmt.Errorf("%s: %w", i18n.T("split PAR2"), err)
		}
		nPar := 0
		for _, f := range files {
			nPar += (len(f.Data) + blockLen - 1) / blockLen
		}
		expectPar := nPar
		if o.OnlyPAR2 != nil {
			expectPar = len(o.OnlyPAR2)
		}

		p2pool, err := newPool(ctx, o, name+".par2", expectPar, "PAR2")
		if err != nil {
			return res, err
		}
		j := 0
		for _, f := range files {
			parts := (len(f.Data) + blockLen - 1) / blockLen
			for k := 0; k < parts; k++ {
				gen := uint8(0)
				if o.OnlyPAR2 != nil {
					g, want := o.OnlyPAR2[j]
					if !want {
						j++
						continue
					}
					gen = g
				}
				chunk := f.Data[k*blockLen : min((k+1)*blockLen, len(f.Data))]
				if err := p2pool.submit(job{id: tok.PAR2ID(uint64(j), gen), name: f.Name,
					index: k, total: parts, data: chunk,
					kind: source.PAR2, gen: gen, articleNo: j,
					begin: int64(k)*int64(blockLen) + 1, stream: int64(len(f.Data))}); err != nil {
					p2pool.abort()
					return res, err
				}
				j++
			}
		}
		if err := p2pool.wait(); err != nil {
			return res, fmt.Errorf("%s: %w", i18n.T("PAR2 segments"), err)
		}
		res.PAR2Parts = expectPar
		res.Bytes += p2pool.bytes
	}

	res.Duration = time.Since(start)
	return res, nil
}

// checkSource refuses a run whose source does not match the token's version
// before anything is posted.
func checkSource(src io.Reader, o Options) error {
	if o.Token.Version == 2 {
		if src != nil || o.Tree == nil {
			return errors.New(i18n.T("a version 2 upload takes a folder and no source stream"))
		}
		return nil
	}
	if src == nil || o.Tree != nil {
		return errors.New(i18n.T("a version 1 upload takes a source stream and no folder"))
	}
	return nil
}

// v2Layout lays the folder out and holds it against the size the token
// carries: the token may already be handed out, and a folder that changed
// since would post a stream nobody can find the end of.
func v2Layout(t token.Token, tree *sevenz.Tree) (*sevenz.Layout, error) {
	if t.Version != 2 || tree == nil {
		return nil, errors.New(i18n.T("only a version 2 upload of a folder has directory segments"))
	}
	l, err := sevenz.NewLayout(tree.Entries, sevenz.KeysOf(t))
	if err != nil {
		return nil, err
	}
	if l.StreamSize() != t.StreamSize() {
		return nil, otherStream(tree, l.StreamSize(), t)
	}
	return l, nil
}

// SameStream holds a fresh scan against the stream the token names: only
// the unchanged source yields byte-identical segments (Spec §6, §13.5).
// Every repost asks it before posting; the size is all a token can say.
func SameStream(t token.Token, tree *sevenz.Tree) error {
	size, err := sevenz.StreamSize(tree.Entries)
	if err != nil {
		return err
	}
	if size != t.StreamSize() {
		return otherStream(tree, size, t)
	}
	return nil
}

func otherStream(tree *sevenz.Tree, size int64, t token.Token) error {
	return errors.New(i18n.Tf("The source %s now makes a stream of %d bytes, but the token names %d; it is no longer the same source.",
		tree.Root, size, t.StreamSize()))
}

// DirSegments names the indices a full version 2 run posts twice: segment 0
// and every segment from the header on (Spec §13.7). On a small folder they
// may overlap or cover the whole stream.
func DirSegments(t token.Token, tree *sevenz.Tree) (map[int]bool, error) {
	l, err := v2Layout(t, tree)
	if err != nil {
		return nil, err
	}
	return dirSegments(t, l), nil
}

func dirSegments(t token.Token, l *sevenz.Layout) map[int]bool {
	dirs := map[int]bool{0: true}
	for i := l.DirFrom(t.BlockLen()); i < int(t.NSeg()); i++ {
		dirs[i] = true
	}
	return dirs
}

// writeStream produces the posted stream into sink: the ZIP from src for
// version 1, the 7z stream from the folder for version 2 (l is its layout).
// Every PAR2 pass calls it again; the output is the same byte for byte.
func writeStream(ctx context.Context, sink io.Writer, src io.Reader, o Options, l *sevenz.Layout) error {
	tok := o.Token
	if tok.Version == 2 {
		if err := sevenz.Write(sink, l, o.Tree.Open); err != nil {
			return fmt.Errorf("%s: %w", i18n.T("read source"), err)
		}
		return nil
	}
	zw, err := zipaes.NewWriter(sink, tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("ZIP writer"), err)
	}
	if _, err := io.CopyBuffer(zw, src, make([]byte, 1<<20)); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("read source"), err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("close ZIP stream"), err)
	}
	return nil
}

// ArticleName is a shorthand for token.Token.ArticleName.
func ArticleName(t token.Token) string { return t.ArticleName() }

// ------------------------------------------------------------------ segments

// segmenter cuts the passing stream into fixed-size pieces.
type segmenter struct {
	size int
	buf  []byte
	idx  int
	emit func(i int, b []byte) error
}

func (s *segmenter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if s.buf == nil {
			s.buf = make([]byte, 0, s.size)
		}
		take := min(s.size-len(s.buf), len(p))
		s.buf = append(s.buf, p[:take]...)
		p = p[take:]
		if len(s.buf) == s.size {
			if err := s.emit(s.idx, s.buf); err != nil {
				return 0, err
			}
			s.idx++
			s.buf = nil // the worker now owns the buffer
		}
	}
	return n, nil
}

// flush emits the final, shorter segment.
func (s *segmenter) flush() error {
	if len(s.buf) == 0 {
		return nil
	}
	err := s.emit(s.idx, s.buf)
	s.idx++
	s.buf = nil
	return err
}

// ------------------------------------------------------------- worker pool

type job struct {
	id        string
	name      string // yEnc file name; empty = the pool's own
	index     int
	articleNo int // running article number for OnPosted; equals index for segments
	total     int
	data      []byte
	begin     int64 // 1-based position in the whole stream, as yEnc requires
	stream    int64 // total length of the stream this part belongs to

	kind source.Kind // Segment or PAR2 — what the callback reports
	gen  uint8       // generation this is posted under (Spec §6)
}

type pool struct {
	jobs chan job
	wg   sync.WaitGroup

	// closeJobs because both the success and the failure path want to close
	// the channel — closing it twice would panic.
	closeJobs sync.Once

	// quit closes as soon as one worker gives up. Without it, submit could
	// block forever on a channel nobody drains anymore.
	quit chan struct{}
	once sync.Once

	mu    sync.Mutex
	err   error
	done  int
	bytes int64

	o     Options
	name  string
	phase string
	ctx   context.Context
}

func newPool(ctx context.Context, o Options, name string, total int, phase string) (*pool, error) {
	p := &pool{jobs: make(chan job, o.Workers*2), quit: make(chan struct{}),
		o: o, name: name, phase: phase, ctx: ctx}
	for i := 0; i < o.Workers; i++ {
		c, err := o.Poster()
		if err != nil {
			p.abort()
			return nil, fmt.Errorf("%s: %w", i18n.Tf("connection %d", i+1), err)
		}
		p.wg.Add(1)
		// From here on c belongs to the worker: its defer returns it, even if
		// a later round of this loop fails. The pool keeps no list of its
		// own connections — if it did, stop would close them a second time,
		// and a future connection pool would get the same line back twice.
		go p.work(c, total)
	}
	return p, nil
}

func (p *pool) work(c Articles, total int) {
	defer p.wg.Done()
	defer func() {
		if c != nil {
			c.Close()
		}
	}()
	for j := range p.jobs {
		if err := p.ctx.Err(); err != nil {
			p.fail(err)
			return
		}
		// begin/end place the part within the whole stream. A downloader
		// writes it exactly there — if begin were 1 everywhere, every part
		// would land on top of the others at offset 0.
		name := j.name
		if name == "" {
			name = p.name
		}
		body, err := yenc.EncodeToBytes(j.data, yenc.Part{
			Name: name, Number: j.index + 1, Total: j.total,
			TotalSize: j.stream,
			Begin:     j.begin, End: j.begin + int64(len(j.data)) - 1,
		})
		if err != nil {
			p.fail(fmt.Errorf("%s: %w", i18n.Tf("yEnc for segment %d", j.index), err))
			return
		}
		// Built once here rather than inside post's retry loop: every
		// attempt sends it unchanged.
		article := fmt.Sprintf("From: %s\r\nNewsgroups: %s\r\nSubject: %s\r\n"+
			"Message-ID: %s\r\nDate: %s\r\n\r\n%s",
			p.o.From, p.o.Group, subjectFor(name, j.index+1, j.total),
			j.id, time.Now().UTC().Format(time.RFC1123Z), body)

		if err := p.post(&c, article, j); err != nil {
			p.fail(err)
			return
		}
		if p.o.OnPosted != nil {
			p.o.OnPosted(j.kind, j.articleNo, j.gen)
		}
		p.mu.Lock()
		p.done++
		p.bytes += int64(len(article))
		done := p.done
		p.mu.Unlock()
		if p.o.Progress != nil {
			p.o.Progress(done, total, p.phase)
		}
	}
}

// post sends an article and retries on failure. The connection is passed
// through a pointer because it gets replaced along the way: a failed POST
// leaves the connection in an uncertain state.
func (p *pool) post(c *Articles, article string, j job) error {
	var lastErr error
	pause := p.o.RetryPause
	for attempt := 0; attempt <= p.o.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(pause):
			case <-p.ctx.Done():
				return p.ctx.Err()
			}
			pause *= 2
		}
		if *c == nil {
			conn, err := p.o.Poster()
			if err != nil {
				lastErr = fmt.Errorf("%s: %w", i18n.T("reconnect"), err)
				continue
			}
			*c = conn
		}

		serverID, err := (*c).Post(article)
		switch {
		case err == nil:
			// If the ID the server names differs, the segment is
			// unfindable for a reader (Spec §5). Retrying won't help: the
			// same generation would yield the same ID. Reassigning under
			// gen+1 is, per Spec §5, up to the calling layer — which
			// generation is free lives in the inventory (Spec §6), not in
			// this run. Here it's only reported.
			if serverID != "" && serverID != j.id {
				return errors.New(i18n.Tf("segment %d: server assigned %s instead of %s",
					j.index, serverID, j.id))
			}
			return nil
		case nntp.IsDuplicate(err):
			// The article is already there — the normal case when resuming
			// after a crash (docs/daemon-analysis.md §2). Nothing to do.
			return nil
		}

		lastErr = err
		(*c).Close()
		*c = nil
	}
	// A cancel in the last attempt is no failed attempt: the backoff above
	// returns it as it is, and so does this.
	if err := p.ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("%s: %w", i18n.Tf("segment %d (%s) after %d attempts",
		j.index, j.id, p.o.Retries+1), lastErr)
}

func subjectFor(name string, n, total int) string {
	return fmt.Sprintf("%s yEnc (%d/%d)", name, n, total)
}

// submit hands a job to the workers. A select instead of a blocking send:
// if submit checked p.err first and then sent on p.jobs, every worker could
// give up in the gap between the two — with a full channel buffer, the send
// would then block forever.
func (p *pool) submit(j job) error {
	select {
	case p.jobs <- j:
		return nil
	case <-p.quit:
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.err
	case <-p.ctx.Done():
		return p.ctx.Err()
	}
}

func (p *pool) fail(err error) {
	p.mu.Lock()
	if p.err == nil {
		p.err = err
	}
	p.mu.Unlock()
	p.once.Do(func() { close(p.quit) })
}

// stop ends the workers and cleans up, whether after success or failure.
// Closing the job channel is the only thing that gets a worker out of
// `range p.jobs` — without it, it and its connection would be stranded.
func (p *pool) stop() {
	p.closeJobs.Do(func() { close(p.jobs) })
	p.wg.Wait()
}

// reason names why the pool has stopped accepting work: cancellation, or a
// worker's own error. Nil as long as the pool is healthy — only then does a
// write error actually come from the source.
func (p *pool) reason() error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

func (p *pool) wait() error {
	p.stop()
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

// abort is stop on the failure path — its own name makes it visible at the
// call site that something went wrong here.
func (p *pool) abort() { p.stop() }

// ----------------------------------------------------------- asynchronous PAR2

// asyncWriter decouples a slow consumer from the write path, so the PAR2
// computation doesn't slow the upload down.
type asyncWriter struct {
	ch   chan []byte
	done chan error

	// once, because close is called both on the regular path and from Run's
	// defer — closing a channel twice would panic.
	once sync.Once
	err  error
}

func newAsyncWriter(w io.Writer, depth int) *asyncWriter {
	a := &asyncWriter{ch: make(chan []byte, depth), done: make(chan error, 1)}
	go func() {
		for b := range a.ch {
			if _, err := w.Write(b); err != nil {
				a.done <- err
				// Drain the rest so the producer doesn't block.
				for range a.ch {
				}
				return
			}
		}
		a.done <- nil
	}()
	return a
}

func (a *asyncWriter) Write(p []byte) (int, error) {
	b := make([]byte, len(p))
	copy(b, p)
	a.ch <- b
	return len(p), nil
}

func (a *asyncWriter) close() error {
	a.once.Do(func() {
		close(a.ch)
		a.err = <-a.done
	})
	return a.err
}

// ------------------------------------------------------------- PAR2 in passes

// blocksPerPass decides how many recovery blocks one pass may hold. Without
// a budget that is the whole set, which is what every run did before.
//
// The memory a set needs is Recovery% × ZipSize and nothing else — the
// block geometry doesn't change it, so a smaller block length is no way
// out. What remains is to cut the set and read the source again for each
// slice.
func blocksPerPass(geo par2.Geometry, o Options) (int, error) {
	if o.PAR2Budget <= 0 || int64(geo.ParityBlocks)*int64(geo.Par2BlockLen) <= o.PAR2Budget {
		return geo.ParityBlocks, nil
	}
	n := int(o.PAR2Budget / int64(geo.Par2BlockLen))
	if n < 1 {
		// Not even a single block fits. Refusing beats posting a set whose
		// later blocks were never computed.
		return 0, errors.New(i18n.Tf(
			"PAR2 needs %.1f MB for one recovery block, the budget is %.1f MB",
			float64(geo.Par2BlockLen)/1e6, float64(o.PAR2Budget)/1e6))
	}
	if o.Reopen == nil && o.Token.Version != 2 {
		return 0, errors.New(i18n.Tf(
			"PAR2 needs %.1f GB, the budget is %.1f GB — that takes several passes "+
				"over the source, and this run cannot reopen it",
			float64(int64(geo.ParityBlocks)*int64(geo.Par2BlockLen))/1e9,
			float64(o.PAR2Budget)/1e9))
	}
	return n, nil
}

// recoveryPass reads the source once more, reproduces the stream from it and
// accumulates only the blocks of rng. Nothing is posted here and nothing is
// segmented: the articles went out in the first pass.
func recoveryPass(ctx context.Context, o Options, geo par2.Geometry,
	rng par2.Range, l *sevenz.Layout) ([]byte, error) {

	enc, err := par2.NewEncoderRange(geo, ArticleName(o.Token), rng)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("PAR2 encoder"), err)
	}
	var src io.Reader
	if o.Token.Version == 2 {
		tree := *o.Tree
		open := tree.Open
		tree.Open = func(p string) (io.ReadCloser, error) {
			f, err := open(p)
			if err != nil {
				return nil, err
			}
			return ctxReadCloser{&ctxReader{ctx: ctx, r: f}, f}, nil
		}
		o.Tree = &tree
	} else {
		f, err := o.Reopen()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", i18n.T("reopen source"), err)
		}
		defer f.Close()
		src = &ctxReader{ctx: ctx, r: f}
	}
	if err := writeStream(ctx, enc, src, o, l); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("close PAR2"), err)
	}
	return enc.Stream()
}

// ctxReader ends a pass on cancellation. A recovery pass has no pool whose
// context would stop it, so the check sits in the read itself.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

type ctxReadCloser struct {
	io.Reader
	io.Closer
}

// ---------------------------------------------------------- posting by hand

// PostSegments sends segments whose content the caller already holds,
// each under the generation the map names.
//
// Run cannot serve this case: it builds the stream from the source, and the
// point here is that there is no source any more — the data came back out
// of the PAR2 set (internal/pumpwerk/rescue). Only what data names goes out;
// nothing is computed and no PAR2 is touched.
func PostSegments(ctx context.Context, o Options, data map[int][]byte,
	gens map[int]uint8) (Result, error) {

	var res Result
	if len(data) == 0 {
		return res, nil
	}
	if o.Group == "" || o.From == "" {
		return res, errors.New(i18n.T("group and sender are required"))
	}
	if o.Workers < 1 {
		o.Workers = 1
	}
	if o.Retries == 0 {
		o.Retries = 4
	} else if o.Retries < 0 {
		o.Retries = 0
	}
	if o.RetryPause == 0 {
		o.RetryPause = 2 * time.Second
	}

	tok := o.Token
	blockLen := tok.BlockLen()
	nSeg := int(tok.NSeg())
	name := ArticleName(tok)

	pool, err := newPool(ctx, o, name, len(data), i18n.T("data"))
	if err != nil {
		return res, err
	}

	// Sorted, so a run repeated after an abort sends in the same order and
	// the log reads the same way.
	idx := make([]int, 0, len(data))
	for i := range data {
		idx = append(idx, i)
	}
	sort.Ints(idx)

	for _, i := range idx {
		if i < 0 || i >= nSeg {
			pool.abort()
			return res, errors.New(i18n.Tf("segment %d lies outside the %d of the upload", i, nSeg))
		}
		gen := gens[i]
		if err := pool.submit(job{
			id: tok.SegmentID(uint64(i), gen), index: i, data: data[i],
			kind: source.Segment, gen: gen, articleNo: i, total: nSeg,
			begin: int64(i)*int64(blockLen) + 1, stream: tok.StreamSize(),
		}); err != nil {
			pool.abort()
			return res, err
		}
	}
	if err := pool.wait(); err != nil {
		return res, fmt.Errorf("%s: %w", i18n.T("data segments"), err)
	}
	res.Segments = len(data)
	res.Bytes = pool.bytes
	return res, nil
}
