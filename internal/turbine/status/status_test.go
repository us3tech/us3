package status

import (
	"errors"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/rate"
)

func TestSampleTurnsTheCounterIntoARate(t *testing.T) {
	s := New()
	s.Count(1000)
	s.Count(500)
	s.Sample()
	s.Count(200)
	s.Sample()
	tp := s.Throughput()
	if len(tp) != 60 {
		t.Fatalf("%d values, want 60", len(tp))
	}
	if tp[58] != 1500 || tp[59] != 200 || tp[0] != 0 {
		t.Errorf("last two %d, %d; first %d — want 1500, 200, 0", tp[58], tp[59], tp[0])
	}
	if s.Total() != 1700 {
		t.Errorf("Total = %d, want 1700", s.Total())
	}
}

func TestThroughputKeepsTheLastMinute(t *testing.T) {
	s := New()
	for i := 1; i <= 75; i++ {
		s.Count(i)
		s.Sample()
	}
	tp := s.Throughput()
	if tp[0] != 16 || tp[59] != 75 {
		t.Errorf("first %d, last %d; want 16 and 75", tp[0], tp[59])
	}
}

func TestTheRingKeepsTheNewestFifty(t *testing.T) {
	s := New()
	for i := 0; i < 55; i++ {
		s.Add(Notice{Kind: Gap, Title: "Film", Percent: i})
	}
	n := s.Notices()
	if len(n) != 50 || n[0].Percent != 54 || n[49].Percent != 5 {
		t.Errorf("%d notices, newest %d, oldest %d; want 50, 54, 5", len(n), n[0].Percent, n[49].Percent)
	}
	if n[0].At.IsZero() {
		t.Error("a notice without a time")
	}
}

func TestStandingNoticesComeAndGo(t *testing.T) {
	s := New()
	s.Stand("news", Notice{Kind: NewsServer, Err: errors.New("481")})
	s.Stand("mount", Notice{Kind: Mount, Folder: "/x", Err: errors.New("gone")})
	s.Stand("news", Notice{Kind: NewsServer, Err: errors.New("502")})
	st := s.Standing()
	if len(st) != 2 || st[0].Kind != Mount || st[1].Err.Error() != "502" {
		t.Fatalf("standing = %+v", st)
	}
	s.Clear("news")
	s.Clear("news")
	if len(s.Standing()) != 1 {
		t.Errorf("after clear: %+v", s.Standing())
	}
}

func TestChangedClosesOnTheNextChange(t *testing.T) {
	s := New()
	for _, change := range []func(){
		func() { s.Add(Notice{Kind: Gap}) },
		func() { s.Stand("news", Notice{Kind: NewsServer}) },
		func() { s.Clear("news") },
	} {
		ch := s.Changed()
		select {
		case <-ch:
			t.Fatal("closed before any change")
		default:
		}
		change()
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatal("not closed after a change")
		}
	}
}

// Clearing what is not there changes nothing, and wakes nobody.
func TestClearingNothingIsNoChange(t *testing.T) {
	s := New()
	ch := s.Changed()
	s.Clear("news")
	select {
	case <-ch:
		t.Error("closed without a change")
	default:
	}
}

func TestRunSamplesUntilStopped(t *testing.T) {
	s := New()
	s.ring = rate.New(60, 10*time.Millisecond)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { s.Run(stop); close(done) }()
	s.Count(42)
	deadline := time.Now().Add(2 * time.Second)
	for s.Total() != 42 {
		if time.Now().After(deadline) {
			t.Fatal("never sampled")
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(stop)
	<-done
}
