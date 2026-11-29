package rate

import (
	"testing"
	"time"
)

func TestValuesAreBytesPerSecondOfTheTick(t *testing.T) {
	r := New(4, 5*time.Second)
	r.Count(10_000)
	r.Count(5_000)
	r.Sample()
	r.Count(500)
	r.Sample()
	got := r.Values()
	want := []int64{0, 0, 3000, 100}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Values() = %v, want %v", got, want)
		}
	}
	if r.Total() != 15_500 || r.Seq() != 2 {
		t.Errorf("Total %d, Seq %d — want 15500, 2", r.Total(), r.Seq())
	}
}

func TestTheRingKeepsOnlyItsWindow(t *testing.T) {
	r := New(3, time.Second)
	for i := 1; i <= 5; i++ {
		r.Count(i)
		r.Sample()
	}
	got := r.Values()
	if got[0] != 3 || got[1] != 4 || got[2] != 5 {
		t.Errorf("Values() = %v, want [3 4 5]", got)
	}
}

func TestRunStopsWithItsChannel(t *testing.T) {
	r := New(2, time.Millisecond)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { r.Run(stop); close(done) }()
	time.Sleep(5 * time.Millisecond)
	close(stop)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not end")
	}
	if r.Seq() == 0 {
		t.Error("Run never sampled")
	}
}
