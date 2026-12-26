package health

import (
	"context"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/token"
)

// A PAR2 article is not a recovery block: the index file carries none, and a
// recovery packet is longer than an article, so it spans several. Counting
// lost articles as lost recovery blocks shrinks the cushion for nothing.
func TestTheCushionCountsBlocks(t *testing.T) {
	tok, err := token.New(4_000_000, 128, "mkv", 50)
	if err != nil {
		t.Fatal(err)
	}
	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery), par2.DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	layout := geo.PostedLayout(tok.ArticleName(), tok.BlockLen())
	if len(layout) < 2 || !strings.HasSuffix(layout[1].Name, ".vol00+01.par2") {
		t.Fatalf("unexpected layout %+v", layout)
	}
	index, vol0 := layout[0], layout[1]
	if vol0.Parts < 2 {
		t.Fatalf("vol00+01 takes %d articles; the test needs a block spanning several", vol0.Parts)
	}

	check := func(t *testing.T, lost map[uint64]bool) Report {
		t.Helper()
		var ids []string
		for i := uint64(0); i < uint64(tok.NSeg()); i++ {
			ids = append(ids, tok.SegmentID(i, 0))
		}
		for j := uint64(0); j < uint64(geo.PostedParts(tok.ArticleName(), tok.BlockLen())); j++ {
			if !lost[j] {
				ids = append(ids, tok.PAR2ID(j, 0))
			}
		}
		srv, err := nntptest.Start(ids...)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { srv.Close() })
		// Only the counting is under test; the articles carry no bodies.
		rep, err := Check(context.Background(), Options{Token: tok, Workers: 2, Dial: srv.Dial, Sample: -1})
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}

	t.Run("the index file carries no recovery block", func(t *testing.T) {
		lost := map[uint64]bool{}
		for j := 0; j < index.Parts; j++ {
			lost[uint64(j)] = true
		}
		rep := check(t, lost)
		if rep.LostRecovery != index.Parts {
			t.Errorf("LostRecovery = %d articles, expected %d", rep.LostRecovery, index.Parts)
		}
		if rep.LostRecoveryBlocks != 0 {
			t.Errorf("LostRecoveryBlocks = %d, expected 0", rep.LostRecoveryBlocks)
		}
	})

	t.Run("all articles of vol00+01 lose one block", func(t *testing.T) {
		lost := map[uint64]bool{}
		for k := 0; k < vol0.Parts; k++ {
			lost[uint64(index.Parts+k)] = true
		}
		rep := check(t, lost)
		if rep.LostRecovery != vol0.Parts {
			t.Errorf("LostRecovery = %d articles, expected %d", rep.LostRecovery, vol0.Parts)
		}
		if rep.LostRecoveryBlocks != 1 {
			t.Errorf("LostRecoveryBlocks = %d, expected 1 — vol00+01 carries one block",
				rep.LostRecoveryBlocks)
		}
	})
}

func TestRepairableComparesBlocksWithBlocks(t *testing.T) {
	for _, c := range []struct {
		name string
		rep  Report
		want bool
	}{
		// Three articles of one recovery block are gone: one block of four is
		// lost, three remain — enough for three lost data blocks.
		{"articles overcount", Report{LostBlocks: 3, RecoveryBlocks: 4,
			LostRecovery: 3, LostRecoveryBlocks: 1}, true},
		// One article straddles two recovery packets and takes both with it.
		{"articles undercount", Report{LostBlocks: 3, RecoveryBlocks: 4,
			LostRecovery: 1, LostRecoveryBlocks: 2}, false},
		{"exactly enough", Report{LostBlocks: 2, RecoveryBlocks: 4,
			LostRecovery: 5, LostRecoveryBlocks: 2}, true},
		{"nothing lost", Report{}, true},
	} {
		if got := c.rep.Repairable(); got != c.want {
			t.Errorf("%s: Repairable() = %v, expected %v", c.name, got, c.want)
		}
	}
}

// With 4097 segments at the default target, M is 2 but segments/NBlocks is
// 1: segments 2 and 3 share data block 1 and are one lost block, not two.
func TestLostSegmentsMapToBlocksByTheGeometry(t *testing.T) {
	tok, err := token.New(4096*131072+1000, 128, "mkv", 1)
	if err != nil {
		t.Fatal(err)
	}
	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery), par2.DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	if tok.NSeg() != 4097 || geo.M != 2 {
		t.Fatalf("NSeg=%d M=%d, the test needs 4097 segments at M=2", tok.NSeg(), geo.M)
	}
	var ids []string
	for i := uint64(0); i < uint64(tok.NSeg()); i++ {
		if i != 2 && i != 3 {
			ids = append(ids, tok.SegmentID(i, 0))
		}
	}
	for j := uint64(0); j < uint64(geo.PostedParts(tok.ArticleName(), tok.BlockLen())); j++ {
		ids = append(ids, tok.PAR2ID(j, 0))
	}
	srv, err := nntptest.Start(ids...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	// Only the counting is under test; the articles carry no bodies.
	rep, err := Check(context.Background(), Options{Token: tok, Workers: 4, Dial: srv.Dial, Sample: -1})
	if err != nil {
		t.Fatal(err)
	}
	if rep.LostBlocks != 1 {
		t.Errorf("LostBlocks = %d, expected 1 — segments 2 and 3 lie in data block 1", rep.LostBlocks)
	}
}
