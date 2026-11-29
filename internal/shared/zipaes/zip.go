// Package zipaes builds and reads the AES-256 encrypted, 7-Zip-compatible
// ZIP stream that is US3's on-wire format (Spec §4).
//
// The Writer is deliberately streaming: plaintext goes in, the ZIP stream
// comes out, nothing is buffered. That is what lets it fit the uploader's
// one-pass principle.
package zipaes

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"hash"
	"io"

	"golang.org/x/crypto/pbkdf2"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// Constants from Spec §4.1, checked against real output by TestSectionSizes.
const (
	LocalHeaderLen = 71 // incl. file name (10) + ZIP64 extra (20) + AES extra (11)
	SaltLen        = 16 // AES-256
	PwVerifyLen    = 2
	MacLen         = 10 // first 10 bytes of the HMAC-SHA1
	CentralDirLen  = 87
	Zip64EOCDLen   = 56
	Zip64LocLen    = 20
	EOCDLen        = 22

	DataStart = LocalHeaderLen + SaltLen + PwVerifyLen // 89, Spec §4.3
	Overhead  = LocalHeaderLen + SaltLen + PwVerifyLen + MacLen +
		CentralDirLen + Zip64EOCDLen + Zip64LocLen + EOCDLen // 284

	methodAES      = 99 // compression method "AES"; the real method sits in the extra field
	methodStore    = 0
	aesVendorAE2   = 2 // AE-2: CRC-32 in the header is 0
	aesStrength256 = 3

	// For a repaired repost to come out byte-identical (Spec §9.1, rule 2),
	// nothing in the stream may vary. The DOS timestamp is therefore fixed —
	// see the finding in the README.
	dosTime = 0
	dosDate = 0x0021 // 1980-01-01, the smallest valid DOS value
)

// Spec §4.3.
func ZipSize(fileSize int64) int64 { return fileSize + Overhead }

// DeriveKeys derives the key material from password and salt per WinZip
// AE-2: 32 B AES key, 32 B HMAC key, 2 B password verifier.
func DeriveKeys(password string, salt []byte) (aesKey, macKey, verify []byte) {
	km := pbkdf2.Key([]byte(password), salt, 1000, 66, sha1.New)
	return km[0:32], km[32:64], km[64:66]
}

// keystreamAt fills dst with the AES-CTR keystream for the given block
// index.
//
// WinZip deviates from usual CTR implementations here: the 16-byte counter
// is counted **little endian** and starts at 1, not 0 (Spec §4.2).
func keystreamAt(block cipher.Block, blockIndex uint64, dst []byte) {
	var ctr [aes.BlockSize]byte
	binary.LittleEndian.PutUint64(ctr[0:8], blockIndex+1)
	block.Encrypt(dst, ctr[:])
}

// XORKeyStreamAt encrypts or decrypts data that begins at plainOffset in
// the plaintext stream. The offset may be arbitrary — that is exactly what
// the reader's random access relies on (Spec §4.2, §8).
func XORKeyStreamAt(aesKey []byte, plainOffset int64, data []byte) error {
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return err
	}
	var ks [aes.BlockSize]byte
	idx := uint64(plainOffset / aes.BlockSize)
	off := int(plainOffset % aes.BlockSize) // offset within the first block

	for pos := 0; pos < len(data); idx++ {
		keystreamAt(block, idx, ks[:])
		n := aes.BlockSize - off
		if n > len(data)-pos {
			n = len(data) - pos
		}
		for i := 0; i < n; i++ {
			data[pos+i] ^= ks[off+i]
		}
		pos += n
		off = 0
	}
	return nil
}

// Spec §4.1.
type Writer struct {
	w        io.Writer
	fileName string // "stream." + extension, exactly 10 bytes
	fileSize int64

	block   cipher.Block
	mac     hash.Hash
	written int64 // plaintext written so far
	total   int64 // stream bytes written so far

	blockIdx uint64
	ks       [aes.BlockSize]byte
	ksUsed   int // how much of the current keystream block has been used

	closed bool
}

func NewWriter(w io.Writer, password string, salt []byte, fileSize int64, ext string) (*Writer, error) {
	if len(salt) != SaltLen {
		return nil, errors.New(i18n.Tf("salt is %d bytes, not %d", len(salt), SaltLen))
	}
	if len(ext) != 3 {
		return nil, errors.New(i18n.Tf("extension %q is not three characters", ext))
	}
	aesKey, macKey, verify := DeriveKeys(password, salt)
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return nil, err
	}
	z := &Writer{
		w: w, fileName: "stream." + ext, fileSize: fileSize,
		block: block, mac: hmac.New(sha1.New, macKey), ksUsed: aes.BlockSize,
	}
	if err := z.writeAll(z.localHeader()); err != nil {
		return nil, err
	}
	// Salt and verifier go into the stream unencrypted and are not covered
	// by the HMAC.
	if err := z.writeAll(salt); err != nil {
		return nil, err
	}
	return z, z.writeAll(verify)
}

func (z *Writer) writeAll(b []byte) error {
	n, err := z.w.Write(b)
	z.total += int64(n)
	return err
}

func (z *Writer) Write(p []byte) (int, error) {
	if z.closed {
		return 0, errors.New(i18n.T("writer is closed"))
	}
	n := len(p)
	buf := make([]byte, len(p))
	copy(buf, p)

	for pos := 0; pos < len(buf); {
		if z.ksUsed == aes.BlockSize {
			keystreamAt(z.block, z.blockIdx, z.ks[:])
			z.blockIdx++
			z.ksUsed = 0
		}
		m := aes.BlockSize - z.ksUsed
		if m > len(buf)-pos {
			m = len(buf) - pos
		}
		for i := 0; i < m; i++ {
			buf[pos+i] ^= z.ks[z.ksUsed+i]
		}
		pos += m
		z.ksUsed += m
	}

	z.mac.Write(buf) // HMAC runs over the ciphertext
	if err := z.writeAll(buf); err != nil {
		return 0, err
	}
	z.written += int64(n)
	return n, nil
}

func (z *Writer) Close() error {
	if z.closed {
		return nil
	}
	if z.written != z.fileSize {
		return errors.New(i18n.Tf("got %d bytes, not the announced %d", z.written, z.fileSize))
	}
	if err := z.writeAll(z.mac.Sum(nil)[:MacLen]); err != nil {
		return err
	}

	cdOffset := z.total
	if err := z.writeAll(z.centralDirectory()); err != nil {
		return err
	}
	cdSize := z.total - cdOffset
	if err := z.writeAll(z.zip64EOCD(cdOffset, cdSize)); err != nil {
		return err
	}
	if err := z.writeAll(z.zip64Locator(cdOffset + cdSize)); err != nil {
		return err
	}
	if err := z.writeAll(z.eocd()); err != nil {
		return err
	}
	z.closed = true
	return nil
}

func (z *Writer) Total() int64 { return z.total }

// compressedSize is salt + verifier + data + trailer (Spec §4.1).
func (z *Writer) compressedSize() int64 {
	return z.fileSize + SaltLen + PwVerifyLen + MacLen
}

// aesExtraField is field 0x9901 (11 bytes).
func aesExtraField() []byte {
	b := make([]byte, 0, 11)
	b = binary.LittleEndian.AppendUint16(b, 0x9901)
	b = binary.LittleEndian.AppendUint16(b, 7) // data length
	b = binary.LittleEndian.AppendUint16(b, aesVendorAE2)
	b = append(b, 'A', 'E')
	b = append(b, aesStrength256)
	b = binary.LittleEndian.AppendUint16(b, methodStore)
	return b
}

// zip64ExtraField is always written per Spec §4.1, even for small files;
// the 32-bit fields then read 0xFFFFFFFF.
func zip64ExtraField(uncompressed, compressed int64) []byte {
	b := make([]byte, 0, 20)
	b = binary.LittleEndian.AppendUint16(b, 0x0001)
	b = binary.LittleEndian.AppendUint16(b, 16)
	b = binary.LittleEndian.AppendUint64(b, uint64(uncompressed))
	b = binary.LittleEndian.AppendUint64(b, uint64(compressed))
	return b
}

func (z *Writer) localHeader() []byte {
	extra := append(zip64ExtraField(z.fileSize, z.compressedSize()), aesExtraField()...)
	b := make([]byte, 0, LocalHeaderLen)
	b = append(b, 'P', 'K', 3, 4)
	b = binary.LittleEndian.AppendUint16(b, 51)        // required version 5.1
	b = binary.LittleEndian.AppendUint16(b, 1)         // bit 0: encrypted
	b = binary.LittleEndian.AppendUint16(b, methodAES) // 99
	b = binary.LittleEndian.AppendUint16(b, dosTime)
	b = binary.LittleEndian.AppendUint16(b, dosDate)
	b = binary.LittleEndian.AppendUint32(b, 0)          // CRC-32 = 0 (AE-2)
	b = binary.LittleEndian.AppendUint32(b, 0xFFFFFFFF) // sizes live in the ZIP64 field
	b = binary.LittleEndian.AppendUint32(b, 0xFFFFFFFF)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(z.fileName)))
	b = binary.LittleEndian.AppendUint16(b, uint16(len(extra)))
	b = append(b, z.fileName...)
	return append(b, extra...)
}

func (z *Writer) centralDirectory() []byte {
	extra := append(zip64ExtraField(z.fileSize, z.compressedSize()), aesExtraField()...)
	b := make([]byte, 0, CentralDirLen)
	b = append(b, 'P', 'K', 1, 2)
	b = binary.LittleEndian.AppendUint16(b, 0x033F) // created by: Unix, 6.3
	b = binary.LittleEndian.AppendUint16(b, 51)
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint16(b, methodAES)
	b = binary.LittleEndian.AppendUint16(b, dosTime)
	b = binary.LittleEndian.AppendUint16(b, dosDate)
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = binary.LittleEndian.AppendUint32(b, 0xFFFFFFFF)
	b = binary.LittleEndian.AppendUint32(b, 0xFFFFFFFF)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(z.fileName)))
	b = binary.LittleEndian.AppendUint16(b, uint16(len(extra)))
	b = binary.LittleEndian.AppendUint16(b, 0) // comment length
	b = binary.LittleEndian.AppendUint16(b, 0) // start disk
	b = binary.LittleEndian.AppendUint16(b, 0) // internal attributes
	b = binary.LittleEndian.AppendUint32(b, 0) // external attributes
	b = binary.LittleEndian.AppendUint32(b, 0) // offset of local header
	b = append(b, z.fileName...)
	return append(b, extra...)
}

func (z *Writer) zip64EOCD(cdOffset, cdSize int64) []byte {
	b := make([]byte, 0, Zip64EOCDLen)
	b = append(b, 'P', 'K', 6, 6)
	b = binary.LittleEndian.AppendUint64(b, 44) // remaining length of this record
	b = binary.LittleEndian.AppendUint16(b, 0x033F)
	b = binary.LittleEndian.AppendUint16(b, 51)
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = binary.LittleEndian.AppendUint64(b, 1)
	b = binary.LittleEndian.AppendUint64(b, 1)
	b = binary.LittleEndian.AppendUint64(b, uint64(cdSize))
	return binary.LittleEndian.AppendUint64(b, uint64(cdOffset))
}

func (z *Writer) zip64Locator(offset int64) []byte {
	b := make([]byte, 0, Zip64LocLen)
	b = append(b, 'P', 'K', 6, 7)
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = binary.LittleEndian.AppendUint64(b, uint64(offset))
	return binary.LittleEndian.AppendUint32(b, 1)
}

func (z *Writer) eocd() []byte {
	b := make([]byte, 0, EOCDLen)
	b = append(b, 'P', 'K', 5, 6)
	b = binary.LittleEndian.AppendUint16(b, 0)
	b = binary.LittleEndian.AppendUint16(b, 0)
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint32(b, 0xFFFFFFFF)
	b = binary.LittleEndian.AppendUint32(b, 0xFFFFFFFF)
	return binary.LittleEndian.AppendUint16(b, 0)
}
