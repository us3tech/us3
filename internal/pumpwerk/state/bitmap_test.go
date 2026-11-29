package state

import (
	"path/filepath"
	"testing"

	"github.com/us3tech/us3/internal/shared/source"
)

func TestBitmapSetsAndReads(t *testing.T) {
	p := filepath.Join(t.TempDir(), "progress.bits")
	b, err := NewBitmap(p, 20, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	if b.Has(source.Segment, 7) {
		t.Error("a fresh bitmap must have nothing set")
	}
	for _, i := range []int{0, 7, 19} {
		if err := b.Set(source.Segment, i); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Set(source.PAR2, 4); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{0, 7, 19} {
		if !b.Has(source.Segment, i) {
			t.Errorf("segment %d should be set", i)
		}
	}
	if b.Has(source.Segment, 8) {
		t.Error("segment 8 was never set")
	}
	if !b.Has(source.PAR2, 4) || b.Has(source.PAR2, 0) {
		t.Error("PAR2 bits are wrong — are the two ranges bleeding into each other?")
	}

	set, total := b.Count(source.Segment)
	if set != 3 || total != 20 {
		t.Errorf("Count = %d/%d, expected 3/20", set, total)
	}
}

func TestBitmapMissing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "progress.bits")
	b, err := NewBitmap(p, 5, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, i := range []int{0, 2, 4} {
		if err := b.Set(source.Segment, i); err != nil {
			t.Fatal(err)
		}
	}
	missing := b.Missing(source.Segment)
	if len(missing) != 2 || missing[0] != 1 || missing[1] != 3 {
		t.Errorf("Missing = %v, expected [1 3]", missing)
	}
}

// The actual point: after a hard abort, the state must still be there. That's
// exactly what carries the resume.
func TestBitmapSurvivesReopen(t *testing.T) {
	p := filepath.Join(t.TempDir(), "progress.bits")
	b, err := NewBitmap(p, 100, 10)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if err := b.Set(source.Segment, i); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Sync(); err != nil {
		t.Fatal(err)
	}
	b.Close()

	b2, err := NewBitmap(p, 100, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer b2.Close()
	set, total := b2.Count(source.Segment)
	if set != 50 || total != 100 {
		t.Errorf("after reopening %d/%d, expected 50/100", set, total)
	}
	if !b2.Has(source.Segment, 49) || b2.Has(source.Segment, 50) {
		t.Error("the boundary between set and unset has slipped")
	}
}

// Opening a bitmap against a different file would mean trusting a wrong
// state — and in the worst case treating a never-posted segment as done.
func TestBitmapRejectsMismatchedSize(t *testing.T) {
	p := filepath.Join(t.TempDir(), "progress.bits")
	b, err := NewBitmap(p, 100, 10)
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	if _, err := NewBitmap(p, 200, 10); err == nil {
		t.Fatal("a mismatched segment count must be noticed")
	}
}

func TestBitmapBounds(t *testing.T) {
	p := filepath.Join(t.TempDir(), "progress.bits")
	b, err := NewBitmap(p, 8, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.Set(source.Segment, 8); err == nil {
		t.Error("index 8 is outside 0..7")
	}
	if err := b.Set(source.Segment, -1); err == nil {
		t.Error("a negative index must be rejected")
	}
	if b.Has(source.Segment, 99) {
		t.Error("Has must not say true outside the range")
	}
}
