// Package rate turns a byte counter into a throughput over a sliding
// window: turbine's status page samples it once a second, pmpwrk's header
// strip every five (docs/pumpwerk-header-design.md §3).
package rate

import (
	"sync"
	"sync/atomic"
	"time"
)

type Ring struct {
	counted atomic.Int64 // since the last sample
	tick    time.Duration

	mu    sync.Mutex
	vals  []int64 // bytes per tick; next is where the next sample goes
	next  int
	total int64
	seq   int64
}

func New(window int, tick time.Duration) *Ring {
	return &Ring{tick: tick, vals: make([]int64, window)}
}

func (r *Ring) Count(n int) { r.counted.Add(int64(n)) }

// Sample moves what was counted since the last call into the window. Run
// calls it at every tick; a test calls it directly.
func (r *Ring) Sample() {
	n := r.counted.Swap(0)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.vals[r.next] = n
	r.next = (r.next + 1) % len(r.vals)
	r.total += n
	r.seq++
}

func (r *Ring) Run(stop <-chan struct{}) {
	t := time.NewTicker(r.tick)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			r.Sample()
		}
	}
}

// Values is bytes per second, oldest first.
func (r *Ring) Values() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	secs := int64(r.tick / time.Second)
	if secs < 1 {
		secs = 1
	}
	out := make([]int64, len(r.vals))
	for i := range out {
		out[i] = r.vals[(r.next+i)%len(r.vals)] / secs
	}
	return out
}

func (r *Ring) Total() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.total
}

// Seq counts the samples taken, so a stream can tell a new one from the
// last it sent.
func (r *Ring) Seq() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seq
}
