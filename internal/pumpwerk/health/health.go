// Package health checks whether an upload is still complete in Usenet.
//
// Without this check, a loss only surfaces when someone fetches the file —
// and by then retention may already have expired, with nothing left to save.
package health

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
)

type Options struct {
	Token    token.Token
	Workers  int
	Dial     func() (*nntp.Conn, error)
	Progress func(done, total int)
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
	Duration     time.Duration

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

	rep.Segments = int(tok.NSeg())
	type task struct {
		kind source.Kind
		idx  uint64
	}
	var tasks []task
	for i := 0; i < rep.Segments; i++ {
		tasks = append(tasks, task{source.Segment, uint64(i)})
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
			tasks = append(tasks, task{source.PAR2, uint64(j)})
		}
	}

	var (
		mu      sync.Mutex
		firstEr error
		done    int
		results []Item
	)
	in := make(chan task)
	var wg sync.WaitGroup
	for w := 0; w < o.Workers; w++ {
		conn, err := o.Dial()
		if err != nil {
			close(in)
			wg.Wait()
			return Report{}, fmt.Errorf("%s: %w", i18n.Tf("connection %d", w+1), err)
		}
		wg.Add(1)
		go func(c *nntp.Conn) {
			defer wg.Done()
			defer c.Close()
			src := source.New(tok, c)
			for t := range in {
				if ctx.Err() != nil {
					return
				}
				gen, found, err := src.Locate(t.kind, t.idx)
				mu.Lock()
				if err != nil && firstEr == nil {
					firstEr = err
				}
				results = append(results, Item{t.kind, t.idx, gen, found})
				done++
				n := done
				mu.Unlock()
				if o.Progress != nil {
					o.Progress(n, len(tasks))
				}
			}
		}(conn)
	}
	for _, t := range tasks {
		select {
		case in <- t:
		case <-ctx.Done():
			close(in)
			wg.Wait()
			// Zero value, not rep: rep already carries the counters here but
			// no loss list yet. Returned as is, it would read as "fully
			// checked, nothing lost" — the cancellation would swallow a real
			// loss.
			return Report{}, ctx.Err()
		}
	}
	close(in)
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	if firstEr != nil {
		return Report{}, firstEr
	}
	for _, it := range results {
		switch {
		case !it.Found && it.Kind == source.Segment:
			rep.SegmentsLost = append(rep.SegmentsLost, it.Index)
		case !it.Found:
			rep.PAR2Lost = append(rep.PAR2Lost, it.Index)
		case it.Gen > 0:
			rep.Repaired = append(rep.Repaired, it)
		}
	}
	sortU64(rep.SegmentsLost)
	sortU64(rep.PAR2Lost)

	if tok.Recovery > 0 && rep.DataBlocks > 0 {
		rep.LostBlocks = geo.LostDataBlocks(rep.SegmentsLost)
		rep.LostRecovery = len(rep.PAR2Lost)
		rep.LostRecoveryBlocks = geo.LostRecoveryBlocks(tok.ArticleName(), tok.BlockLen(), rep.PAR2Lost)
	}

	rep.Duration = time.Since(start)
	return rep, nil
}

func sortU64(a []uint64) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}
