package par2

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// LegacyFile is one of the files the stream splits into.
type LegacyFile struct {
	Name string
	Data []byte
}

// SplitOrdered returns the same split as SplitForLegacy, but in the order
// the files are posted: the index file first, then the volumes with
// ascending block index.
func SplitOrdered(stream []byte, baseName string) ([]LegacyFile, error) {
	index, recovery, err := splitPackets(stream)
	if err != nil {
		return nil, err
	}
	if len(index) == 0 {
		return nil, errors.New(i18n.T("no index set in the stream"))
	}
	out := []LegacyFile{{Name: baseName + ".par2", Data: index}}
	for start, count := 0, 1; start < len(recovery); {
		if start+count > len(recovery) {
			count = len(recovery) - start
		}
		var buf bytes.Buffer
		buf.Write(index)
		for _, pkt := range recovery[start : start+count] {
			buf.Write(pkt)
		}
		out = append(out, LegacyFile{
			Name: fmt.Sprintf("%s.vol%02d+%02d.par2", baseName, start, count),
			Data: buf.Bytes(),
		})
		start += count
		count *= 2
	}
	return out, nil
}

// SplitForLegacy splits the posted PAR2 stream into the files classic PAR2
// tools expect.
//
// Background: the stream is scannable packet by packet without gaps and
// carries everything needed for recovery. But tools like gopar insist on the
// PAR2 specification's file naming convention — a plain `.par2` file is an
// *index* file and must not contain recovery packets; those live in
// `.volXX+YY.par2`. Store the stream as a single file and verification fails
// with "recovery packets found in index file".
//
// This affects only the legacy export (US3 spec §8.7). The posted stream
// itself is unchanged: the split happens only when writing, and consists
// entirely of copying already-finished packets around.
func SplitForLegacy(stream []byte, baseName string) (map[string][]byte, error) {
	index, recovery, err := splitPackets(stream)
	if err != nil {
		return nil, err
	}
	if len(index) == 0 {
		return nil, errors.New(i18n.T("no index set in the stream"))
	}

	out := map[string][]byte{
		baseName + ".par2": index, // index file: deliberately without recovery packets
	}

	// Exponential split like par2cmdline: 1, 2, 4, 8, 16, … blocks.
	for start, count := 0, 1; start < len(recovery); {
		if start+count > len(recovery) {
			count = len(recovery) - start
		}
		var buf bytes.Buffer
		buf.Write(index)
		for _, pkt := range recovery[start : start+count] {
			buf.Write(pkt)
		}
		out[fmt.Sprintf("%s.vol%02d+%02d.par2", baseName, start, count)] = buf.Bytes()
		start += count
		count *= 2
	}
	return out, nil
}

// splitPackets separates the stream into the (first) index set and the
// recovery slice packets in exponent order.
func splitPackets(stream []byte) (index []byte, recovery [][]byte, err error) {
	var idx bytes.Buffer
	seen := map[uint32]bool{}
	indexDone := false

	for off := 0; off < len(stream); {
		if off+64 > len(stream) || !bytes.Equal(stream[off:off+8], packetMagic) {
			return nil, nil, errors.New(i18n.Tf("offset %d: not a PAR2 packet", off))
		}
		length := int(binary.LittleEndian.Uint64(stream[off+8 : off+16]))
		if length < 64 || length%4 != 0 || off+length > len(stream) {
			return nil, nil, errors.New(i18n.Tf("offset %d: implausible length %d", off, length))
		}
		pkt := stream[off : off+length]
		typ := string(pkt[48:64])

		if typ == typeRecvSlic {
			exp := binary.LittleEndian.Uint32(pkt[64:68])
			if !seen[exp] {
				seen[exp] = true
				recovery = append(recovery, pkt)
			}
			indexDone = true
		} else if !indexDone {
			// Keep only the first index set; the repeats in the stream serve
			// posting resilience, not the export.
			idx.Write(pkt)
		}
		off += length
	}
	return idx.Bytes(), recovery, nil
}

// PostedFile describes one of the files the PAR2 stream splits into when
// posted — computed ahead of time, without having generated the stream.
type PostedFile struct {
	Name  string
	Size  int64
	Parts int // articles it splits into
}

// PostedLayout derives, from the geometry alone, which files result and how
// many articles they take up. baseName is the name of the **protected**
// file — the PAR2 files are named after it, and the file description packet
// also carries this name. Confusing the two produces a set that refers to a
// file nobody has.
func (g Geometry) PostedLayout(baseName string, blockLen int) []PostedFile {
	indexLen := g.IndexLenFor(baseName)
	recvLen := g.RecvLen()
	parts := func(n int64) int { return int((n + int64(blockLen) - 1) / int64(blockLen)) }

	out := []PostedFile{{Name: baseName + ".par2", Size: indexLen, Parts: parts(indexLen)}}
	for start, count := 0, 1; start < g.ParityBlocks; {
		if start+count > g.ParityBlocks {
			count = g.ParityBlocks - start
		}
		size := indexLen + int64(count)*recvLen
		out = append(out, PostedFile{
			Name: fmt.Sprintf("%s.vol%02d+%02d.par2", baseName, start, count),
			Size: size, Parts: parts(size),
		})
		start += count
		count *= 2
	}
	return out
}

// PostedParts is the total number of PAR2 articles.
func (g Geometry) PostedParts(baseName string, blockLen int) int {
	n := 0
	for _, f := range g.PostedLayout(baseName, blockLen) {
		n += f.Parts
	}
	return n
}

// LostRecoveryBlocks counts the recovery blocks that the lost PAR2 articles
// (indexes in posting order, as PostedLayout numbers them) take with them.
// The index file carries none; a recovery packet is longer than an article,
// so it spans several, and one article can touch two packets. A packet is
// gone as soon as any of its bytes is: a client discards it on its checksum.
func (g Geometry) LostRecoveryBlocks(baseName string, blockLen int, lost []uint64) int {
	if len(lost) == 0 {
		return 0
	}
	gone := make(map[uint64]bool, len(lost))
	for _, j := range lost {
		gone[j] = true
	}
	indexLen, recvLen, bl := g.IndexLenFor(baseName), g.RecvLen(), int64(blockLen)
	blocks := map[int64]bool{}
	var article uint64
	first := int64(0) // recovery block index of the file's first packet
	for i, f := range g.PostedLayout(baseName, blockLen) {
		count := int64(0)
		if i > 0 {
			count = (f.Size - indexLen) / recvLen
		}
		for k := int64(0); k < int64(f.Parts); k, article = k+1, article+1 {
			if !gone[article] || count == 0 {
				continue
			}
			lo, hi := k*bl, min((k+1)*bl, f.Size) // [lo, hi)
			if hi <= indexLen {
				continue
			}
			from := max(lo-indexLen, 0) / recvLen
			to := (hi - 1 - indexLen) / recvLen
			for p := from; p <= to && p < count; p++ {
				blocks[first+p] = true
			}
		}
		first += count
	}
	return len(blocks)
}

// LostDataBlocks counts the data blocks the lost posting segments fall into.
// One block spans exactly M segments (Spec §7.1); segments/NBlocks is not M
// whenever NBlocks rounds up, and dividing by it misplaces the losses.
func (g Geometry) LostDataBlocks(lost []uint64) int {
	if g.M < 1 || g.BlockLen < 1 {
		return 0
	}
	nSeg := uint64(ceilDiv(g.ZipSize, int64(g.BlockLen)))
	blocks := map[uint64]bool{}
	for _, i := range lost {
		if i < nSeg {
			blocks[i/uint64(g.M)] = true
		}
	}
	return len(blocks)
}
