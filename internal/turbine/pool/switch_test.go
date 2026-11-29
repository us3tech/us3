package pool

import (
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/nntp"
)

// Spec docs/web-design.md §2.3: a read in flight finishes on the pool it
// started on; the next one goes to the new pool.
func TestSwapLetsALoanFinishOnTheOldPool(t *testing.T) {
	old, oldDials := newPool(t, 2)
	next, nextDials := newPool(t, 2)
	s := NewSwitch(old)

	inside, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s.Do(func(*nntp.Conn) error { close(inside); <-release; return nil })
	}()
	<-inside

	s.Swap(next)
	if err := s.Do(noop); err != nil {
		t.Fatalf("a loan after the swap failed: %v", err)
	}
	if nextDials.n.Load() != 1 || oldDials.n.Load() != 1 {
		t.Errorf("dials old=%d new=%d, want 1 each", oldDials.n.Load(), nextDials.n.Load())
	}

	close(release)
	if err := <-done; err != nil {
		t.Errorf("the loan under way failed: %v", err)
	}
	waitFor(t, "the old pool to close", func() bool { return old.Do(noop) != nil })
}

func TestSwapClosesAnIdleOldPoolAtOnce(t *testing.T) {
	old, _ := newPool(t, 1)
	next, _ := newPool(t, 1)
	s := NewSwitch(old)
	s.Swap(next)
	waitFor(t, "the old pool to close", func() bool { return old.Do(noop) != nil })
	if err := s.Do(noop); err != nil {
		t.Errorf("the new pool refuses: %v", err)
	}
}

func TestSwitchReportsTheCurrentPool(t *testing.T) {
	old, _ := newPool(t, 2)
	next, _ := newPool(t, 5)
	s := NewSwitch(old)
	s.Swap(next)
	if got := s.Stats().Size; got != 5 {
		t.Errorf("Size = %d, want the new pool's 5", got)
	}
}

// A Do that starts while Swap runs must land on one pool or the other,
// never on a closed one.
func TestConcurrentSwapsNeverLendFromAClosedPool(t *testing.T) {
	first, _ := newPool(t, 4)
	s := NewSwitch(first)
	stop := time.After(300 * time.Millisecond)
	errs := make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				errs <- nil
				return
			default:
			}
			if err := s.Do(noop); err != nil {
				errs <- err
				return
			}
		}
	}()
	for i := 0; i < 20; i++ {
		p, _ := newPool(t, 4)
		s.Swap(p)
		time.Sleep(10 * time.Millisecond)
	}
	if err := <-errs; err != nil {
		t.Fatalf("a loan failed during swaps: %v", err)
	}
}
