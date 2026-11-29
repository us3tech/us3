// Package par2 is a spike, not production code. It exists to demonstrate the
// claims US3 section 7 and the PAR2 research build on:
//
//   - Recovery blocks can be accumulated incrementally as the stream passes
//     through — without buffering the source and without seeking backward.
//   - The result matches a batch encoding over the PAR2 Vandermonde matrix.
//   - The recovery set ID is fixed after 16 KiB, which is what makes
//     one-pass encoding possible at all.
//   - The closed-form size formula predicts the actual output exactly.
//
// What the spike does NOT do: build the ZIP container, encrypt, post, or
// repair. Here the input stream is simply a byte stream.
package par2

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"hash"
	"hash/crc32"
	"runtime"
	"sync"

	"github.com/akalin/gopar/gf2p16"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// Conventions from US3 spec section 7.
const (
	DefaultTargetBlocks = 4096 // §7.1 — caps nBlocks and thus the compute cost
	IndexGroupSize      = 64   // §7.3 — one index set ahead of every 64 recovery packets
	// DefaultFileName applies when no name was set. In production the name
	// comes from the token, so it matches the yEnc name — otherwise the
	// PAR2 set would describe a file that exists under no such name.
	DefaultFileName = "stream.zip"
	CreatorID       = "us3" // §7.3
	MaxDataBlocks   = 32768 // number of valid GF(2^16) constants
)

// ---------------------------------------------------------------- Geometry

// Geometry is spec section 7.1, one to one.
type Geometry struct {
	ZipSize      int64
	BlockLen     int
	M            int
	Par2BlockLen int
	NBlocks      int
	ParityBlocks int
}

func ceilDiv(a, b int64) int64 { return (a + b - 1) / b }

// NewGeometry computes the block geometry. The spec fixes targetBlocks at
// DefaultTargetBlocks; it's parametrized here only so the test can reach the
// M > 1 case with small files.
func NewGeometry(zipSize int64, blockLen, recoveryPct, targetBlocks int) (Geometry, error) {
	if zipSize <= 0 || blockLen <= 0 || targetBlocks <= 0 {
		return Geometry{}, errors.New(i18n.T("invalid parameters"))
	}
	m := ceilDiv(zipSize, int64(targetBlocks)*int64(blockLen))
	if m < 1 {
		m = 1
	}
	par2BlockLen := m * int64(blockLen)
	nBlocks := ceilDiv(zipSize, par2BlockLen)
	if nBlocks > MaxDataBlocks {
		return Geometry{}, errors.New(i18n.Tf("nBlocks %d exceeds the PAR2 limit %d", nBlocks, MaxDataBlocks))
	}
	return Geometry{
		ZipSize:      zipSize,
		BlockLen:     blockLen,
		M:            int(m),
		Par2BlockLen: int(par2BlockLen),
		NBlocks:      int(nBlocks),
		ParityBlocks: int(ceilDiv(int64(recoveryPct)*nBlocks, 100)),
	}, nil
}

// The lengths from spec section 7.4. IndexLen is for a 10-byte file name
// (padded to 12); IndexLenFor works with any name length. TestSizeFormula
// checks both against the real serialization.
func (g Geometry) IndexLen() int64 { return g.IndexLenFor(DefaultFileName) }

func (g Geometry) IndexLenFor(name string) int64 {
	padded := (len(name) + 3) / 4 * 4
	return 360 + int64(padded) + 20*int64(g.NBlocks)
}
func (g Geometry) RecvLen() int64 { return 68 + int64(g.Par2BlockLen) }
func (g Geometry) NGroups() int64 { return ceilDiv(int64(g.ParityBlocks), IndexGroupSize) }

func (g Geometry) Par2Size() int64 { return g.Par2SizeFor(DefaultFileName) }

func (g Geometry) Par2SizeFor(name string) int64 {
	return (g.NGroups()+1)*g.IndexLenFor(name) + int64(g.ParityBlocks)*g.RecvLen()
}

func (g Geometry) NPar2Seg() int64 { return ceilDiv(g.Par2Size(), int64(g.BlockLen)) }

func (g Geometry) NPar2SegFor(name string) int64 {
	return ceilDiv(g.Par2SizeFor(name), int64(g.BlockLen))
}

// --------------------------------------------------------------- Constants

// par2Constants returns the first n powers of two of order 65535 — exactly
// the constant sequence from the PAR2 specification (2, 4, 16, 128, 256, ...).
func par2Constants(n int) ([]gf2p16.T, error) {
	if n > MaxDataBlocks {
		return nil, errors.New(i18n.Tf("only %d constants exist, %d requested", MaxDataBlocks, n))
	}
	out := make([]gf2p16.T, 0, n)
	for i := 0; len(out) < n; i++ {
		if i%3 == 0 || i%5 == 0 || i%17 == 0 || i%257 == 0 {
			continue
		}
		out = append(out, gf2p16.T(2).Pow(uint32(i)))
	}
	return out, nil
}

// ----------------------------------------------------------------- Packets

var (
	packetMagic  = []byte("PAR2\x00PKT")
	typeMain     = "PAR 2.0\x00Main\x00\x00\x00\x00"
	typeFileDesc = "PAR 2.0\x00FileDesc"
	typeIFSC     = "PAR 2.0\x00IFSC\x00\x00\x00\x00"
	typeRecvSlic = "PAR 2.0\x00RecvSlic"
	typeCreator  = "PAR 2.0\x00Creator\x00"
)

func pad4(b []byte) []byte {
	if n := len(b) % 4; n != 0 {
		return append(b, make([]byte, 4-n)...)
	}
	return b
}

// packet builds a PAR2 packet: a 64-byte header plus body. The packet MD5
// covers recovery set ID, type and body — everything from offset 32 on.
func packet(setID [16]byte, typ string, body []byte) []byte {
	out := make([]byte, 64, 64+len(body))
	copy(out[0:8], packetMagic)
	binary.LittleEndian.PutUint64(out[8:16], uint64(64+len(body)))
	copy(out[32:48], setID[:])
	copy(out[48:64], typ)
	out = append(out, body...)
	sum := md5.Sum(out[32:])
	copy(out[16:32], sum[:])
	return out
}

func fileID(md5_16k [16]byte, size int64, name string) [16]byte {
	var b bytes.Buffer
	b.Write(md5_16k[:])
	binary.Write(&b, binary.LittleEndian, uint64(size))
	b.WriteString(name)
	return md5.Sum(b.Bytes())
}

func mainBody(sliceSize int64, fid [16]byte) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, uint64(sliceSize))
	binary.Write(&b, binary.LittleEndian, uint32(1)) // exactly one file
	b.Write(fid[:])
	return b.Bytes()
}

// ------------------------------------------------------------------ Encoder

// Encoder takes the stream through Write and accumulates the recovery
// blocks as it goes. It never holds more than one PAR2 block of the source.
type Encoder struct {
	geo      Geometry
	fileName string
	consts   []gf2p16.T

	recovery [][]byte // the group's blocks — the dominant memory cost
	rng      Range    // which of the geometry's recovery blocks this encoder holds
	block    []byte   // exactly one PAR2 block of buffer
	fill     int
	blockIdx int

	sliceMD5 [][16]byte
	sliceCRC []uint32

	full    hash.Hash
	head16k []byte
	written int64
	workers int

	closed bool
}

// Range is the half-open interval [From, To) of recovery blocks an encoder
// computes. The zero value is not usable — use fullRange.
type Range struct{ From, To int }

func (r Range) len() int { return r.To - r.From }

func NewEncoder(geo Geometry) (*Encoder, error) {
	return NewEncoderNamed(geo, DefaultFileName)
}

// NewEncoderNamed sets the file name the PAR2 set refers to.
func NewEncoderNamed(geo Geometry, fileName string) (*Encoder, error) {
	return NewEncoderRange(geo, fileName, Range{0, geo.ParityBlocks})
}

// NewEncoderRange builds an encoder that holds only part of the recovery
// set. Its memory is `Range.len() × Par2BlockLen` instead of the whole
// `Recovery% × ZipSize`, which is what lets a run split a set too large for
// memory across several passes over the source — the stream is
// reproducible byte for byte (Spec §6), so every pass sees the same data
// blocks and only accumulates into its own slice.
//
// Concatenating the groups' streams in order gives exactly the stream a
// single-pass encoder would produce (TestGroupedEncodingEqualsSinglePass),
// whatever the group boundaries are: the index sets are placed by the
// block's position in the whole set, so they land at the same offsets no
// matter how the passes are cut. That lets the group size follow the
// memory budget rather than the other way round.
func NewEncoderRange(geo Geometry, fileName string, rng Range) (*Encoder, error) {
	if fileName == "" {
		return nil, errors.New(i18n.T("file name missing"))
	}
	if rng.From < 0 || rng.To > geo.ParityBlocks || rng.len() <= 0 {
		return nil, errors.New(i18n.Tf("group %d..%d lies outside the %d recovery blocks",
			rng.From, rng.To, geo.ParityBlocks))
	}
	consts, err := par2Constants(geo.NBlocks)
	if err != nil {
		return nil, err
	}
	rec := make([][]byte, rng.len())
	for i := range rec {
		rec[i] = make([]byte, geo.Par2BlockLen)
	}
	return &Encoder{
		geo:      geo,
		fileName: fileName,
		consts:   consts,
		recovery: rec,
		rng:      rng,
		block:    make([]byte, geo.Par2BlockLen),
		sliceMD5: make([][16]byte, 0, geo.NBlocks),
		sliceCRC: make([]uint32, 0, geo.NBlocks),
		full:     md5.New(),
		head16k:  make([]byte, 0, 16384),
		workers:  runtime.NumCPU(),
	}, nil
}

func (e *Encoder) Write(p []byte) (int, error) {
	if e.closed {
		return 0, errors.New(i18n.T("encoder is closed"))
	}
	n := len(p)
	e.full.Write(p)
	if len(e.head16k) < 16384 {
		e.head16k = append(e.head16k, p[:min(len(p), 16384-len(e.head16k))]...)
	}
	e.written += int64(n)

	for len(p) > 0 {
		c := copy(e.block[e.fill:], p)
		e.fill += c
		p = p[c:]
		if e.fill == len(e.block) {
			e.flushBlock()
		}
	}
	return n, nil
}

// flushBlock is the mathematical core: a data block is multiplied by const^r
// and added into every recovery block. The buffer is then reused — nothing
// from the source is kept around.
//
// The loop over r runs across all cores: the targets are disjoint, so no
// lock is needed. TestLeverageComparison measures a factor of 5.8 on ten
// cores; the order of additions doesn't change, so the result stays
// bit-identical (TestIncrementalEqualsBatch).
func (e *Encoder) flushBlock() {
	// PAR2 hashes the full, zero-padded block, not just the data bytes.
	for i := e.fill; i < len(e.block); i++ {
		e.block[i] = 0
	}
	e.sliceMD5 = append(e.sliceMD5, md5.Sum(e.block))
	e.sliceCRC = append(e.sliceCRC, crc32.ChecksumIEEE(e.block))

	c := e.consts[e.blockIdx]
	span := (len(e.recovery) + e.workers - 1) / e.workers

	var wg sync.WaitGroup
	for start := 0; start < len(e.recovery); start += span {
		end := min(start+span, len(e.recovery))
		wg.Add(1)
		go func(start, end int) {
			defer wg.Done()
			// Compute c^(rng.From+start) once, then keep multiplying
			// incrementally within this section. The exponent is the block's
			// position in the whole recovery set, not in this group —
			// otherwise a group would compute the first group's blocks again.
			coef := c.Pow(uint32(e.rng.From + start))
			for r := start; r < end; r++ {
				gf2p16.MulAndAddByteSliceLE(coef, e.block, e.recovery[r])
				coef = coef.Times(c)
			}
		}(start, end)
	}
	wg.Wait()

	e.blockIdx++
	e.fill = 0
}

func (e *Encoder) Close() error {
	if e.closed {
		return nil
	}
	if e.fill > 0 {
		e.flushBlock()
	}
	if e.written != e.geo.ZipSize {
		return errors.New(i18n.Tf("stream was %d bytes, geometry expected %d", e.written, e.geo.ZipSize))
	}
	e.closed = true
	return nil
}

// md5_16k is the MD5 of the first 16 KiB, or of the whole file if it's
// shorter (PAR2 specification).
func (e *Encoder) md5_16k() [16]byte { return md5.Sum(e.head16k) }

// RecoverySetID is stable from 16 KiB of input on and never changes again
// after that. That is exactly what makes one-pass encoding possible: every
// packet carries it in its header, including the recovery slice packets.
func (e *Encoder) RecoverySetID() ([16]byte, error) {
	if e.written < 16384 && !e.closed {
		return [16]byte{}, errors.New(i18n.Tf("not determinable before 16 KiB (so far %d)", e.written))
	}
	fid := fileID(e.md5_16k(), e.geo.ZipSize, e.fileName)
	return md5.Sum(mainBody(int64(e.geo.Par2BlockLen), fid)), nil
}

// indexPackets builds Main ‖ FileDesc ‖ IFSC ‖ Creator (spec section 7.3).
func (e *Encoder) indexPackets() []byte {
	m16 := e.md5_16k()
	fid := fileID(m16, e.geo.ZipSize, e.fileName)
	mb := mainBody(int64(e.geo.Par2BlockLen), fid)
	setID := md5.Sum(mb)

	var fd bytes.Buffer
	fd.Write(fid[:])
	fd.Write(e.full.Sum(nil))
	fd.Write(m16[:])
	binary.Write(&fd, binary.LittleEndian, uint64(e.geo.ZipSize))
	fd.WriteString(e.fileName)

	var ifsc bytes.Buffer
	ifsc.Write(fid[:])
	for i := range e.sliceMD5 {
		ifsc.Write(e.sliceMD5[i][:])
		binary.Write(&ifsc, binary.LittleEndian, e.sliceCRC[i])
	}

	var out bytes.Buffer
	out.Write(packet(setID, typeMain, mb))
	out.Write(packet(setID, typeFileDesc, pad4(fd.Bytes())))
	out.Write(packet(setID, typeIFSC, ifsc.Bytes()))
	out.Write(packet(setID, typeCreator, pad4([]byte(CreatorID))))
	return out.Bytes()
}

// Stream serializes the complete PAR2 byte stream per spec section 7.3.
func (e *Encoder) Stream() ([]byte, error) {
	if !e.closed {
		return nil, errors.New(i18n.T("Close() missing"))
	}
	idx := e.indexPackets()
	setID, err := e.RecoverySetID()
	if err != nil {
		return nil, err
	}

	var out bytes.Buffer
	out.Grow(int(e.geo.Par2Size()))
	for i, data := range e.recovery {
		r := e.rng.From + i
		if r%IndexGroupSize == 0 {
			out.Write(idx)
		}
		body := make([]byte, 4, 4+len(data))
		binary.LittleEndian.PutUint32(body[0:4], uint32(r)) // exponent
		body = append(body, data...)
		out.Write(packet(setID, typeRecvSlic, body))
	}
	// The trailing copy closes the set, so only the group that ends it
	// writes one — otherwise the concatenation would carry one per group.
	if e.rng.To == e.geo.ParityBlocks {
		out.Write(idx)
	}
	return out.Bytes(), nil
}

// Recovery exposes the accumulated blocks for comparison with a batch
// implementation. For a group encoder these are its own blocks; index i
// here is block Range.From+i of the whole set.
func (e *Encoder) Recovery() [][]byte { return e.recovery }

// Range reports which part of the recovery set this encoder holds.
func (e *Encoder) Range() Range { return e.rng }
