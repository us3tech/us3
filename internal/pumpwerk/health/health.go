// Package health checks whether an upload is still complete in Usenet.
//
// Without this check, a loss only surfaces when someone fetches the file —
// and by then retention may already have expired, with nothing left to save.
package health

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/par2"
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
	// Progress counts HEADs and bodies together. total grows when the body
	// sample starts and again on an escalation, so done == total holds at
	// the end of each phase.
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

// RepostPlan is what a repost of a report's losses posts, index → generation,
// in the shape upload.Options.OnlySegments and OnlyPAR2 take. Segments is
// never nil, since a nil OnlySegments posts the whole upload; PAR2 is nil
// when no PAR2 article goes out. Stuck are the lost articles already seen
// under source.MaxGen, with no generation left above them.
type RepostPlan struct {
	Segments map[int]uint8
	PAR2     map[int]uint8
	Stuck    []Item
}

// Repost posts every lost article one generation above the highest one it
// was seen under, generation 1 if none (Spec §6): an ID the server already
// holds would be rejected as a duplicate, and the loss would stay.
func (r Report) Repost() RepostPlan {
	p := RepostPlan{Segments: map[int]uint8{}}
	plan := func(k source.Kind, lost []uint64, seen map[uint64]uint8, into map[int]uint8) {
		for _, i := range lost {
			g, ok := seen[i]
			switch {
			case !ok:
				into[int(i)] = 1
			case g >= source.MaxGen:
				p.Stuck = append(p.Stuck, Item{Kind: k, Index: i, Gen: g})
			default:
				into[int(i)] = g + 1
			}
		}
	}
	plan(source.Segment, r.SegmentsLost, r.SegmentsLostGen, p.Segments)
	if len(r.PAR2Lost) > 0 {
		p.PAR2 = map[int]uint8{}
		plan(source.PAR2, r.PAR2Lost, r.PAR2LostGen, p.PAR2)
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
		geo, err = par2.NewGeometry(tok.ZipSize(), tok.BlockLen(),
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

	// Phase 2: fetch a random sample of the bodies HEAD vouched for, since
	// HEAD can answer for an article whose body is gone (Spec §7.7). Phase 3:
	// one missing body makes every other one suspect, so fetch them all.
	var found []int
	for i, it := range results {
		if it.Found {
			found = append(found, i)
		}
	}
	rand.Shuffle(len(found), func(a, b int) { found[a], found[b] = found[b], found[a] })
	n := sampleSize(len(found), rate, limit)
	seen := map[int]uint8{}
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
		geo, err := par2.NewGeometry(tok.ZipSize(), tok.BlockLen(),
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
