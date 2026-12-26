// Package token parses and derives everything that follows from a us3
// token: message IDs, encryption material, sizes — all without network
// access. The golden vectors in Spec §10 are the reference.
package token

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// Token is the parsed 55-byte blob from Spec §1.1.
type Token struct {
	Blob      []byte
	Version   uint8
	Seed      []byte
	FileSize  uint64
	Created   uint32
	BlockSize uint16
	Extension string
	Recovery  uint8

	stream uint64 // blob offset 33 of a version 2 token (Spec §13.1)
}

// K is the derivation key: every field except the CRC (Spec §2.1).
func (t Token) K() []byte { return t.Blob[0:51] }

func (t Token) BlockLen() int { return int(t.BlockSize) * 1024 }

// StreamSize is the length of the posted stream: the ZIP for version 1
// (Spec §1.1), the 7z stream for version 2 (Spec §13.1).
func (t Token) StreamSize() int64 {
	if t.Version == 2 {
		return int64(t.stream)
	}
	return int64(t.FileSize) + 284
}

func (t Token) NSeg() int64 {
	bl := int64(t.BlockLen())
	return (t.StreamSize() + bl - 1) / bl
}

// ParseToken reads a us3 token and checks the CRC before deriving anything
// from it (Spec §9.1, MUST rule 3), and refuses an extension that could
// reach a path (rule 4).
func ParseToken(s string) (Token, error) {
	if !strings.HasPrefix(s, "us3") {
		return Token{}, errors.New(i18n.T("no us3 prefix"))
	}
	body := s[3:]
	blob, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return Token{}, fmt.Errorf("%s: %w", i18n.T("invalid base64"), err)
	}
	if len(blob) != 55 {
		return Token{}, errors.New(i18n.Tf("blob is %d bytes, not 55", len(blob)))
	}
	// 55 bytes hold 440 bits, but 74 base64 characters carry 444 — the four
	// extra bits land nowhere in the blob and therefore aren't covered by the
	// CRC either. Without this check, 16 different last characters would
	// decode to the same token, and a typo in the final character would go
	// undetected.
	if canon := base64.RawURLEncoding.EncodeToString(blob); canon != body {
		return Token{}, errors.New(i18n.Tf("base64 not canonical: want %q, got %q",
			canon[len(canon)-1:], body[len(body)-1:]))
	}
	want := binary.LittleEndian.Uint32(blob[51:55])
	if got := crc32.ChecksumIEEE(blob[0:51]); got != want {
		return Token{}, errors.New(i18n.Tf("CRC wrong: %08X, want %08X", got, want))
	}
	t := Token{
		Blob:      blob,
		Version:   blob[0],
		Seed:      blob[1:33],
		Created:   binary.LittleEndian.Uint32(blob[41:45]),
		BlockSize: binary.LittleEndian.Uint16(blob[45:47]),
		Recovery:  blob[50],
	}
	switch t.Version {
	case 1:
		t.FileSize = binary.LittleEndian.Uint64(blob[33:41])
		t.Extension = string(blob[47:50])
	case 2:
		t.stream = binary.LittleEndian.Uint64(blob[33:41])
		if blob[47] != 0 || blob[48] != 0 || blob[49] != 0 {
			return Token{}, errors.New(i18n.T("reserved bytes of a version 2 token are not zero"))
		}
	default:
		return Token{}, errors.New(i18n.Tf("unknown version %d", t.Version))
	}
	if t.BlockSize < 128 || t.BlockSize > 1000 {
		return Token{}, errors.New(i18n.Tf("blockSize %d out of range 128-1000", t.BlockSize))
	}
	if t.Recovery > 100 {
		return Token{}, errors.New(i18n.Tf("recovery %d > 100", t.Recovery))
	}
	if t.Version == 1 {
		if err := checkExtension(t.Extension); err != nil {
			return Token{}, err
		}
	} else if t.stream > math.MaxInt64 {
		return Token{}, errors.New(i18n.T("stream size out of range"))
	}
	return t, nil
}

// equivalent maps extensions that do not fit into three characters onto one
// that names the same format (Spec §1.2). Only unambiguous cases: "ts" stays
// out because m2t and mts differ in packet size between tools.
var equivalent = map[string]string{
	"mpeg": "mpg",
	"m2ts": "mts", // both BDAV transport streams
	"webm": "mkv", // WebM is a subset of Matroska
	"mk3d": "mkv",
	"qt":   "mov",
}

// ExtensionOf gives the extension a token for the file name gets: lower
// case, mapped to its three-character equivalent where one exists.
func ExtensionOf(name string) (string, error) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if e, ok := equivalent[ext]; ok {
		ext = e
	}
	if err := checkExtension(ext); err != nil {
		return "", err
	}
	return ext, nil
}

// checkExtension enforces Spec §1.2: the extension ends up in file names —
// stream.<ext> inside the ZIP, the entry's path in a library (§11.3) — so a
// "/" or "." in it would reach a path.
func checkExtension(ext string) error {
	ok := len(ext) == 3
	for i := 0; ok && i < len(ext); i++ {
		c := ext[i]
		ok = 'a' <= c && c <= 'z' || '0' <= c && c <= '9'
	}
	if !ok {
		return errors.New(i18n.Tf("extension %q is not three lowercase letters or digits", ext))
	}
	return nil
}

func (t Token) h(ctx []byte) []byte {
	m := hmac.New(sha256.New, t.K())
	m.Write(ctx)
	return m.Sum(nil)
}

// Password is the ZIP password for the legacy path (Spec §2.2).
func (t Token) Password() string {
	return base64.RawURLEncoding.EncodeToString(t.h([]byte("us3/pass")))
}

// Salt is the WinZip AES salt (Spec §2.2).
func (t Token) Salt() []byte { return t.h([]byte("us3/salt"))[:16] }

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// messageID builds a message ID per Spec §3. The domain part is made up and
// re-derived per article — an assumption TestNoCollisions checks holds over
// a realistic range.
func (t Token) messageID(kind string, idx uint64, gen uint8) string {
	ctx := make([]byte, 0, len(kind)+9)
	ctx = append(ctx, kind...)
	ctx = binary.LittleEndian.AppendUint64(ctx, idx)
	ctx = append(ctx, gen)
	d := t.h(ctx)

	local := strings.ToLower(b32.EncodeToString(d[0:15]))
	label := strings.ToLower(b32.EncodeToString(d[15:20]))
	tld := [...]string{"net", "com", "org"}[d[20]%3]
	return fmt.Sprintf("<%s@%s.%s>", local, label, tld)
}

// SegmentID is the message ID of the i-th segment of the ZIP stream.
func (t Token) SegmentID(i uint64, gen uint8) string { return t.messageID("us3/seg", i, gen) }

// PAR2ID is the message ID of the j-th segment of the PAR2 stream.
func (t Token) PAR2ID(j uint64, gen uint8) string { return t.messageID("us3/par", j, gen) }

// DerivedName is a meaningless but deterministic name for the yEnc header
// and subject line. Deterministic so a resend of the same segment produces
// the same article; meaningless because the name sits in plaintext on
// Usenet.
func (t Token) DerivedName() string {
	return strings.ToLower(b32.EncodeToString(t.h([]byte("us3/name"))[:8]))
}

// FileIV is the AES IV of the k-th file with content in a version 2
// archive (Spec §13.2).
func (t Token) FileIV(k uint64) []byte {
	ctx := binary.LittleEndian.AppendUint64([]byte("us3/iv"), k)
	return t.h(ctx)[:16]
}

// HeaderIV is the AES IV of the encrypted 7z header (Spec §13.2).
func (t Token) HeaderIV() []byte { return t.h([]byte("us3/hiv"))[:16] }

// ArticleName is the file name under which the articles are posted: the
// derived name plus ".zip" (".7z" for version 2). Meaningless but
// reproducible — and identical to the name the PAR2 set refers to.
func (t Token) ArticleName() string {
	if t.Version == 2 {
		return t.DerivedName() + ".7z"
	}
	return t.DerivedName() + ".zip"
}

func (t Token) String() string {
	return "us3" + base64.RawURLEncoding.EncodeToString(t.Blob)
}

// New creates a token with a fresh seed. The seed MUST be generated after
// every step that changes the content (Spec §9.1, rule 1) — which is why
// this call belongs immediately before the upload.
func New(fileSize uint64, blockSize uint16, ext string, recovery uint8) (Token, error) {
	ext = strings.ToLower(ext)
	if err := checkExtension(ext); err != nil {
		return Token{}, err
	}
	if blockSize < 128 || blockSize > 1000 {
		return Token{}, errors.New(i18n.Tf("blockSize %d out of range 128-1000", blockSize))
	}
	if recovery > 100 {
		return Token{}, errors.New(i18n.Tf("recovery %d > 100", recovery))
	}
	blob := make([]byte, 55)
	blob[0] = 1
	if _, err := rand.Read(blob[1:33]); err != nil {
		return Token{}, fmt.Errorf("%s: %w", i18n.T("seed"), err)
	}
	binary.LittleEndian.PutUint64(blob[33:41], fileSize)
	binary.LittleEndian.PutUint32(blob[41:45], uint32(time.Now().Unix()))
	binary.LittleEndian.PutUint16(blob[45:47], blockSize)
	copy(blob[47:50], ext)
	blob[50] = recovery
	binary.LittleEndian.PutUint32(blob[51:55], crc32.ChecksumIEEE(blob[0:51]))
	return ParseToken("us3" + base64.RawURLEncoding.EncodeToString(blob))
}

// NewV2 creates a version 2 token with a fresh seed (Spec §13.1). The stream
// size is known before the first content byte is read (Spec §13.5).
func NewV2(streamSize uint64, blockSize uint16, recovery uint8) (Token, error) {
	if blockSize < 128 || blockSize > 1000 {
		return Token{}, errors.New(i18n.Tf("blockSize %d out of range 128-1000", blockSize))
	}
	if recovery > 100 {
		return Token{}, errors.New(i18n.Tf("recovery %d > 100", recovery))
	}
	blob := make([]byte, 55)
	blob[0] = 2
	if _, err := rand.Read(blob[1:33]); err != nil {
		return Token{}, fmt.Errorf("%s: %w", i18n.T("seed"), err)
	}
	binary.LittleEndian.PutUint64(blob[33:41], streamSize)
	binary.LittleEndian.PutUint32(blob[41:45], uint32(time.Now().Unix()))
	binary.LittleEndian.PutUint16(blob[45:47], blockSize)
	blob[50] = recovery
	binary.LittleEndian.PutUint32(blob[51:55], crc32.ChecksumIEEE(blob[0:51]))
	return ParseToken("us3" + base64.RawURLEncoding.EncodeToString(blob))
}
