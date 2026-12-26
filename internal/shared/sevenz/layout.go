package sevenz

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"slices"
	"unicode/utf16"

	"github.com/us3tech/us3/internal/shared/i18n"
)

const startHeaderLen = 32

// MaxHeaderLen is the longest header, hLen, a writer may produce and a
// reader accepts (Spec §13.3): without it a forged pointer could make a
// reader fetch gigabytes before it finds out.
const MaxHeaderLen = 64 << 20

// Layout is everything about a stream that follows from names and sizes
// alone (Spec §13.5): offsets, start header and pointer are fixed before the
// first file is opened.
type Layout struct {
	entries []Entry
	keys    Keys
	sizes   []int64 // of the files with content, in archive order
	offs    []int64 // fileOff(k)
	dataLen int64
	hLen    int64
	start   []byte
	pointer []byte
}

// NewLayout expects entries in the order Arrange returns them.
func NewLayout(entries []Entry, k Keys) (*Layout, error) {
	if err := checkArranged(entries); err != nil {
		return nil, err
	}
	if len(k.Salt) != 16 || len(k.HeaderIV) != 16 || k.FileIV == nil {
		return nil, errors.New(i18n.T("the archive keys are incomplete"))
	}
	l := &Layout{entries: slices.Clone(entries), keys: k}
	off := int64(startHeaderLen)
	for _, e := range entries {
		if e.Size > 0 {
			l.sizes = append(l.sizes, e.Size)
			l.offs = append(l.offs, off)
			off += pad16(e.Size)
		}
	}
	l.dataLen = off - startHeaderLen
	h, err := l.header(make([]uint32, len(l.sizes)))
	if err != nil {
		return nil, err
	}
	l.hLen = int64(len(h))
	if l.hLen > MaxHeaderLen {
		return nil, errors.New(i18n.Tf("The directory of this folder would be %d bytes long, but at most 64 MiB are allowed: the folder holds too many entries or too long names.", l.hLen))
	}
	l.pointer = pointer(l.dataLen, l.hLen, k.Salt, k.HeaderIV)
	l.start = startHeader(l.dataLen+pad16(l.hLen), l.pointer)
	return l, nil
}

// StreamSize computes the stream length without keys (Spec §13.5): the
// header's length does not depend on salt, IVs or CRCs, which all have a
// fixed width.
func StreamSize(entries []Entry) (int64, error) {
	zero := make([]byte, 16)
	l, err := NewLayout(entries, Keys{Salt: zero, HeaderIV: zero, FileIV: func(uint64) []byte { return zero }})
	if err != nil {
		return 0, err
	}
	return l.StreamSize(), nil
}

func (l *Layout) Entries() []Entry { return slices.Clone(l.entries) }
func (l *Layout) DataLen() int64   { return l.dataLen }

// HeaderLen is hLen, the header before padding.
func (l *Layout) HeaderLen() int64 { return l.hLen }

func (l *Layout) StreamSize() int64 {
	return startHeaderLen + l.dataLen + pad16(l.hLen) + int64(len(l.pointer))
}

// FileOff is the stream offset of the k-th file with content.
func (l *Layout) FileOff(k int) int64 { return l.offs[k] }

func (l *Layout) StartHeader() []byte { return append([]byte(nil), l.start...) }
func (l *Layout) Pointer() []byte     { return append([]byte(nil), l.pointer...) }

// DirFrom is the first segment that carries header or pointer bytes; it and
// segment 0 are the directory segments (Spec §13.7).
func (l *Layout) DirFrom(blockLen int) int {
	return int((startHeaderLen + l.dataLen) / int64(blockLen))
}

// header is the plaintext header of Spec §13.4. crcs must hold exactly one
// CRC-32 per file with content; its length does not depend on their values.
func (l *Layout) header(crcs []uint32) ([]byte, error) {
	if len(crcs) != len(l.sizes) {
		return nil, fmt.Errorf("sevenz: header needs %d CRCs, got %d", len(l.sizes), len(crcs))
	}
	n := uint64(len(l.sizes))
	b := []byte{0x01, 0x04, 0x06}
	b = append(b, number(0)...)
	b = append(b, number(n)...)
	b = append(b, 0x09)
	for _, s := range l.sizes {
		b = append(b, number(uint64(pad16(s)))...)
	}
	b = append(b, 0x00, 0x07, 0x0B)
	b = append(b, number(n)...)
	b = append(b, 0x00)
	for k := range n {
		b = append(b, folder(l.keys.Salt, l.keys.FileIV(k))...)
	}
	b = append(b, 0x0C)
	for _, s := range l.sizes {
		b = append(b, number(uint64(s))...)
	}
	b = append(b, 0x0A, 0x01)
	for _, c := range crcs {
		b = binary.LittleEndian.AppendUint32(b, c)
	}
	// An empty SubStreamsInfo makes 7-Zip take the folder CRCs as file CRCs;
	// without it they are never checked (Spec §13.4).
	b = append(b, 0x00, 0x08, 0x00, 0x00)

	b = append(b, 0x05)
	b = append(b, number(uint64(len(l.entries)))...)
	var emptyStream, emptyFile []bool
	for _, e := range l.entries {
		emptyStream = append(emptyStream, e.Size == 0)
		if e.Size == 0 {
			emptyFile = append(emptyFile, !e.Dir)
		}
	}
	if len(emptyFile) > 0 {
		b = appendBits(b, 0x0E, emptyStream)
		if slices.Contains(emptyFile, true) {
			b = appendBits(b, 0x0F, emptyFile)
		}
	}
	var names []byte
	for _, e := range l.entries {
		for _, u := range utf16.Encode([]rune(e.Path)) {
			names = binary.LittleEndian.AppendUint16(names, u)
		}
		names = append(names, 0x00, 0x00)
	}
	b = append(b, 0x11)
	b = append(b, number(uint64(len(names)+1))...)
	b = append(b, 0x00)
	b = append(b, names...)
	return append(b, 0x00, 0x00), nil
}

// appendBits writes a property whose data is a bit vector, most significant
// bit first, padded with zeros to whole bytes (Spec §13.4).
func appendBits(b []byte, id byte, bits []bool) []byte {
	v := make([]byte, (len(bits)+7)/8)
	for i, set := range bits {
		if set {
			v[i/8] |= 0x80 >> (i % 8)
		}
	}
	b = append(b, id)
	b = append(b, number(uint64(len(v)))...)
	return append(b, v...)
}

// folder is the 41-byte folder record of Spec §13.4: one 7zAES coder, 2^19
// rounds, 16 bytes of salt and 16 of IV.
func folder(salt, iv []byte) []byte {
	b := make([]byte, 0, 41)
	b = append(b, 0x01, 0x24, 0x06, 0xF1, 0x07, 0x01, 0x22, 0xC0|kdfRounds, 0xFF)
	b = append(b, salt[:16]...)
	return append(b, iv[:16]...)
}

// pointer is the plaintext encoded header of Spec §13.4. It carries no
// checksum over the header, so it depends on names and sizes only.
func pointer(dataLen, hLen int64, salt, headerIV []byte) []byte {
	b := []byte{0x17, 0x06}
	b = append(b, number(uint64(dataLen))...)
	b = append(b, 0x01, 0x09)
	b = append(b, number(uint64(pad16(hLen)))...)
	b = append(b, 0x00, 0x07, 0x0B, 0x01, 0x00)
	b = append(b, folder(salt, headerIV)...)
	b = append(b, 0x0C)
	b = append(b, number(uint64(hLen))...)
	return append(b, 0x00, 0x00)
}

func startHeader(next int64, ptr []byte) []byte {
	b := []byte{0x37, 0x7A, 0xBC, 0xAF, 0x27, 0x1C, 0x00, 0x04, 0, 0, 0, 0}
	b = binary.LittleEndian.AppendUint64(b, uint64(next))
	b = binary.LittleEndian.AppendUint64(b, uint64(len(ptr)))
	b = binary.LittleEndian.AppendUint32(b, crc32.ChecksumIEEE(ptr))
	binary.LittleEndian.PutUint32(b[8:12], crc32.ChecksumIEEE(b[12:32]))
	return b
}
