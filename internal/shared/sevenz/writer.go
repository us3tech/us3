package sevenz

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"hash/crc32"
	"io"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// OpenFunc opens a file by its Entry.Path.
type OpenFunc func(path string) (io.ReadCloser, error)

var ErrSizeChanged = errors.New("a file changed size after the folder was scanned")

type sizeChangedError struct{ path string }

func (e sizeChangedError) Error() string {
	return i18n.Tf("the file %q changed its size after the folder was scanned", e.path)
}

func (e sizeChangedError) Unwrap() error { return ErrSizeChanged }

// chunk is a multiple of the AES block size, so only a file's last chunk
// needs padding.
const chunk = 64 << 10

// Write emits the whole stream: start header, files, header, pointer
// (Spec §13.4). Each file is read once, in archive order; its CRC and its
// ciphertext come from the same pass.
func Write(w io.Writer, l *Layout, open OpenFunc) error {
	return write(w, l, open, nil)
}

// tamper lets tests damage the IV of a file or the CRCs before the header is
// built; Write passes nil.
type tamper struct {
	iv   func(k uint64, iv []byte) []byte
	crcs func([]uint32)
}

func write(w io.Writer, l *Layout, open OpenFunc, t *tamper) error {
	if _, err := w.Write(l.StartHeader()); err != nil {
		return err
	}
	block, err := aes.NewCipher(l.keys.AESKey())
	if err != nil {
		return err
	}
	buf := make([]byte, chunk)
	crcs := make([]uint32, 0, len(l.sizes))
	for _, e := range l.entries {
		if e.Size == 0 {
			continue
		}
		k := uint64(len(crcs))
		iv := l.keys.FileIV(k)
		if t != nil && t.iv != nil {
			iv = t.iv(k, iv)
		}
		crc, err := writeFile(w, cipher.NewCBCEncrypter(block, iv), e, open, buf)
		if err != nil {
			return err
		}
		crcs = append(crcs, crc)
	}
	if t != nil && t.crcs != nil {
		t.crcs(crcs)
	}
	h, err := l.header(crcs)
	if err != nil {
		return err
	}
	h = append(h, make([]byte, pad16(int64(len(h)))-int64(len(h)))...)
	cipher.NewCBCEncrypter(block, l.keys.HeaderIV).CryptBlocks(h, h)
	if _, err := w.Write(h); err != nil {
		return err
	}
	_, err = w.Write(l.Pointer())
	return err
}

// writeFile encrypts one file, zero-padded to 16 bytes, and returns the CRC-32
// of its plaintext. A file that is shorter or longer than at the scan fails
// the run: the layout is fixed and may already be posted (Spec §13.4).
func writeFile(w io.Writer, enc cipher.BlockMode, e Entry, open OpenFunc, buf []byte) (crc uint32, err error) {
	f, err := open(e.Path)
	if err != nil {
		return 0, err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	for left := e.Size; left > 0; {
		n := int(min(int64(len(buf)), left))
		if _, err := io.ReadFull(f, buf[:n]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return 0, sizeChangedError{e.Path}
			}
			return 0, err
		}
		crc = crc32.Update(crc, crc32.IEEETable, buf[:n])
		left -= int64(n)
		if left == 0 {
			p := int(pad16(int64(n)))
			clear(buf[n:p])
			n = p
		}
		enc.CryptBlocks(buf[:n], buf[:n])
		if _, err := w.Write(buf[:n]); err != nil {
			return 0, err
		}
	}
	var one [1]byte
	switch n, err := io.ReadFull(f, one[:]); {
	case n > 0:
		return 0, sizeChangedError{e.Path}
	case !errors.Is(err, io.EOF):
		return 0, err
	}
	return crc, nil
}
