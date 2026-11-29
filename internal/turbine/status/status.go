// Package status is what the status page shows: connections come from the
// pool, everything else is collected here (docs/web-design.md §5.1). It
// stores facts, not sentences — a German browser must not see English
// notices recorded before it came.
package status

import (
	"sort"
	"sync"
	"time"

	"github.com/us3tech/us3/internal/shared/rate"
)

type Kind int

const (
	Gap        Kind = iota // a lost stretch was skipped
	GiveUp                 // the entry cannot be played from here on
	NewsServer             // the news server refuses; Err says why
	Mount                  // the mount folder is not available; Err says why
)

type Notice struct {
	At      time.Time
	Kind    Kind
	Title   string // the entry, for Gap and GiveUp
	Percent int    // where in the entry, for Gap and GiveUp
	Folder  string // for Mount
	Err     error  // for NewsServer and Mount; turned into a sentence by web
}

const noticeCap = 50 // notices kept

type Status struct {
	ring *rate.Ring

	mu       sync.Mutex
	notices  []Notice // oldest first
	standing map[string]Notice
	changed  chan struct{}
}

func New() *Status {
	return &Status{ring: rate.New(60, time.Second), standing: map[string]Notice{}, changed: make(chan struct{})}
}

// Count is shelf's Fetched hook: bytes that came from the news server.
func (s *Status) Count(n int) { s.ring.Count(n) }

// Sample moves what was counted since the last call into the window. Run
// calls it once a second; a test calls it directly.
func (s *Status) Sample() { s.ring.Sample() }

func (s *Status) Run(stop <-chan struct{}) { s.ring.Run(stop) }

// Throughput is bytes per second over the last minute, oldest first.
func (s *Status) Throughput() []int64 { return s.ring.Values() }

// Total is what came from the news server since the service started.
func (s *Status) Total() int64 { return s.ring.Total() }

func (s *Status) Add(n Notice) {
	if n.At.IsZero() {
		n.At = time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notices = append(s.notices, n)
	if len(s.notices) > noticeCap {
		s.notices = s.notices[len(s.notices)-noticeCap:]
	}
	s.wake()
}

func (s *Status) Notices() []Notice {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Notice, len(s.notices))
	for i, n := range s.notices {
		out[len(s.notices)-1-i] = n
	}
	return out
}

// Stand puts up a notice that stays until Clear: a news server that
// refuses, a mount folder that is gone (docs/web-design.md §6.2).
func (s *Status) Stand(key string, n Notice) {
	if n.At.IsZero() {
		n.At = time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.standing[key] = n
	s.wake()
}

func (s *Status) Clear(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.standing[key]; !ok {
		return
	}
	delete(s.standing, key)
	s.wake()
}

func (s *Status) Standing() []Notice {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(s.standing))
	for k := range s.standing {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Notice, len(keys))
	for i, k := range keys {
		out[i] = s.standing[k]
	}
	return out
}

// Changed is closed by the next Add, Stand or Clear. Ask for it before
// reading the notices, or a change in between goes unseen.
func (s *Status) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

// wake runs under mu.
func (s *Status) wake() {
	close(s.changed)
	s.changed = make(chan struct{})
}
