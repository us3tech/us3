package daemon

import (
	"math"
	"time"
)

// An estimate needs both: half a minute evens out the slow start of the
// connections, twenty articles a single slow one
// (docs/pumpwerk-header-design.md §3).
const (
	estimateAfter    = 30 * time.Second
	estimateArticles = 20
)

// runClock is a run's active time: wall time since its start without the
// pauses.
type runClock struct {
	start     time.Time
	pausedAt  time.Time // zero unless paused
	pausedFor time.Duration
	posted    int // articles of this run, not what the bitmap held
}

func (r *runClock) pause(at time.Time) {
	if r.pausedAt.IsZero() {
		r.pausedAt = at
	}
}

func (r *runClock) cont(at time.Time) {
	if !r.pausedAt.IsZero() {
		r.pausedFor += max(0, at.Sub(r.pausedAt))
		r.pausedAt = time.Time{}
	}
}

func (r *runClock) active(now time.Time) time.Duration {
	end := now
	if !r.pausedAt.IsZero() {
		end = r.pausedAt
	}
	return max(0, end.Sub(r.start)-r.pausedFor)
}

type estimateIn struct {
	now           time.Time
	run           *runClock // nil: no job running
	size          int64     // the running job's source bytes
	posted, total int       // the running job's articles
	queue         []int64   // source bytes of the queued jobs, in order
	lastRate      float64   // R of the last job; 0 after a restart
}

type estimateOut struct {
	rate        float64 // R, source bytes per active second; 0 = none
	file, queue time.Duration
	rows        []time.Duration
}

// estimate is pure, so its edges can be tested without a run. R holds the
// PAR2 and yEnc overhead already, which is why it serves the queue too.
func estimate(in estimateIn) estimateOut {
	out := estimateOut{rows: make([]time.Duration, len(in.queue))}
	rate := in.lastRate
	if in.run != nil {
		rate = 0
		act := in.run.active(in.now)
		if in.total > 0 && in.size > 0 && act >= estimateAfter && in.run.posted >= estimateArticles {
			rate = float64(in.size) * float64(in.run.posted) / float64(in.total) / act.Seconds()
			left := max(0, in.total-in.posted)
			out.file = seconds(float64(left) * act.Seconds() / float64(in.run.posted))
		}
	}
	if rate <= 0 || math.IsInf(rate, 0) || math.IsNaN(rate) {
		return estimateOut{rows: out.rows}
	}
	out.rate = rate
	out.queue = out.file
	for i, b := range in.queue {
		out.rows[i] = seconds(float64(b) / rate)
		out.queue += out.rows[i]
	}
	return out
}

// seconds rounds to whole seconds, as the strip shows them.
func seconds(s float64) time.Duration {
	if s <= 0 || math.IsNaN(s) || s > float64(math.MaxInt64/int64(time.Second)) {
		return 0
	}
	return time.Duration(math.Round(s)) * time.Second
}

// Since is the time from t to the service's clock, which Freeze stops.
func (d *Service) Since(t time.Time) time.Duration { return max(0, d.now().Sub(t)) }
