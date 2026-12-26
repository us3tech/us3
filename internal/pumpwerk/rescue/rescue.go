// Package rescue rebuilds parts of an upload that are gone from Usenet,
// using the PAR2 set that went out with it.
//
// This is the case the source file cannot cover: as long as it exists, a
// lost segment needs no arithmetic at all — the ZIP stream is reproducible
// from source and token, and the segment is simply posted again (Spec §6).
// Only once the source is gone does the recovery set have to carry the
// loss.
//
// The price is steep and unavoidable: Reed-Solomon needs every block that
// is still there to compute the ones that aren't, so a rescue fetches
// practically the whole upload back out of Usenet — tens of gigabytes to
// recover a few megabytes. That is the nature of the code, not a
// shortcoming here, and it is why a rescue is a deliberate act rather than
// something the service does on its own.
package rescue

import (
	"context"
	"errors"
	"fmt"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
)

// Segments rebuilds the named segments and returns them by index, each cut
// to the length it has in the stream.
//
// Segments and PAR2 blocks are not the same cut: a PAR2 block spans M
// segments (Spec §7.1). One segment missing therefore costs a whole PAR2
// block of recovery capacity — the block cannot be assembled, so it counts
// as lost even though most of it is still there.
func Segments(ctx context.Context, src *source.Source, tok token.Token,
	missing []int) (map[int][]byte, error) {

	return segments(ctx, src, tok, missing, par2.DefaultTargetBlocks)
}

// segments takes targetBlocks as a parameter for one reason: M > 1 — more
// than one segment per PAR2 block — only starts above about 536 MB with the
// fixed value, so a test of realistic size would be unrunnable. par2's
// NewGeometry is parametrized for the same reason.
func segments(ctx context.Context, src *source.Source, tok token.Token,
	missing []int, targetBlocks int) (map[int][]byte, error) {

	if len(missing) == 0 {
		return map[int][]byte{}, nil
	}
	if tok.Recovery == 0 {
		return nil, errors.New(i18n.T("the upload has no PAR2 set"))
	}
	blockLen := tok.BlockLen()
	zipSize := tok.StreamSize()
	nSeg := int(tok.NSeg())

	geo, err := par2.NewGeometry(zipSize, blockLen, int(tok.Recovery), targetBlocks)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("PAR2 geometry"), err)
	}
	perBlock := geo.Par2BlockLen / blockLen // segments per PAR2 block

	gone := map[int]bool{}
	for _, i := range missing {
		if i < 0 || i >= nSeg {
			return nil, errors.New(i18n.Tf("segment %d lies outside the %d of the upload", i, nSeg))
		}
		gone[i] = true
	}

	// A PAR2 block can only be assembled if every segment in it is there.
	lost := map[int]bool{}
	for i := range gone {
		lost[i/perBlock] = true
	}

	have := make(map[int][]byte, geo.NBlocks-len(lost))
	for b := 0; b < geo.NBlocks; b++ {
		if lost[b] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		block := make([]byte, geo.Par2BlockLen)
		for k := 0; k < perBlock; k++ {
			i := b*perBlock + k
			if i >= nSeg {
				break // the tail of the last block is zero padding
			}
			data, _, err := src.Get(source.Segment, uint64(i))
			if err != nil {
				// Another gap, one the caller didn't know about. Naming it
				// beats rebuilding from a block that is quietly wrong.
				return nil, fmt.Errorf("%s: %w",
					i18n.Tf("segment %d is missing as well", i), err)
			}
			copy(block[k*blockLen:], data)
		}
		have[b] = block
	}

	inv, err := readPAR2(ctx, src, tok, targetBlocks)
	if err != nil {
		return nil, err
	}
	if inv.BlockLen != geo.Par2BlockLen || inv.NBlocks != geo.NBlocks {
		return nil, errors.New(i18n.Tf(
			"the PAR2 set describes %d blocks of %d bytes, the token says %d of %d",
			inv.NBlocks, inv.BlockLen, geo.NBlocks, geo.Par2BlockLen))
	}

	lostList := make([]int, 0, len(lost))
	for b := range lost {
		lostList = append(lostList, b)
	}
	rebuilt, err := par2.Repair(geo.NBlocks, geo.Par2BlockLen, have, inv.Recovery, lostList)
	if err != nil {
		return nil, err
	}

	out := make(map[int][]byte, len(missing))
	for _, i := range missing {
		block := rebuilt[i/perBlock]
		off := (i % perBlock) * blockLen
		end := min(off+blockLen, int64ToInt(zipSize-int64(i/perBlock)*int64(geo.Par2BlockLen)))
		out[i] = block[off:end]
	}
	return out, nil
}

// readPAR2 fetches the set's articles and reads what it says about itself.
// Articles that are gone leave holes; par2.ReadInventory scans past them
// and keeps what is intact, so a partially eaten set still contributes
// every recovery block that survived.
func readPAR2(ctx context.Context, src *source.Source, tok token.Token,
	targetBlocks int) (par2.Inventory, error) {

	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery),
		targetBlocks)
	if err != nil {
		return par2.Inventory{}, fmt.Errorf("%s: %w", i18n.T("PAR2 geometry"), err)
	}
	parts := geo.PostedParts(tok.ArticleName(), tok.BlockLen())

	var stream []byte
	for j := 0; j < parts; j++ {
		if err := ctx.Err(); err != nil {
			return par2.Inventory{}, err
		}
		data, _, err := src.Get(source.PAR2, uint64(j))
		if err != nil {
			// A hole, deliberately kept as a hole: the offsets of
			// everything behind it have to stay where they are, or the
			// scan would find no further packet headers.
			stream = append(stream, make([]byte, tok.BlockLen())...)
			continue
		}
		stream = append(stream, data...)
	}
	return par2.ReadInventory(stream)
}

func int64ToInt(v int64) int {
	if v > int64(int(^uint(0)>>1)) {
		return int(^uint(0) >> 1)
	}
	return int(v)
}
