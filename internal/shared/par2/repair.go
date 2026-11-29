package par2

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"sort"

	"github.com/akalin/gopar/gf2p16"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// Repair reconstructs data blocks that are gone, from the recovery blocks
// that are still there. It is the other half of the encoder: without it a
// PAR2 set is an insurance that never pays out.
//
// The encoder accumulates, for every recovery block with exponent r,
//
//	R_r = Σ_i (c_i)^r · D_i
//
// over all data blocks D_i, with c_i the i-th PAR2 constant (Spec §7.2).
// Moving the blocks that are still present to the left-hand side leaves one
// equation per recovery block in the missing blocks alone. With as many
// equations as gaps, the coefficient matrix is square and — because the
// constants are distinct powers of a generator — invertible, which is the
// property the whole scheme rests on.
//
// Arithmetic is GF(2^16), so subtraction and addition are the same
// operation; there is no separate "move to the other side".
//
// have maps index → block for every data block still present, recovery maps
// exponent → block, and missing names the indices to reconstruct. The
// result maps index → reconstructed block.
func Repair(nBlocks, blockLen int, have, recovery map[int][]byte, missing []int) (map[int][]byte, error) {
	if len(missing) == 0 {
		return map[int][]byte{}, nil
	}
	if len(recovery) < len(missing) {
		return nil, errors.New(i18n.Tf("%d blocks are missing, only %d recovery blocks are left",
			len(missing), len(recovery)))
	}
	// Every block not named missing has to be present. A gap nobody
	// declared would go into the arithmetic as a block of zeros, and the
	// result would look like a clean reconstruction while being wrong.
	if len(have)+len(missing) != nBlocks {
		return nil, errors.New(i18n.Tf("%d blocks present plus %d missing is not the %d of the set",
			len(have), len(missing), nBlocks))
	}
	for _, i := range missing {
		if i < 0 || i >= nBlocks {
			return nil, errors.New(i18n.Tf("block %d lies outside the %d of the set", i, nBlocks))
		}
		if _, both := have[i]; both {
			return nil, errors.New(i18n.Tf("block %d counts as both present and missing", i))
		}
	}
	for i, b := range have {
		if i < 0 || i >= nBlocks {
			return nil, errors.New(i18n.Tf("block %d lies outside the %d of the set", i, nBlocks))
		}
		if len(b) != blockLen {
			return nil, errors.New(i18n.Tf("block %d is %d bytes, expected %d", i, len(b), blockLen))
		}
	}

	consts, err := par2Constants(nBlocks)
	if err != nil {
		return nil, err
	}

	// Which recovery blocks get used is a free choice; sorting makes it a
	// reproducible one, so a repair run twice gives the same arithmetic.
	exps := make([]int, 0, len(recovery))
	for r := range recovery {
		exps = append(exps, r)
	}
	sort.Ints(exps)
	exps = exps[:len(missing)]
	for _, r := range exps {
		if len(recovery[r]) != blockLen {
			return nil, errors.New(i18n.Tf("recovery block %d is %d bytes, expected %d",
				r, len(recovery[r]), blockLen))
		}
	}

	// The right-hand side: the recovery block minus everything the blocks
	// still present contributed to it.
	rhs := make([][]byte, len(exps))
	for m, r := range exps {
		row := make([]byte, blockLen)
		copy(row, recovery[r])
		for i, block := range have {
			gf2p16.MulAndAddByteSliceLE(consts[i].Pow(uint32(r)), block, row)
		}
		rhs[m] = row
	}

	coeff := gf2p16.NewMatrixFromFunction(len(exps), len(missing),
		func(m, n int) gf2p16.T { return consts[missing[n]].Pow(uint32(exps[m])) })
	inv, err := coeff.Inverse()
	if err != nil {
		// Distinct constants make this unreachable for a well-formed set;
		// a duplicate index in missing would be the way to get here.
		return nil, errors.New(i18n.Tf("recovery matrix not invertible: %v", err))
	}

	out := make(map[int][]byte, len(missing))
	for n, idx := range missing {
		block := make([]byte, blockLen)
		for m := range exps {
			gf2p16.MulAndAddByteSliceLE(inv.At(n, m), rhs[m], block)
		}
		out[idx] = block
	}
	return out, nil
}

// ------------------------------------------------------------------ Reading

// Inventory is what a PAR2 set says about itself: how the data was cut, how
// many blocks it had, and which recovery blocks the set carries.
//
// Reading this back matters because a repair works from what is left, not
// from what was planned — the recovery blocks come out of Usenet, one
// article at a time, and which of them are still there is only known after
// fetching. It also lets a set from another tool be read, which is how the
// arithmetic in Repair gets checked against par2cmdline rather than against
// our own encoder.
type Inventory struct {
	BlockLen int            // slice size from the Main packet
	NBlocks  int            // data blocks, from the IFSC checksums
	Recovery map[int][]byte // exponent → recovery block
}

// ReadInventory reads what a PAR2 stream says about itself. It scans for
// packet headers instead of walking the stream strictly front to back,
// because the stream it is given usually came out of Usenet with articles
// missing — and a hole falls in the middle of a packet, not neatly between
// two. A strict reader would stop at the first one and report nothing
// behind it, including recovery blocks that are perfectly intact.
//
// Every packet is accepted only if its MD5 matches, which is what makes the
// scan safe: the magic string can appear inside recovery data by chance,
// but a 16-byte checksum over the packet will not.
//
// Repeated packets (the index sets repeat deliberately) are read once, and
// unknown types are skipped, as the specification requires of any reader.
func ReadInventory(stream []byte) (Inventory, error) {
	inv := Inventory{Recovery: map[int][]byte{}}

	for off := 0; off+64 <= len(stream); {
		rel := bytes.Index(stream[off:], packetMagic)
		if rel < 0 {
			break
		}
		off += rel

		pkt, ok := packetAt(stream, off)
		if !ok {
			// Not a packet after all, or a damaged one — keep looking from
			// just after this magic, so a real header right behind it is
			// still found.
			off += len(packetMagic)
			continue
		}
		body := pkt[64:]

		switch string(pkt[48:64]) {
		case typeMain:
			if len(body) >= 8 && inv.BlockLen == 0 {
				inv.BlockLen = int(binary.LittleEndian.Uint64(body[0:8]))
			}
		case typeIFSC:
			// 16 bytes of file ID, then 20 bytes per block: MD5 and CRC32.
			if len(body) >= 16 && (len(body)-16)%20 == 0 {
				if n := (len(body) - 16) / 20; n > inv.NBlocks {
					inv.NBlocks = n
				}
			}
		case typeRecvSlic:
			if len(body) >= 4 {
				exp := int(binary.LittleEndian.Uint32(body[0:4]))
				if _, dup := inv.Recovery[exp]; !dup {
					inv.Recovery[exp] = body[4:]
				}
			}
		}
		off += len(pkt)
	}

	if inv.BlockLen == 0 {
		return Inventory{}, errors.New(i18n.T("no Main packet, block size unknown"))
	}
	if inv.NBlocks == 0 {
		return Inventory{}, errors.New(i18n.T("no IFSC packet, block count unknown"))
	}
	return inv, nil
}

// packetAt reads the packet starting at off and vouches for it with its
// checksum. The MD5 in the header covers everything from offset 32 on —
// recovery set ID, type and body.
func packetAt(stream []byte, off int) ([]byte, bool) {
	if off+64 > len(stream) {
		return nil, false
	}
	length := int(binary.LittleEndian.Uint64(stream[off+8 : off+16]))
	if length < 64 || length%4 != 0 || off+length > len(stream) {
		return nil, false
	}
	pkt := stream[off : off+length]
	sum := md5.Sum(pkt[32:])
	return pkt, bytes.Equal(sum[:], pkt[16:32])
}
