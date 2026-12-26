package sevenz

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// Fingerprint is the hex SHA-256 over the arranged entries: per entry the
// path bytes, a NUL, the size as LE64 and 1 for a folder, 0 for a file.
// Equal stream sizes do not make equal streams; equal fingerprints make
// equal layouts, and so the same stream from the same contents.
func Fingerprint(entries []Entry) string {
	h := sha256.New()
	var b []byte
	for _, e := range entries {
		b = append(b[:0], e.Path...)
		b = append(b, 0)
		b = binary.LittleEndian.AppendUint64(b, uint64(e.Size))
		if e.Dir {
			b = append(b, 1)
		} else {
			b = append(b, 0)
		}
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}
