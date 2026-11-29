// Package pool lends NNTP connections to every entry of the library at
// once. The posting side has no pool (docs/daemon-analysis.md §9); the
// reading side needs one for correctness — a WebDAV client asks in parallel,
// and an account allows only so many connections.
package pool

import (
	"errors"
	"sync"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
)

type Pool struct {
	dial  func() (*nntp.Conn, error)
	idle  time.Duration
	size  int
	slots chan struct{}

	mu     sync.Mutex
	free   []idleConn
	closed bool

	stop chan struct{}
	done chan struct{}
}

// Stats is what the status page shows of a pool (docs/web-design.md §5.1).
type Stats struct {
	Size int // connections this pool may open
	Busy int // lent out right now, or being dialled for a loan
	Idle int // open and waiting for the next loan
}

type idleConn struct {
	c     *nntp.Conn
	since time.Time
}

// New dials nothing: connections are built on the first loan, so a library
// that is only listed never touches the server.
func New(dial func() (*nntp.Conn, error), size int, idle time.Duration) *Pool {
	p := &Pool{
		dial: dial, idle: idle, size: size, slots: make(chan struct{}, size),
		stop: make(chan struct{}), done: make(chan struct{}),
	}
	go p.janitor()
	return p
}

func (p *Pool) Stats() Stats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return Stats{Size: p.size, Busy: len(p.slots), Idle: len(p.free)}
}

func (p *Pool) Do(fn func(*nntp.Conn) error) error {
	p.slots <- struct{}{}
	defer func() { <-p.slots }()

	c, reused, err := p.take()
	if err != nil {
		return err
	}
	if err = fn(c); err == nil {
		p.give(c)
		return nil
	}
	c.Close()
	if !reused {
		return err
	}
	// A connection that sat idle may have been dropped by the server
	// without a word. One fresh attempt tells that apart from a real fault.
	if c, err = p.dial(); err != nil {
		return err
	}
	if err = fn(c); err != nil {
		c.Close()
		return err
	}
	p.give(c)
	return nil
}

func (p *Pool) take() (*nntp.Conn, bool, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, false, errors.New(i18n.T("connection pool is closed"))
	}
	if n := len(p.free); n > 0 {
		c := p.free[n-1].c
		p.free = p.free[:n-1]
		p.mu.Unlock()
		return c, true, nil
	}
	p.mu.Unlock()
	c, err := p.dial()
	return c, false, err
}

func (p *Pool) give(c *nntp.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		c.Close()
		return
	}
	p.free = append(p.free, idleConn{c, time.Now()})
}

// reap closes connections idle since before now minus the idle time.
func (p *Pool) reap(now time.Time) {
	p.mu.Lock()
	var stale []*nntp.Conn
	keep := p.free[:0]
	for _, ic := range p.free {
		if now.Sub(ic.since) >= p.idle {
			stale = append(stale, ic.c)
		} else {
			keep = append(keep, ic)
		}
	}
	p.free = keep
	p.mu.Unlock()
	for _, c := range stale {
		c.Close()
	}
}

func (p *Pool) janitor() {
	defer close(p.done)
	tick := time.NewTicker(p.idle / 2)
	defer tick.Stop()
	for {
		select {
		case <-p.stop:
			return
		case now := <-tick.C:
			p.reap(now)
		}
	}
}

func (p *Pool) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	free := p.free
	p.free = nil
	p.mu.Unlock()

	close(p.stop)
	<-p.done
	for _, ic := range free {
		ic.c.Close()
	}
	return nil
}
