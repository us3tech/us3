package sevenz

import (
	"bytes"
	"runtime"
	"testing"
)

// FuzzParseHeader feeds arbitrary bytes to the reader as if they were a
// decrypted header (Spec §13.8, step 4): it must neither panic nor allocate
// by counts the input merely claims.
func FuzzParseHeader(f *testing.F) {
	zero := make([]byte, 16)
	k := Keys{Salt: zero, HeaderIV: zero, FileIV: func(uint64) []byte { return zero }}
	for _, set := range sizeSets() {
		l, err := NewLayout(arrangedOrNil(set), k)
		if err != nil {
			continue
		}
		h, err := l.header(make([]uint32, len(l.sizes)))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(h)
	}
	f.Add([]byte{0x01, 0x04, 0x06, 0x00, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x7F})
	f.Add(bytes.Repeat([]byte{0xFF}, 64))

	f.Fuzz(func(t *testing.T, data []byte) {
		var (
			entries []Entry
			crcs    []uint32
			err     error
		)
		allocBound(t, len(data), func() { entries, crcs, err = parseHeader(data) })
		if err != nil {
			return
		}
		var dataLen int64
		for _, e := range entries {
			dataLen += pad16(e.Size)
		}
		padded := append(bytes.Clone(data), make([]byte, pad16(int64(len(data)))-int64(len(data)))...)
		l, got, err := readDirectory(padded, int64(len(data)), dataLen, k)
		if err != nil {
			return
		}
		h, err := l.header(got)
		if err != nil || !bytes.Equal(h, data) || len(crcs) != len(got) {
			t.Fatalf("accepted a header that does not rebuild to itself")
		}
	})
}

// allocBound fails t when f allocates more than about 64 bytes per input
// byte: a parser must not size anything by a count the input merely claims.
func allocBound(t *testing.T, n int, f func()) {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	if grew := after.TotalAlloc - before.TotalAlloc; grew > uint64(64*n+1<<16) {
		t.Fatalf("%d input bytes allocated %d", n, grew)
	}
}

func seedPointers(f *testing.F) {
	zero := make([]byte, 16)
	k := Keys{Salt: zero, HeaderIV: zero, FileIV: func(uint64) []byte { return zero }}
	for _, set := range sizeSets() {
		if l, err := NewLayout(arrangedOrNil(set), k); err == nil {
			f.Add(l.Pointer())
		}
	}
	f.Add(bytes.Repeat([]byte{0xFF}, 80))
}

// FuzzParsePointer: the pointer is read before any key check (Spec §13.8,
// step 3), so it is untrusted input as much as the header.
func FuzzParsePointer(f *testing.F) {
	seedPointers(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		allocBound(t, len(data), func() {
			dataLen, hLen, salt, iv, err := parsePointer(data)
			if err == nil && !bytes.Equal(pointer(dataLen, hLen, salt, iv), data) {
				t.Fatal("accepted a pointer that does not rebuild to itself")
			}
		})
	})
}

// FuzzDirFrom serves arbitrary bytes as the last segment of a stream whose
// size makes them its tail.
func FuzzDirFrom(f *testing.F) {
	seedPointers(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		const blockLen = 1024
		if len(data) > blockLen {
			data = data[:blockLen]
		}
		streamSize := int64(4*blockLen + len(data))
		fetch := func(i int) ([]byte, error) {
			if i == 4 {
				return data, nil
			}
			return make([]byte, blockLen), nil
		}
		allocBound(t, len(data)+blockLen, func() {
			from, err := DirFrom(streamSize, blockLen, fetch)
			if err == nil && (from < 0 || from > 4) {
				t.Fatalf("DirFrom = %d for a stream of 5 segments", from)
			}
		})
	})
}

func arrangedOrNil(entries []Entry) []Entry {
	a, err := Arrange(entries)
	if err != nil {
		return nil
	}
	return a
}
