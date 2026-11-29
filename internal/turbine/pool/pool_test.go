package pool

import (
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
)

type dialer struct {
	srv *nntptest.Server
	n   atomic.Int32
}

func (d *dialer) dial() (*nntp.Conn, error) {
	d.n.Add(1)
	return d.srv.Dial()
}

func newPool(t *testing.T, size int) (*Pool, *dialer) {
	t.Helper()
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	d := &dialer{srv: srv}
	p := New(d.dial, size, time.Hour)
	t.Cleanup(func() { p.Close() })
	return p, d
}

func noop(*nntp.Conn) error { return nil }

// A PROPFIND over the whole library must not open a single connection;
// only the first read does.
func TestNothingIsDialledBeforeTheFirstLoan(t *testing.T) {
	p, d := newPool(t, 4)
	if d.n.Load() != 0 {
		t.Fatalf("%d dials before any loan", d.n.Load())
	}
	for range 3 {
		if err := p.Do(noop); err != nil {
			t.Fatal(err)
		}
	}
	if d.n.Load() != 1 {
		t.Errorf("%d dials for three sequential loans, want 1", d.n.Load())
	}
}

func TestNeverLendsMoreThanItsSize(t *testing.T) {
	p, d := newPool(t, 3)
	var active, peak atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.Do(func(*nntp.Conn) error {
				now := active.Add(1)
				for {
					old := peak.Load()
					if now <= old || peak.CompareAndSwap(old, now) {
						break
					}
				}
				time.Sleep(20 * time.Millisecond)
				active.Add(-1)
				return nil
			})
		}()
	}
	wg.Wait()
	if peak.Load() > 3 || d.n.Load() > 3 {
		t.Errorf("peak %d loans over %d dials, limit 3", peak.Load(), d.n.Load())
	}
}

// A server drops idle connections without a word. One fresh attempt tells
// that apart from a real fault.
func TestFailedCallOnReusedConnectionRetriesOnce(t *testing.T) {
	p, d := newPool(t, 2)
	if err := p.Do(noop); err != nil {
		t.Fatal(err)
	}
	calls := 0
	err := p.Do(func(*nntp.Conn) error {
		calls++
		if calls == 1 {
			return io.EOF
		}
		return nil
	})
	if err != nil || calls != 2 || d.n.Load() != 2 {
		t.Errorf("err %v after %d calls and %d dials, want nil, 2, 2", err, calls, d.n.Load())
	}
}

func TestFailedCallOnFreshConnectionIsNotRetried(t *testing.T) {
	p, _ := newPool(t, 2)
	calls := 0
	err := p.Do(func(*nntp.Conn) error {
		calls++
		return io.EOF
	})
	if err == nil || calls != 1 {
		t.Errorf("err %v after %d calls, want an error after 1", err, calls)
	}
}

func TestIdleConnectionsAreClosed(t *testing.T) {
	p, d := newPool(t, 2)
	if err := p.Do(noop); err != nil {
		t.Fatal(err)
	}
	p.reap(time.Now().Add(2 * time.Hour))
	if err := p.Do(noop); err != nil {
		t.Fatal(err)
	}
	if d.n.Load() != 2 {
		t.Errorf("%d dials, want a fresh one after reaping", d.n.Load())
	}
}

func TestClosedPoolRefusesLoans(t *testing.T) {
	p, _ := newPool(t, 2)
	p.Close()
	if err := p.Do(noop); err == nil {
		t.Error("closed pool lent a connection")
	}
}

// waitFor polls cond: a loan returns its connection after Do has returned,
// so the count settles a moment later.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStatsCountsLoansAndIdleConnections(t *testing.T) {
	p, _ := newPool(t, 3)
	if got := p.Stats(); got != (Stats{Size: 3}) {
		t.Fatalf("fresh pool: %+v, want only the size", got)
	}

	inside, release := make(chan struct{}), make(chan struct{})
	go p.Do(func(*nntp.Conn) error { close(inside); <-release; return nil })
	<-inside
	if got := p.Stats(); got != (Stats{Size: 3, Busy: 1}) {
		t.Errorf("during a loan: %+v, want one busy", got)
	}
	close(release)
	waitFor(t, "the connection to come back", func() bool {
		return p.Stats() == Stats{Size: 3, Idle: 1}
	})
}
