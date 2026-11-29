package pool

import (
	"sync"

	"github.com/us3tech/us3/internal/shared/nntp"
)

// Switch is the pool a running service reads through. Swap puts a new pool
// in place — new news server settings — without restarting WebDAV or the
// mount (docs/web-design.md §2.3). A loan already under way finishes on the
// pool it started on; that pool closes once its last loan is back.
type Switch struct {
	mu  sync.Mutex
	cur *generation
}

type generation struct {
	p     *Pool
	loans sync.WaitGroup
}

func NewSwitch(p *Pool) *Switch { return &Switch{cur: &generation{p: p}} }

func (s *Switch) Do(fn func(*nntp.Conn) error) error {
	// Add under the lock: once Swap has replaced cur, nobody adds to the
	// old generation any more, so its Wait cannot miss a loan.
	s.mu.Lock()
	g := s.cur
	g.loans.Add(1)
	s.mu.Unlock()
	defer g.loans.Done()
	return g.p.Do(fn)
}

func (s *Switch) Swap(p *Pool) {
	s.mu.Lock()
	old := s.cur
	s.cur = &generation{p: p}
	s.mu.Unlock()
	go func() {
		old.loans.Wait()
		old.p.Close()
	}()
}

func (s *Switch) Stats() Stats {
	s.mu.Lock()
	p := s.cur.p
	s.mu.Unlock()
	return p.Stats()
}

// Close closes the current pool. A pool swapped out earlier closes on its
// own once its loans are back.
func (s *Switch) Close() error {
	s.mu.Lock()
	p := s.cur.p
	s.mu.Unlock()
	return p.Close()
}
