package upload

import (
	"io"
	"testing"

	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/token"
)

// The formula from docs/daemon-analysis.md §1: the need is essentially
// recovery% of the file size, because nBlocks is capped at
// DefaultTargetBlocks and the block size grows instead.
func TestRecoveryBytesFollowsFileSize(t *testing.T) {
	const blockLen = 375 * 1024
	for _, tc := range []struct {
		name    string
		zipSize int64
		pct     int
		about   int64 // expected need, ±25 %
	}{
		{"1 GB, 10 %", 1_000_000_000, 10, 100_000_000},
		{"20 GB, 10 %", 20_000_000_000, 10, 2_000_000_000},
		{"60 GB, 10 %", 60_000_000_000, 10, 6_000_000_000},
		{"20 GB, 5 %", 20_000_000_000, 5, 1_000_000_000},
		{"20 GB, 0 %", 20_000_000_000, 0, 0},
	} {
		got, err := RecoveryBytes(tc.zipSize, blockLen, tc.pct)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		lower, upper := tc.about*3/4, tc.about*5/4
		if tc.about == 0 {
			if got != 0 {
				t.Errorf("%s: %d bytes, expected 0", tc.name, got)
			}
			continue
		}
		if got < lower || got > upper {
			t.Errorf("%s: %d bytes, expected about %d (%d..%d)", tc.name, got, tc.about, lower, upper)
		}
	}
}

// A recovery set larger than the budget is no longer a refusal: it is
// split into passes (docs/daemon-analysis.md §9). 60 GB at 10 % needs about
// 6 GB, so against a 1 GB budget the run has to make several passes and
// still go through.
func TestLargeRecoverySetIsSplitRatherThanRefused(t *testing.T) {
	tok, err := token.New(60_000_000_000, 375, "mkv", 10)
	if err != nil {
		t.Fatal(err)
	}
	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery),
		par2.DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}

	const budget = 1_000_000_000
	n, err := blocksPerPass(geo, Options{
		PAR2Budget: budget,
		Reopen:     func() (io.ReadCloser, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("a 6 GB set against a 1 GB budget was refused: %v", err)
	}
	if n < 1 || n >= geo.ParityBlocks {
		t.Fatalf("%d blocks per pass out of %d — that is not a split",
			n, geo.ParityBlocks)
	}
	if got := int64(n) * int64(geo.Par2BlockLen); got > budget {
		t.Errorf("a pass holds %d bytes, the budget is %d", got, budget)
	}
}

// A set that fits needs no split, and no way to reopen the source.
func TestSetThatFitsStaysOnePass(t *testing.T) {
	tok, err := token.New(1_000_000_000, 375, "mkv", 10)
	if err != nil {
		t.Fatal(err)
	}
	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery),
		par2.DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	n, err := blocksPerPass(geo, Options{PAR2Budget: 4_000_000_000})
	if err != nil {
		t.Fatalf("1 GB at 10 %% against a 4 GB budget: %v", err)
	}
	if n != geo.ParityBlocks {
		t.Errorf("%d blocks per pass, expected all %d", n, geo.ParityBlocks)
	}
}

// Without a bound nothing is split — that is what every run did before the
// budget existed, and what a machine with plenty of memory keeps doing.
func TestNoBudgetMeansOnePass(t *testing.T) {
	tok, err := token.New(60_000_000_000, 375, "mkv", 10)
	if err != nil {
		t.Fatal(err)
	}
	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery),
		par2.DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	n, err := blocksPerPass(geo, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if n != geo.ParityBlocks {
		t.Errorf("%d blocks per pass, expected all %d", n, geo.ParityBlocks)
	}
}

// MemoryBudget never exceeds the configured bound, whatever the machine
// reports as free.
func TestMemoryBudgetStaysUnderTheBound(t *testing.T) {
	const bound = 2_000_000_000
	if got := MemoryBudget(bound); got > bound {
		t.Errorf("budget %d exceeds the bound %d", got, bound)
	}
}
