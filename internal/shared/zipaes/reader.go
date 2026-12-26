package zipaes

import (
	"errors"
	"io"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/segwin"
)

// Layout is everything about the ZIP stream that follows from the token
// alone: header, trailer, and every size. None of it needs network access.
type Layout struct {
	FileSize int64
	Ext      string

	salt   []byte
	aesKey []byte
	macKey []byte
	verify []byte
}

func NewLayout(password string, salt []byte, fileSize int64, ext string) (*Layout, error) {
	if len(salt) != SaltLen {
		return nil, errors.New(i18n.Tf("salt is %d bytes, not %d", len(salt), SaltLen))
	}
	if len(ext) != 3 {
		return nil, errors.New(i18n.Tf("extension %q is not three characters", ext))
	}
	aesKey, macKey, verify := DeriveKeys(password, salt)
	return &Layout{FileSize: fileSize, Ext: ext, salt: salt,
		aesKey: aesKey, macKey: macKey, verify: verify}, nil
}

func (l *Layout) ZipSize() int64   { return ZipSize(l.FileSize) }
func (l *Layout) fileName() string { return "stream." + l.Ext }

// Header depends only on file size, extension, and salt, so it is always
// derivable locally — even if segment 0 is lost.
func (l *Layout) Header() []byte {
	z := &Writer{fileName: l.fileName(), fileSize: l.FileSize}
	out := make([]byte, 0, DataStart)
	out = append(out, z.localHeader()...)
	out = append(out, l.salt...)
	return append(out, l.verify...)
}

// Trailer is fully derivable too — except the 10-byte HMAC before it, which
// depends on the entire ciphertext and can only be computed once everything
// has been read.
func (l *Layout) Trailer() []byte {
	z := &Writer{fileName: l.fileName(), fileSize: l.FileSize}
	cdOffset := int64(DataStart) + l.FileSize + MacLen
	out := make([]byte, 0, CentralDirLen+Zip64EOCDLen+Zip64LocLen+EOCDLen)
	out = append(out, z.centralDirectory()...)
	out = append(out, z.zip64EOCD(cdOffset, CentralDirLen)...)
	out = append(out, z.zip64Locator(cdOffset+CentralDirLen)...)
	return append(out, z.eocd()...)
}

// FetchFunc returns the i-th segment of the ZIP stream — in production an
// NNTP fetch using the message ID derived from the token.
type FetchFunc = segwin.FetchFunc

// Reader delivers video (plaintext) bytes for arbitrary ranges, fetching
// only the segments it actually needs.
//
// It satisfies io.ReaderAt and can therefore be handed unchanged to
// io.NewSectionReader and from there to http.ServeContent — range requests
// included.
type Reader struct {
	l        *Layout
	blockLen int
	w        *segwin.Window

	// Mirrors of the window's counters, written by its OnCount hook under
	// the window's lock.
	Fetched int // how many segments were actually fetched
	Hits    int // how often the cache was enough
	Filled  int // how often a segment was served as zeros
}

func NewReader(l *Layout, blockLen int, fetch FetchFunc) *Reader {
	r := &Reader{l: l, blockLen: blockLen}
	nSeg := r.NSeg()
	lastLen := int(l.ZipSize() - int64(nSeg-1)*int64(blockLen))
	r.w = segwin.New(nSeg, blockLen, lastLen, fetch)
	// Only the counter that changed is written: a prefetch storing in the
	// background must not write Filled, which a caller may be reading
	// without a lock between two reads of its own.
	r.w.OnCount(func(fetched, hits, filled int) {
		if r.Fetched != fetched {
			r.Fetched = fetched
		}
		if r.Hits != hits {
			r.Hits = hits
		}
		if r.Filled != filled {
			r.Filled = filled
		}
	})
	return r
}

// DefaultMaxRun is what Spec §8.1 recommends; see segwin.DefaultMaxRun.
const DefaultMaxRun = segwin.DefaultMaxRun

// FillMissing serves a definitively lost segment as zeros instead of failing
// the read (Spec §8.1); see segwin.Window.FillMissing.
func (r *Reader) FillMissing(is func(error) bool, maxRun int) { r.w.FillMissing(is, maxRun) }

// OnFill is told about each segment actually served as zeros; see
// segwin.Window.OnFill.
func (r *Reader) OnFill(f func(i int)) { r.w.OnFill(f) }

// OnGiveUp is told about a lost segment that was not filled because its run
// is too long (Spec §8.1); see segwin.Window.OnGiveUp.
func (r *Reader) OnGiveUp(f func(i int)) { r.w.OnGiveUp(f) }

// ReadAhead keeps depth segments beyond the one being read in flight
// (Spec §8.6); see segwin.Window.ReadAhead.
func (r *Reader) ReadAhead(depth int) { r.w.ReadAhead(depth) }

// Spec §4.3.
func (r *Reader) NSeg() int {
	bl := int64(r.blockLen)
	return int((r.l.ZipSize() + bl - 1) / bl)
}

// Size is the length of the video, not of the ZIP stream.
func (r *Reader) Size() int64 { return r.l.FileSize }

func (r *Reader) segment(i int) ([]byte, bool, error) { return r.w.Get(i) }

func (r *Reader) segLen(i int) int { return r.w.SegLen(i) }

// ReadAt fills p with video bytes starting at the plaintext offset off.
//
// The path follows Spec §8: plaintext offset -> ZIP offset (+89) -> segment
// indices -> fetch only those articles -> concatenate the ciphertext ->
// decrypt from the absolute ciphertext offset.
func (r *Reader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New(i18n.Tf("negative offset %d", off))
	}
	if off >= r.l.FileSize {
		return 0, io.EOF
	}
	// Reading past the end of the file is truncated and reported as EOF.
	want := int64(len(p))
	eof := false
	if off+want > r.l.FileSize {
		want = r.l.FileSize - off
		eof = true
	}

	zipFrom := int64(DataStart) + off
	zipTo := zipFrom + want // exclusive
	first := int(zipFrom / int64(r.blockLen))
	last := int((zipTo - 1) / int64(r.blockLen))

	filled := int64(0)
	// Destination ranges in p that came from a filled (invented) segment,
	// in copy order. XORKeyStreamAt below decrypts p as one ciphertext
	// buffer, which would turn these zero bytes into raw CTR keystream —
	// they are zeroed again, in plaintext, only once that is done.
	var zeroed [][2]int64
	for i := first; i <= last && filled < want; i++ {
		seg, wasFilled, err := r.segment(i)
		if err != nil {
			// No bytes alongside an error before XORKeyStreamAt: what p
			// holds so far is raw ciphertext, and io.SectionReader passes
			// a positive n on to http.ServeContent, which writes it.
			return 0, err
		}
		segStart := int64(i) * int64(r.blockLen)

		// The slice of this segment that falls within the range.
		from := int64(0)
		if zipFrom > segStart {
			from = zipFrom - segStart
		}
		to := int64(len(seg))
		if zipTo-segStart < to {
			to = zipTo - segStart
		}
		if from >= to {
			continue
		}
		if int(to) > len(seg) {
			return 0, errors.New(i18n.Tf("segment %d is %d bytes short", i, int(to)-len(seg)))
		}
		start := filled
		filled += int64(copy(p[filled:want], seg[from:to]))
		if wasFilled {
			zeroed = append(zeroed, [2]int64{start, filled})
		}
	}
	if filled < want {
		return 0, errors.New(i18n.Tf("only got %d of %d bytes", filled, want))
	}

	// The CTR counter follows from the absolute ciphertext offset, which is
	// also the plaintext offset — which is why any range can be read on its
	// own.
	if err := XORKeyStreamAt(r.l.aesKey, off, p[:want]); err != nil {
		return 0, err
	}
	for _, z := range zeroed {
		clear(p[z[0]:z[1]])
	}
	if eof {
		return int(want), io.EOF
	}
	return int(want), nil
}

func (r *Reader) SectionReader() *io.SectionReader {
	return io.NewSectionReader(r, 0, r.l.FileSize)
}

// AESKey exposes the derived key so a caller can decrypt on its own — e.g.
// when checking a stream assembled by someone else.
func (l *Layout) AESKey() []byte { return l.aesKey }
