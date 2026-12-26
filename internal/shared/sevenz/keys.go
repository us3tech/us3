package sevenz

import (
	"crypto/sha256"
	"encoding/binary"
	"sync"
	"unicode/utf16"

	"github.com/us3tech/us3/internal/shared/token"
)

// kdfRounds is log2 of the 7zAES key stretching, 7-Zip's default (Spec §13.2).
const kdfRounds = 19

// Keys is the encryption material of one archive (Spec §13.2).
type Keys struct {
	Password string
	Salt     []byte // 16 bytes
	HeaderIV []byte // 16 bytes
	FileIV   func(k uint64) []byte

	key *keyCache
}

type keyCache struct {
	once sync.Once
	key  []byte
}

func KeysOf(t token.Token) Keys {
	return Keys{
		Password: t.Password(),
		Salt:     t.Salt(),
		HeaderIV: t.HeaderIV(),
		FileIV:   t.FileIV,
		key:      &keyCache{},
	}
}

// AESKey is the 7zAES key with 2^19 rounds (Spec §13.2). Values made by
// KeysOf share one cache across copies, so the derivation runs once.
func (k Keys) AESKey() []byte {
	if k.key == nil {
		return deriveKey(k.Salt, k.Password)
	}
	k.key.once.Do(func() { k.key.key = deriveKey(k.Salt, k.Password) })
	return append([]byte(nil), k.key.key...)
}

func deriveKey(salt []byte, password string) []byte {
	buf := append([]byte(nil), salt...)
	for _, u := range utf16.Encode([]rune(password)) {
		buf = binary.LittleEndian.AppendUint16(buf, u)
	}
	ctr := len(buf)
	buf = append(buf, make([]byte, 8)...)
	h := sha256.New()
	for c := range uint64(1) << kdfRounds {
		binary.LittleEndian.PutUint64(buf[ctr:], c)
		h.Write(buf)
	}
	return h.Sum(nil)
}
