package sevenz

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"math"
	"unicode/utf16"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// ErrNotThisArchive covers every way a stream can differ from what its token
// describes: a foreign archive, a wrong password, a damaged or hostile
// directory (Spec §13.8).
var ErrNotThisArchive = errors.New("the archive is not what the token describes")

type notThisArchive struct{ cause error }

func (e notThisArchive) Error() string {
	if e.cause == nil {
		return i18n.T("the archive is not what the token describes")
	}
	return i18n.Tf("the archive is not what the token describes: %v", e.cause)
}

func (e notThisArchive) Unwrap() []error {
	if e.cause == nil {
		return []error{ErrNotThisArchive}
	}
	return []error{ErrNotThisArchive, e.cause}
}

func notThis(cause error) error { return notThisArchive{cause} }

// cursor reads untrusted bytes. The first failure sticks; every later read
// returns zero values, so a parser checks ok once at the end of a step.
type cursor struct {
	b  []byte
	ok bool
}

func (c *cursor) left() int { return len(c.b) }

func (c *cursor) take(n int) []byte {
	if !c.ok || n < 0 || n > len(c.b) {
		c.ok = false
		return nil
	}
	out := c.b[:n]
	c.b = c.b[n:]
	return out
}

// expect consumes exactly the given bytes.
func (c *cursor) expect(want ...byte) {
	if got := c.take(len(want)); c.ok && !bytes.Equal(got, want) {
		c.ok = false
	}
}

// number reads a 7z number (Spec §13.4). Whether it was the shortest form is
// left to the byte comparison against the rebuilt structure.
func (c *cursor) number() uint64 {
	first := c.take(1)
	if !c.ok {
		return 0
	}
	e := 0
	for e < 8 && first[0]&(0x80>>e) != 0 {
		e++
	}
	low := c.take(e)
	if !c.ok {
		return 0
	}
	var v uint64
	for i, x := range low {
		v |= uint64(x) << (8 * i)
	}
	if e < 8 {
		v |= uint64(first[0]&(0xFF>>(e+1))) << (8 * e)
	}
	return v
}

// count reads a number that sizes an allocation of at least minBytes input
// bytes per item, so a claimed count can never outgrow the input.
func (c *cursor) count(minBytes int) int {
	v := c.number()
	if !c.ok || v > maxEntries || v*uint64(minBytes) > uint64(c.left()) {
		c.ok = false
		return 0
	}
	return int(v)
}

// size reads a number that must fit an int64.
func (c *cursor) size() int64 {
	v := c.number()
	if v > math.MaxInt64 {
		c.ok = false
		return 0
	}
	return int64(v)
}

func (c *cursor) bits(n int) []bool {
	l := c.number()
	if !c.ok || l != uint64((n+7)/8) {
		c.ok = false
		return nil
	}
	v := c.take(int(l))
	out := make([]bool, n)
	for i := range out {
		out[i] = c.ok && v[i/8]&(0x80>>(i%8)) != 0
	}
	return out
}

// startFields checks signature and CRC of the start header and returns its
// two lengths (Spec §13.4).
func startFields(s []byte) (next, ptrLen int64, err error) {
	if len(s) != startHeaderLen || !bytes.Equal(s[:8], []byte{0x37, 0x7A, 0xBC, 0xAF, 0x27, 0x1C, 0x00, 0x04}) ||
		binary.LittleEndian.Uint32(s[8:12]) != crc32.ChecksumIEEE(s[12:32]) {
		return 0, 0, notThis(nil)
	}
	n, p := binary.LittleEndian.Uint64(s[12:20]), binary.LittleEndian.Uint64(s[20:28])
	if n > math.MaxInt64/2 || p > math.MaxInt64/2 {
		return 0, 0, notThis(nil)
	}
	return int64(n), int64(p), nil
}

// ptrLen of Spec §13.5 is 53 plus three numbers of one to nine bytes each.
const (
	minPointerLen = 53 + 3
	maxPointerLen = 53 + 3*9
)

// parsePointer reads a pointer of exactly the shape of Spec §13.4 with any
// salt and header IV; the caller compares those with its keys. A header
// longer than MaxHeaderLen is refused here, before anyone fetches it (Spec
// §13.8, step 3).
func parsePointer(p []byte) (dataLen, hLen int64, salt, headerIV []byte, err error) {
	c := &cursor{b: p, ok: true}
	c.expect(0x17, 0x06)
	dataLen = c.size()
	c.expect(0x01, 0x09)
	padded := c.size()
	c.expect(0x00, 0x07, 0x0B, 0x01, 0x00)
	c.expect(folder(make([]byte, 16), make([]byte, 16))[:9]...)
	salt = c.take(16)
	headerIV = c.take(16)
	c.expect(0x0C)
	hLen = c.size()
	c.expect(0x00, 0x00)
	if !c.ok || c.left() != 0 || dataLen <= 0 || dataLen%16 != 0 || hLen <= 0 || hLen > MaxHeaderLen || padded != pad16(hLen) ||
		!bytes.Equal(p, pointer(dataLen, hLen, salt, headerIV)) {
		return 0, 0, nil, nil, notThis(nil)
	}
	return dataLen, hLen, salt, headerIV, nil
}

// parseHeader reads names, sizes and CRCs out of a decrypted header of the
// shape of Spec §13.4. It only extracts; readDirectory proves the shape by
// rebuilding the header from what was extracted. Every count is bounded by
// the bytes left, so hostile input cannot make it allocate beyond its own
// length.
func parseHeader(h []byte) ([]Entry, []uint32, error) {
	c := &cursor{b: h, ok: true}
	c.expect(0x01, 0x04, 0x06, 0x00)
	n := c.count(41 + 2) // a folder record, a packed and an unpacked size
	c.expect(0x09)
	for range n {
		c.number()
	}
	c.expect(0x00, 0x07, 0x0B)
	if !c.ok || c.number() != uint64(n) {
		return nil, nil, notThis(nil)
	}
	c.expect(0x00)
	c.take(41 * n)
	c.expect(0x0C)
	sizes := make([]int64, 0, n)
	for range n {
		sizes = append(sizes, c.size())
	}
	c.expect(0x0A, 0x01)
	raw := c.take(4 * n)
	if !c.ok {
		return nil, nil, notThis(nil)
	}
	crcs := make([]uint32, 0, n)
	for i := range n {
		crcs = append(crcs, binary.LittleEndian.Uint32(raw[4*i:]))
	}
	c.expect(0x00, 0x08, 0x00, 0x00, 0x05)
	m := c.count(2) // a name is at least its terminator
	var emptyStream, emptyFile []bool
	if c.ok && c.left() > 0 && c.b[0] == 0x0E {
		c.take(1)
		emptyStream = c.bits(m)
		empties := 0
		for _, e := range emptyStream {
			if e {
				empties++
			}
		}
		if c.ok && c.left() > 0 && c.b[0] == 0x0F {
			c.take(1)
			emptyFile = c.bits(empties)
		}
	}
	c.expect(0x11)
	namesLen := c.number()
	if !c.ok || namesLen < 1 || namesLen > uint64(c.left()) || (namesLen-1)%2 != 0 {
		return nil, nil, notThis(nil)
	}
	c.expect(0x00)
	names := c.take(int(namesLen - 1))
	c.expect(0x00, 0x00)
	if !c.ok || c.left() != 0 {
		return nil, nil, notThis(nil)
	}

	entries := make([]Entry, 0, m)
	units := make([]uint16, 0, 64)
	k, empty := 0, 0
	for i := 0; i+1 < len(names); i += 2 {
		u := binary.LittleEndian.Uint16(names[i:])
		if u != 0 {
			units = append(units, u)
			continue
		}
		if len(entries) == m {
			return nil, nil, notThis(nil)
		}
		e := Entry{Path: string(utf16.Decode(units))}
		units = units[:0]
		switch {
		case emptyStream == nil || !emptyStream[len(entries)]:
			if k == n {
				return nil, nil, notThis(nil)
			}
			e.Size = sizes[k]
			k++
		default:
			e.Dir = emptyFile == nil || !emptyFile[empty]
			empty++
		}
		entries = append(entries, e)
	}
	if len(units) != 0 || len(entries) != m || k != n {
		return nil, nil, notThis(nil)
	}
	return entries, crcs, nil
}

// readDirectory turns a decrypted, zero-padded header into a layout. The
// header counts only if the layout built from its entries writes it again
// byte for byte: that is "exactly the shape of Spec §13.4" without a lenient
// parser in between (Spec §13.8, step 4).
func readDirectory(padded []byte, hLen, dataLen int64, k Keys) (*Layout, []uint32, error) {
	if hLen <= 0 || hLen > int64(len(padded)) {
		return nil, nil, notThis(nil)
	}
	for _, b := range padded[hLen:] {
		if b != 0 {
			return nil, nil, notThis(nil)
		}
	}
	h := padded[:hLen]
	entries, crcs, err := parseHeader(h)
	if err != nil {
		return nil, nil, err
	}
	var sum int64
	for _, e := range entries {
		if e.Size < 0 || e.Size > min(dataLen, math.MaxInt64-15) || sum > dataLen-pad16(e.Size) {
			return nil, nil, notThis(nil)
		}
		sum += pad16(e.Size)
	}
	if sum != dataLen {
		return nil, nil, notThis(nil)
	}
	l, err := NewLayout(entries, k)
	if err != nil {
		return nil, nil, notThis(err)
	}
	rebuilt, err := l.header(crcs)
	if err != nil || l.dataLen != dataLen || l.hLen != hLen || !bytes.Equal(rebuilt, h) {
		return nil, nil, notThis(nil)
	}
	return l, crcs, nil
}
