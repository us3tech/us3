package state

import (
	"reflect"
	"testing"
	"time"
)

func TestRanges(t *testing.T) {
	if got := RangesOf(nil); got != nil {
		t.Errorf("RangesOf(nil) = %v, expected nil", got)
	}
	if got := RangesOf([]uint64{}); got != nil {
		t.Errorf("RangesOf({}) = %v, expected nil", got)
	}
	if got, want := RangesOf([]uint64{3}), (Ranges{{3, 3}}); !reflect.DeepEqual(got, want) {
		t.Errorf("RangesOf({3}) = %v, expected %v", got, want)
	}
	got := RangesOf([]uint64{1, 2, 3, 7, 9, 10})
	if want := (Ranges{{1, 3}, {7, 7}, {9, 10}}); !reflect.DeepEqual(got, want) {
		t.Errorf("RangesOf = %v, expected %v", got, want)
	}
	if n := got.Count(); n != 6 {
		t.Errorf("Count = %d, expected 6", n)
	}
	if n := Ranges(nil).Count(); n != 0 {
		t.Errorf("Count of nil = %d, expected 0", n)
	}
}

// A large upload with scattered gaps must not store one entry per lost
// article: the job file is rewritten after every check.
func TestRangesStaySmall(t *testing.T) {
	var idx []uint64
	for run := uint64(0); run < 5; run++ {
		for i := uint64(0); i < 8000; i++ {
			idx = append(idx, run*10_000+i)
		}
	}
	rs := RangesOf(idx)
	if len(rs) != 5 {
		t.Fatalf("%d ranges, expected 5", len(rs))
	}
	if n := rs.Count(); n != 40_000 {
		t.Errorf("Count = %d, expected 40000", n)
	}
	if rs[4] != (Range{40_000, 47_999}) {
		t.Errorf("last range %v, expected {40000 47999}", rs[4])
	}
}

func TestTheAftercareFindingsSurviveARead(t *testing.T) {
	s := store(t)
	a, err := s.Create("/volume1/us3/in/film.mkv", 12_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	a.LostSegments = RangesOf([]uint64{4, 5, 6, 900})
	a.LostPAR2 = Ranges{{2, 2}}
	a.SecondLostSegments = Ranges{{10, 19}}
	a.SecondLostPAR2 = Ranges{{0, 1}}
	a.CushionLost, a.CushionLeft = 3, 41
	a.RepostError = "connection refused"
	a.AckAt = time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	a.AckOf = "seg:4-6,900"
	a.RedNotified = true
	if err := s.Write(a); err != nil {
		t.Fatal(err)
	}
	b, err := s.Read(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(b, a) {
		t.Errorf("read %+v,\nwritten %+v", b, a)
	}
}

func TestRangesIndexesUnfold(t *testing.T) {
	idx := []uint64{1, 2, 3, 7, 9, 10}
	if got := RangesOf(idx).Indexes(); !reflect.DeepEqual(got, idx) {
		t.Errorf("Indexes = %v, expected %v", got, idx)
	}
	if got := Ranges(nil).Indexes(); got != nil {
		t.Errorf("Indexes of nil = %v, expected nil", got)
	}
}
