package zipaes

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"
)

const testPassword = "ozQ3csNcX6wgO1Mc37pkcWSRwUo75dkZVmHyoMwqQpE" // Spec §10

var testSalt = []byte{
	0xBD, 0x56, 0x23, 0x60, 0x2F, 0x14, 0x4F, 0xB7,
	0x2A, 0x0F, 0xF8, 0x9D, 0x97, 0x8A, 0xE1, 0x94,
} // Spec §10

func build(t testing.TB, plain []byte, ext string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := NewWriter(&buf, testPassword, testSalt, int64(len(plain)), ext)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Claim 1 (Spec §4.1/§4.3): the individual sections add up to 284, and the
// first ciphertext byte sits at offset 89.
func TestConstants(t *testing.T) {
	sum := LocalHeaderLen + SaltLen + PwVerifyLen + MacLen +
		CentralDirLen + Zip64EOCDLen + Zip64LocLen + EOCDLen
	if sum != 284 {
		t.Errorf("sum of sections = %d, spec says 284", sum)
	}
	if Overhead != 284 {
		t.Errorf("Overhead = %d", Overhead)
	}
	if DataStart != 89 {
		t.Errorf("DataStart = %d, spec says 89", DataStart)
	}
}

// Claim 2 (Spec §4.3): zipSize = fileSize + 284, for arbitrary sizes.
func TestZipSizeFormula(t *testing.T) {
	for _, n := range []int{0, 1, 15, 16, 17, 4095, 100_000} {
		plain := deterministic(n, 1)
		got := int64(len(build(t, plain, "mkv")))
		if want := ZipSize(int64(n)); got != want {
			t.Errorf("fileSize %d: stream is %d bytes, formula says %d", n, got, want)
		}
	}
}

// Claim 3 (Spec §4.1): every section has exactly the stated length and the
// prescribed field values.
func TestSectionSizes(t *testing.T) {
	const n = 1000
	z := build(t, deterministic(n, 2), "mkv")

	if got := string(z[0:4]); got != "PK\x03\x04" {
		t.Fatalf("no local file header signature: %q", got)
	}
	nameLen := binary.LittleEndian.Uint16(z[26:28])
	extraLen := binary.LittleEndian.Uint16(z[28:30])
	if got := 30 + int(nameLen) + int(extraLen); got != LocalHeaderLen {
		t.Errorf("local header = %d bytes (30+%d+%d), spec says %d",
			got, nameLen, extraLen, LocalHeaderLen)
	}
	if nameLen != 10 {
		t.Errorf("file name %d bytes, spec requires exactly 10", nameLen)
	}
	if got := string(z[30 : 30+nameLen]); got != "stream.mkv" {
		t.Errorf("file name = %q", got)
	}

	// AE-2 requires CRC-32 = 0 in the header.
	if crc := binary.LittleEndian.Uint32(z[14:18]); crc != 0 {
		t.Errorf("CRC-32 in header = %08x, AE-2 requires 0", crc)
	}
	if m := binary.LittleEndian.Uint16(z[8:10]); m != methodAES {
		t.Errorf("method = %d, want %d", m, methodAES)
	}
	// Extra field order: ZIP64 first, then AES (Spec §4.1).
	ex := z[30+int(nameLen) : LocalHeaderLen]
	if id := binary.LittleEndian.Uint16(ex[0:2]); id != 0x0001 {
		t.Errorf("first extra field = %04x, want ZIP64 (0001)", id)
	}
	if id := binary.LittleEndian.Uint16(ex[20:22]); id != 0x9901 {
		t.Errorf("second extra field = %04x, want AES (9901)", id)
	}
	if v := binary.LittleEndian.Uint16(ex[24:26]); v != aesVendorAE2 {
		t.Errorf("vendor version = %d, want 2 (AE-2)", v)
	}
	if s := ex[28]; s != aesStrength256 {
		t.Errorf("strength = %d, want 3 (AES-256)", s)
	}
	if m := binary.LittleEndian.Uint16(ex[29:31]); m != methodStore {
		t.Errorf("real method = %d, want 0 (STORE)", m)
	}

	// Check the trailing records from the bottom up.
	tail := map[string]struct {
		sig    string
		length int
	}{
		"EOCD":          {"PK\x05\x06", EOCDLen},
		"ZIP64 locator": {"PK\x06\x07", Zip64LocLen},
		"ZIP64 EOCD":    {"PK\x06\x06", Zip64EOCDLen},
	}
	off := len(z)
	for _, name := range []string{"EOCD", "ZIP64 locator", "ZIP64 EOCD"} {
		c := tail[name]
		off -= c.length
		if got := string(z[off : off+4]); got != c.sig {
			t.Errorf("%s: signature %q at offset %d, want %q", name, got, off, c.sig)
		}
	}
	off -= CentralDirLen
	if got := string(z[off : off+4]); got != "PK\x01\x02" {
		t.Errorf("central directory: signature %q at offset %d", got, off)
	}
	if want := DataStart + n + MacLen; off != want {
		t.Errorf("central directory starts at %d, want %d", off, want)
	}
}

// Claim 4 (Spec §4.2/§8): every byte is independently decryptable — the
// foundation of random access while streaming.
func TestRandomAccess(t *testing.T) {
	const n = 100_000
	plain := deterministic(n, 3)
	z := build(t, plain, "mp4")
	aesKey, _, _ := DeriveKeys(testPassword, testSalt)

	// A slice from the middle of the video, without reading the start —
	// deliberately not on an AES block boundary.
	for _, r := range []struct{ off, length int }{
		{0, 16}, {1, 1}, {15, 2}, {16, 16}, {4097, 1000}, {n - 1, 1},
		{DataStart % 16, 33}, {50_000 - 7, 12345},
	} {
		zipOff := DataStart + r.off // Spec §4.3: zipOff(v) = 89 + v
		ct := make([]byte, r.length)
		copy(ct, z[zipOff:zipOff+r.length])
		if err := XORKeyStreamAt(aesKey, int64(r.off), ct); err != nil {
			t.Fatal(err)
		}
		if want := plain[r.off : r.off+r.length]; !bytes.Equal(ct, want) {
			t.Errorf("offset %d, length %d: decrypted wrong", r.off, r.length)
		}
	}
}

// Claim 5 (Spec §9.1, rule 2): a repaired repost must be byte-identical.
// That requires nothing variable in the stream.
func TestDeterministic(t *testing.T) {
	plain := deterministic(5000, 4)
	a := build(t, plain, "mkv")
	b := build(t, plain, "mkv")
	if !bytes.Equal(a, b) {
		t.Fatal("two runs produced different streams")
	}

	// Writing in chunks must not change anything either.
	var buf bytes.Buffer
	w, err := NewWriter(&buf, testPassword, testSalt, int64(len(plain)), "mkv")
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(9))
	for off := 0; off < len(plain); {
		n := min(1+rng.Intn(777), len(plain)-off)
		if _, err := w.Write(plain[off : off+n]); err != nil {
			t.Fatal(err)
		}
		off += n
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, buf.Bytes()) {
		t.Error("chunked writing produced a different stream")
	}
}

// The writer must honor the announced size, or all derived segment indices
// go wrong.
func TestSizeMismatchIsCaught(t *testing.T) {
	var buf bytes.Buffer
	w, err := NewWriter(&buf, testPassword, testSalt, 100, "mkv")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(make([]byte, 99)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err == nil {
		t.Error("short stream went unnoticed")
	}
}

func deterministic(n int, seed int64) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// Claim 6 (Spec §4.3/§8): the complete read path. An HTTP range on the
// video becomes ZIP offsets, then segment indices; only those segments are
// fetched, assembled, and decrypted from the absolute ciphertext offset.
// This is exactly how the Reader operates.
func TestReaderPathFromSegments(t *testing.T) {
	const (
		n        = 3_000_000
		blockLen = 384_000 // Spec §10
	)
	plain := deterministic(n, 21)
	z := build(t, plain, "mkv")
	aesKey, _, _ := DeriveKeys(testPassword, testSalt)

	// The stream as it lies in articles.
	segment := func(i int) []byte {
		off := i * blockLen
		return z[off:min(off+blockLen, len(z))]
	}
	nSeg := (len(z) + blockLen - 1) / blockLen

	for _, r := range []struct{ off, length int }{
		{0, 1},                 // very first video byte
		{0, 500_000},           // across a segment boundary
		{383_910, 200},         // exactly on the first boundary
		{1_234_567, 654_321},   // right in the middle, across several segments
		{n - 1, 1},             // very last video byte
		{n - 100_000, 100_000}, // tail
	} {
		zipFrom := DataStart + r.off // zipOff(v) = 89 + v
		zipTo := zipFrom + r.length  // exclusive
		first, last := zipFrom/blockLen, (zipTo-1)/blockLen
		if last >= nSeg {
			t.Fatalf("segment %d outside %d", last, nSeg)
		}

		// Fetch and concatenate only the needed segments.
		var buf bytes.Buffer
		for i := first; i <= last; i++ {
			buf.Write(segment(i))
		}
		// Jump to the right spot within the first segment.
		ct := buf.Bytes()[zipFrom-first*blockLen:][:r.length]

		out := make([]byte, len(ct))
		copy(out, ct)
		// CTR counter from the absolute ciphertext offset (zipOff - 89).
		if err := XORKeyStreamAt(aesKey, int64(zipFrom-DataStart), out); err != nil {
			t.Fatal(err)
		}
		if want := plain[r.off : r.off+r.length]; !bytes.Equal(out, want) {
			t.Errorf("range [%d,+%d): %d segments (%d..%d) produced wrong bytes",
				r.off, r.length, last-first+1, first, last)
			continue
		}
		t.Logf("range [%d,+%d) -> segments %d..%d, %d of %d fetched",
			r.off, r.length, first, last, last-first+1, nSeg)
	}
}

// The numbers from Spec §10 must come out of this writer.
func TestSpecExampleSize(t *testing.T) {
	const fileSize = 4_699_979_776
	if got, want := ZipSize(fileSize), int64(4_699_980_060); got != want {
		t.Errorf("zipSize = %d, Spec §10 says %d", got, want)
	}
	const blockLen = 375 * 1024
	if got, want := (ZipSize(fileSize)+blockLen-1)/blockLen, int64(12_240); got != want {
		t.Errorf("nSeg = %d, Spec §10 says %d", got, want)
	}
}
