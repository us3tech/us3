// Package health checks whether an upload is still complete in Usenet.
//
// Without this check, a loss only surfaces when someone fetches the file —
// and by then retention may already have expired, with nothing left to save.
package health

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
)

// DefaultSample is the share of found articles whose body Check fetches,
// and DefaultSampleMax caps it: HEAD can answer for an article whose body
// is gone (Spec §7.7).
const (
	DefaultSample    = 0.02
	DefaultSampleMax = 500
)

type Options struct {
	Token   token.Token
	Workers int
	Dial    func() (*nntp.Conn, error)
	// Progress counts HEADs and bodies together, and a version 2 directory
	// segment once when all its generations are probed. total grows with
	// each phase after the first, so done == total holds at the end of each.
	Progress func(done, total int)
	// Sample is the share of found articles whose body is fetched: 0 means
	// DefaultSample, 1 or more every body, a negative value none — the last
	// only for tests that need a server without bodies.
	Sample float64
	// SampleMax caps the sample below a Sample of 1; 0 means DefaultSampleMax.
	SampleMax int
	// NoEscalate skips the third phase: a loss the sample finds is reported
	// as Incomplete instead of fetching every remaining body. For scheduled
	// checks that would otherwise download a known, unrepaired loss's whole
	// upload on every round.
	NoEscalate bool
}

// Item is the finding for a single article.
type Item struct {
	Kind  source.Kind
	Index uint64
	Gen   uint8
	Found bool
}

type Report struct {
	Segments     int
	SegmentsLost []uint64
	PAR2Parts    int
	PAR2Lost     []uint64
	Repaired     []Item // found, but under a higher generation
	// DirThin are the version 2 directory segments readable in exactly one
	// generation (Spec §13.7). Gen is the generation the second copy goes
	// out under: one above the highest the server knows the segment under,
	// body or not, and never below dirFloor — source.MaxGen+1 when none is
	// left. A directory segment readable in no generation is in
	// SegmentsLost instead.
	DirThin []Item
	// dirs are the directory segments of a version 2 upload, so Repost can
	// keep a lost one above dirFloor too. dirsUnknown: the pointer could not
	// be read, so any segment may be one of them.
	dirs        map[uint64]bool
	dirsUnknown bool
	// SegmentsLostGen and PAR2LostGen hold, per lost article, the highest
	// generation HEAD knows it under although its body is gone. A lost
	// article no generation answers for has no entry.
	SegmentsLostGen map[uint64]uint8
	PAR2LostGen     map[uint64]uint8
	Duration        time.Duration

	// BodiesChecked counts the bodies requested, the missing ones included.
	// Escalated reports that the sample found a body missing, so a third
	// phase fetched every found article the sample had left out. With a
	// Sample of 1 or more nothing is left out, and it stays false.
	BodiesChecked int
	Escalated     bool
	// Incomplete reports that the sample found a body missing but the check
	// did not widen (Options.NoEscalate): the loss lists hold only what the
	// sample hit.
	Incomplete bool

	// Blocks that count toward a PAR2 repair.
	DataBlocks     int
	RecoveryBlocks int
	LostBlocks     int
	LostRecovery   int // lost PAR2 articles, not blocks
	// LostRecoveryBlocks are the recovery blocks the lost PAR2 articles take
	// with them (docs/pumpwerk-aftercare-design.md §6).
	LostRecoveryBlocks int
}

// Repairable reports whether the missing data blocks could be replaced with
// the recovery blocks still present — blocks against blocks, never articles.
func (r Report) Repairable() bool {
	return r.LostBlocks <= r.RecoveryBlocks-r.LostRecoveryBlocks
}

// dirFloor is the lowest generation a replacement for a directory segment
// may take: the first upload used 0 and 1, and a peer may still hold either
// although the server checked no longer knows it (Spec §6, §13.7).
const dirFloor = 2

// RepostPlan is what a repost of a report's losses posts, index → generation,
// in the shape upload.Options.OnlySegments and OnlyPAR2 take. Segments is
// never nil, since a nil OnlySegments posts the whole upload; PAR2 is nil
// when no PAR2 article goes out. Stuck are the lost articles already seen
// under source.MaxGen, with no generation left above them.
// Copies are the second copies of thin directory segments, which CopyThin
// posts from the surviving copy; nil when there are none. CopiesStuck are
// the thin ones with no generation left for a second copy, under the
// generation they were seen in.
type RepostPlan struct {
	Segments    map[int]uint8
	PAR2        map[int]uint8
	Copies      map[int]uint8
	Stuck       []Item
	CopiesStuck []Item
}

// Repost posts every lost article one generation above the highest one it
// was seen under, generation 1 if none (Spec §6): an ID the server already
// holds would be rejected as a duplicate, and the loss would stay. A
// version 2 directory segment never goes below dirFloor; while the
// directory's extent is unknown, no lost segment of the upload does.
func (r Report) Repost() RepostPlan {
	p := RepostPlan{Segments: map[int]uint8{}}
	plan := func(k source.Kind, lost []uint64, seen map[uint64]uint8, into map[int]uint8, dirs map[uint64]bool) {
		for _, i := range lost {
			g, ok := seen[i]
			switch {
			case ok && g >= source.MaxGen:
				p.Stuck = append(p.Stuck, Item{Kind: k, Index: i, Gen: g})
			case dirs[i] || k == source.Segment && r.dirsUnknown:
				next := uint8(dirFloor)
				if ok {
					next = max(g+1, dirFloor)
				}
				into[int(i)] = next
			case !ok:
				into[int(i)] = 1
			default:
				into[int(i)] = g + 1
			}
		}
	}
	plan(source.Segment, r.SegmentsLost, r.SegmentsLostGen, p.Segments, r.dirs)
	for _, it := range r.DirThin {
		if it.Gen > source.MaxGen {
			it.Gen--
			p.CopiesStuck = append(p.CopiesStuck, it)
			continue
		}
		if p.Copies == nil {
			p.Copies = map[int]uint8{}
		}
		p.Copies[int(it.Index)] = it.Gen
	}
	if len(r.PAR2Lost) > 0 {
		p.PAR2 = map[int]uint8{}
		plan(source.PAR2, r.PAR2Lost, r.PAR2LostGen, p.PAR2, nil)
		if len(p.PAR2) == 0 {
			p.PAR2 = nil
		}
	}
	return p
}

// Complete only holds for a report Check returned without an error. On the
// zero value — which every cancellation returns — it also reports true, for
// want of loss lists; a caller that ignores the error therefore reads "all
// there" from a report that checked nothing.
func (r Report) Complete() bool { return len(r.SegmentsLost) == 0 && len(r.PAR2Lost) == 0 }

// NeedsCopies reports whether a directory segment is down to one copy. The
// upload is still complete, but one more loss would make the folder
// unopenable until a repair (Spec §13.7, §13.9).
func (r Report) NeedsCopies() bool { return len(r.DirThin) > 0 }

// Check verifies every article of an upload. A cancelled ctx ends the check.
// Every error then comes with the zero value as the report, never a partial
// finding: a half-checked inventory would carry the counters but no loss list
// yet, and would read as "fully checked, nothing lost" — an incomplete report
// is worse than none at all.
func Check(ctx context.Context, o Options) (Report, error) {
	start := time.Now()
	var rep Report
	tok := o.Token
	if o.Workers < 1 {
		o.Workers = 4
	}
	rate, limit := o.Sample, o.SampleMax
	if rate == 0 {
		rate = DefaultSample
	}
	if limit == 0 {
		limit = DefaultSampleMax
	}

	rep.Segments = int(tok.NSeg())
	var results []Item
	for i := 0; i < rep.Segments; i++ {
		results = append(results, Item{Kind: source.Segment, Index: uint64(i)})
	}

	var geo par2.Geometry
	if tok.Recovery > 0 {
		var err error
		geo, err = par2.NewGeometry(tok.StreamSize(), tok.BlockLen(),
			int(tok.Recovery), par2.DefaultTargetBlocks)
		if err != nil {
			return Report{}, fmt.Errorf("%s: %w", i18n.T("PAR2 geometry"), err)
		}
		rep.DataBlocks = geo.NBlocks
		rep.RecoveryBlocks = geo.ParityBlocks
		rep.PAR2Parts = geo.PostedParts(tok.ArticleName(), tok.BlockLen())
		for j := 0; j < rep.PAR2Parts; j++ {
			results = append(results, Item{Kind: source.PAR2, Index: uint64(j)})
		}
	}

	srcs := make([]*source.Source, 0, o.Workers)
	for w := 0; w < o.Workers; w++ {
		conn, err := o.Dial()
		if err != nil {
			return Report{}, fmt.Errorf("%s: %w", i18n.Tf("connection %d", w+1), err)
		}
		defer conn.Close()
		srcs = append(srcs, source.New(tok, conn))
	}

	var (
		mu      sync.Mutex
		firstEr error
		done    int
		total   = len(results)
		lost    bool
	)
	// work ends with the first fault too, so the remaining workers don't
	// fetch a whole upload from an ailing server only to discard it.
	work, stop := context.WithCancel(ctx)
	defer stop()
	fail := func(err error) {
		if firstEr == nil {
			firstEr = err
			stop()
		}
	}
	tick := func() {
		mu.Lock()
		done++
		n, t := done, total
		mu.Unlock()
		if o.Progress != nil {
			o.Progress(n, t)
		}
	}

	// Phase 1: HEAD for every article.
	all := make([]int, len(results))
	for i := range all {
		all[i] = i
	}
	err := each(work, srcs, all, func(src *source.Source, i int) {
		it := &results[i]
		gen, found, err := src.Locate(it.Kind, it.Index)
		mu.Lock()
		if err != nil {
			fail(err)
		}
		it.Gen, it.Found = gen, found
		mu.Unlock()
		tick()
	})
	// Zero value, not rep: rep already carries the counters here but no
	// loss list yet. Returned as is, it would read as "fully checked,
	// nothing lost" — the cancellation would swallow a real loss. The same
	// holds after every phase below.
	if firstEr != nil {
		return Report{}, firstEr
	}
	if err != nil {
		return Report{}, err
	}

	seen := map[int]uint8{}

	// Version 2: every generation of each directory segment, body and all,
	// since a copy only counts if it can be read (Spec §13.7). The sample
	// below leaves these segments out; they are checked in full already.
	var dirs []int
	if tok.Version == 2 {
		if dirs, rep.dirsUnknown, err = dirSegments(srcs[0], tok); err != nil {
			return Report{}, err
		}
		rep.dirs = map[uint64]bool{}
		for _, i := range dirs {
			rep.dirs[uint64(i)] = true
		}
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		probes := make([]dirProbe, len(results))
		mu.Lock()
		total += len(dirs)
		mu.Unlock()
		err := each(work, srcs, dirs, func(src *source.Source, i int) {
			p, bodies, err := probeDir(src, uint64(i))
			mu.Lock()
			if err != nil {
				fail(err)
			}
			probes[i] = p
			rep.BodiesChecked += bodies
			mu.Unlock()
			tick()
		})
		if firstEr != nil {
			return Report{}, firstEr
		}
		if err != nil {
			return Report{}, err
		}
		for _, i := range dirs {
			it, p := &results[i], probes[i]
			if len(p.readable) == 0 {
				// HEAD vouched for a body no generation has: the same
				// finding that widens the sample.
				lost = lost || it.Found
				it.Found = false
				if p.known {
					seen[i] = p.top
				}
				continue
			}
			it.Found, it.Gen = true, p.readable[0]
			if len(p.readable) == 1 {
				rep.DirThin = append(rep.DirThin,
					Item{Kind: source.Segment, Index: it.Index, Gen: max(p.top+1, dirFloor), Found: true})
			}
		}
	}

	// Phase 2: fetch a random sample of the bodies HEAD vouched for, since
	// HEAD can answer for an article whose body is gone (Spec §7.7). Phase 3:
	// one missing body makes every other one suspect, so fetch them all.
	var found []int
	for i, it := range results {
		if it.Found && !rep.dirs[uint64(i)] {
			found = append(found, i)
		}
	}
	rand.Shuffle(len(found), func(a, b int) { found[a], found[b] = found[b], found[a] })
	n := sampleSize(len(found), rate, limit)
	body := func(src *source.Source, i int) {
		it := &results[i]
		_, gen, err := src.Get(it.Kind, it.Index)
		var (
			top   uint8
			known bool
		)
		if source.IsMissing(err) {
			// A repost has to go above the highest generation the server
			// still knows, which Locate's lowest hit need not be.
			var herr error
			if top, known, herr = src.Highest(it.Kind, it.Index); herr != nil {
				err = herr
			}
		}
		mu.Lock()
		switch {
		case err == nil:
			// HEAD may have vouched for a lower generation without a body.
			it.Gen = gen
			rep.BodiesChecked++
		case source.IsMissing(err):
			// Includes a body that fails to decode in every generation.
			it.Found = false
			if known {
				seen[i] = top
			}
			lost = true
			rep.BodiesChecked++
		default:
			// A server fault or a broken connection is not a loss (Spec §8.1).
			fail(err)
		}
		mu.Unlock()
		tick()
	}
	fetch := func(batch []int) error {
		mu.Lock()
		total += len(batch)
		mu.Unlock()
		err := each(work, srcs, batch, body)
		if firstEr != nil {
			return firstEr
		}
		return err
	}
	if err := fetch(found[:n]); err != nil {
		return Report{}, err
	}
	if lost && n < len(found) {
		if o.NoEscalate {
			rep.Incomplete = true
		} else {
			rep.Escalated = true
			if err := fetch(found[n:]); err != nil {
				return Report{}, err
			}
		}
	}

	for i, it := range results {
		g, ok := seen[i]
		switch {
		case !it.Found && it.Kind == source.Segment:
			rep.SegmentsLost = append(rep.SegmentsLost, it.Index)
			if ok {
				rep.SegmentsLostGen = setGen(rep.SegmentsLostGen, it.Index, g)
			}
		case !it.Found:
			rep.PAR2Lost = append(rep.PAR2Lost, it.Index)
			if ok {
				rep.PAR2LostGen = setGen(rep.PAR2LostGen, it.Index, g)
			}
		case it.Gen > 0:
			rep.Repaired = append(rep.Repaired, it)
		}
	}
	sortU64(rep.SegmentsLost)
	sortU64(rep.PAR2Lost)

	rep.tally(tok, geo)
	rep.Duration = time.Since(start)
	return rep, nil
}

// dirSegments names the directory segments of a version 2 upload: segment 0
// and every segment from the one the pointer names on (Spec §13.7). Without
// a readable pointer only segment 0 and the last one are known to be, and
// unknown reports that the rest may be too.
func dirSegments(src *source.Source, tok token.Token) (dirs []int, unknown bool, err error) {
	nSeg := int(tok.NSeg())
	from, err := sevenz.DirFrom(tok.StreamSize(), tok.BlockLen(), src.SegmentFunc())
	switch {
	case err == nil:
	case source.IsMissing(err) || errors.Is(err, sevenz.ErrNotThisArchive):
		from, unknown = nSeg-1, true
	default:
		return nil, false, err
	}
	dirs = []int{0}
	for i := max(from, 1); i < nSeg; i++ {
		dirs = append(dirs, i)
	}
	return dirs, unknown, nil
}

// dirProbe is what every generation of one directory segment showed:
// the generations whose body decodes, ascending, and the highest generation
// the server knows the segment under at all.
type dirProbe struct {
	readable []uint8
	top      uint8
	known    bool
}

// probeDir fetches segment i in every generation up to source.MaxGen, the
// bound Repost plans against. HEAD
// is asked only when fewer than two copies are readable: only then does a
// copy go out, and it must go above any generation the server still holds,
// body or not (Spec §6). bodies counts the ARTICLE requests sent.
func probeDir(src *source.Source, i uint64) (p dirProbe, bodies int, err error) {
	for g := uint8(0); g <= source.MaxGen; g++ {
		bodies++
		_, err := src.GetGen(source.Segment, i, g)
		switch {
		case err == nil:
			p.readable = append(p.readable, g)
			p.top, p.known = g, true
		case !source.IsMissing(err):
			return dirProbe{}, bodies, err
		}
	}
	if len(p.readable) >= 2 {
		return p, bodies, nil
	}
	top, known, err := src.Highest(source.Segment, i)
	if err != nil {
		return dirProbe{}, bodies, err
	}
	if known && (!p.known || top > p.top) {
		p.top, p.known = top, true
	}
	return p, bodies, nil
}

// CopyThin posts a second copy of every thin directory segment in
// plan.Copies under the generation it names. The bytes come from the copy
// still readable: no source and no PAR2 are needed (Spec §13.7). With
// nothing to copy it posts nothing.
func CopyThin(ctx context.Context, src *source.Source, o upload.Options, plan RepostPlan) (upload.Result, error) {
	if len(plan.Copies) == 0 {
		return upload.Result{}, nil
	}
	data := make(map[int][]byte, len(plan.Copies))
	for i := range plan.Copies {
		if err := ctx.Err(); err != nil {
			return upload.Result{}, err
		}
		b, _, err := src.Get(source.Segment, uint64(i))
		if err != nil {
			return upload.Result{}, err
		}
		data[i] = b
	}
	return upload.PostSegments(ctx, o, data, plan.Copies)
}

func (r *Report) tally(tok token.Token, geo par2.Geometry) {
	if tok.Recovery > 0 && r.DataBlocks > 0 {
		r.LostBlocks = geo.LostDataBlocks(r.SegmentsLost)
		r.LostRecovery = len(r.PAR2Lost)
		r.LostRecoveryBlocks = geo.LostRecoveryBlocks(tok.ArticleName(), tok.BlockLen(), r.PAR2Lost)
	}
}

// With returns r with the given losses added, its cushion counted from the
// union. An Incomplete report only lists what its sample hit; folding in the
// losses known from earlier checks keeps a sample from reading as a smaller
// loss than the one already found.
func (r Report) With(tok token.Token, segs, pars []uint64) (Report, error) {
	r.SegmentsLost = union(r.SegmentsLost, segs)
	r.PAR2Lost = union(r.PAR2Lost, pars)
	if tok.Recovery > 0 {
		geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(),
			int(tok.Recovery), par2.DefaultTargetBlocks)
		if err != nil {
			return Report{}, fmt.Errorf("%s: %w", i18n.T("PAR2 geometry"), err)
		}
		r.tally(tok, geo)
	}
	return r, nil
}

// union merges two index lists into a new ascending list without repeats.
func union(a, b []uint64) []uint64 {
	set := map[uint64]bool{}
	for _, i := range a {
		set[i] = true
	}
	for _, i := range b {
		set[i] = true
	}
	var out []uint64
	for i := range set {
		out = append(out, i)
	}
	slices.Sort(out)
	return out
}

// each hands the indices to one goroutine per source and waits for all of
// them. It returns ctx's error if ctx ended, even after the last index.
func each(ctx context.Context, srcs []*source.Source, idx []int, fn func(*source.Source, int)) error {
	in := make(chan int)
	var wg sync.WaitGroup
	for _, src := range srcs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range in {
				if ctx.Err() != nil {
					return
				}
				fn(src, i)
			}
		}()
	}
	for _, i := range idx {
		select {
		case in <- i:
		case <-ctx.Done():
			close(in)
			wg.Wait()
			return ctx.Err()
		}
	}
	close(in)
	wg.Wait()
	return ctx.Err()
}

// sampleSize is rate of found, rounded up, at least 1 and at most limit. A
// rate of 1 or more takes every article regardless of limit.
func sampleSize(found int, rate float64, limit int) int {
	switch {
	case found == 0 || rate < 0:
		return 0
	case rate >= 1:
		return found
	}
	// The epsilon keeps 50 × 0.02 from rounding up to 2 on float noise.
	n := int(math.Ceil(float64(found)*rate - 1e-9))
	return min(max(n, 1), limit, found)
}

func setGen(m map[uint64]uint8, i uint64, g uint8) map[uint64]uint8 {
	if m == nil {
		m = map[uint64]uint8{}
	}
	m[i] = g
	return m
}

func sortU64(a []uint64) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}
