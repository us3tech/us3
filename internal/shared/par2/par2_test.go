package par2

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"fmt"
	"math/rand"
	"testing"

	"github.com/akalin/gopar/rsec16"
)

// Claim 1 (Spec §7.2): the constant sequence is the powers of two of order
// 65535, and there are exactly 32768 of them — hence the block limit.
func TestConstantSequence(t *testing.T) {
	want := []uint16{2, 4, 16, 128, 256, 2048, 8192, 16384}
	got, err := par2Constants(len(want))
	if err != nil {
		t.Fatal(err)
	}
	for i := range want {
		if uint16(got[i]) != want[i] {
			t.Errorf("const[%d] = %d, want %d", i, got[i], want[i])
		}
	}

	n := 0
	for i := 0; i < 65535; i++ {
		if i%3 != 0 && i%5 != 0 && i%17 != 0 && i%257 != 0 {
			n++
		}
	}
	if n != MaxDataBlocks {
		t.Errorf("valid constants = %d, want %d", n, MaxDataBlocks)
	}
	if _, err := par2Constants(MaxDataBlocks + 1); err == nil {
		t.Error("more than 32768 constants was not rejected")
	}
	t.Logf("first constants %v, %d valid in total", want, n)
}

// Claim 2 (Research §3, Spec §7.3): incremental accumulation produces
// bit-exactly what a batch encoding over the PAR2 Vandermonde matrix does.
// The reference is rsec16, an independent implementation that holds all data
// in memory at once.
func TestIncrementalEqualsBatch(t *testing.T) {
	const (
		blockLen = 4096
		nBlocks  = 37
		recovery = 20
	)
	zipSize := int64(blockLen*nBlocks) - 1234 // last block incomplete
	geo, err := NewGeometry(zipSize, blockLen, recovery, DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	if geo.M != 1 || geo.NBlocks != nBlocks {
		t.Fatalf("unexpected geometry: %+v", geo)
	}

	data := deterministicBytes(zipSize, 1)

	// One-pass: write in irregular chunks so no chunk size accidentally
	// lines up with a block boundary.
	enc, err := NewEncoder(geo)
	if err != nil {
		t.Fatal(err)
	}
	for off, rng := 0, rand.New(rand.NewSource(7)); off < len(data); {
		n := min(1+rng.Intn(9000), len(data)-off)
		if _, err := enc.Write(data[off : off+n]); err != nil {
			t.Fatal(err)
		}
		off += n
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}

	// Batch reference: the same blocks, zero-padded, all at once.
	shards := make([][]byte, geo.NBlocks)
	for i := range shards {
		shards[i] = make([]byte, geo.Par2BlockLen)
		copy(shards[i], data[i*geo.Par2BlockLen:min((i+1)*geo.Par2BlockLen, len(data))])
	}
	coder, err := rsec16.NewCoderPAR2Vandermonde(geo.NBlocks, geo.ParityBlocks, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := coder.GenerateParity(shards)

	for r := range want {
		if !bytes.Equal(want[r], enc.Recovery()[r]) {
			t.Fatalf("recovery block %d differs from the batch reference", r)
		}
	}
	t.Logf("%d recovery blocks over %d data blocks match rsec16 bit-exactly",
		geo.ParityBlocks, geo.NBlocks)
}

// Claim 3 (Research §3): the recovery set ID is fixed after 16 KiB. Only
// that makes it possible to write recovery slice packets without buffering
// the source — every packet carries it in its header.
func TestRecoverySetIDFixedAfter16k(t *testing.T) {
	geo, err := NewGeometry(3_000_000, 65536, 10, DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := NewEncoder(geo)
	if err != nil {
		t.Fatal(err)
	}
	data := deterministicBytes(geo.ZipSize, 2)

	if _, err := enc.Write(data[:16383]); err != nil {
		t.Fatal(err)
	}
	if _, err := enc.RecoverySetID(); err == nil {
		t.Error("recovery set ID was already available before 16 KiB")
	}

	if _, err := enc.Write(data[16383:16384]); err != nil {
		t.Fatal(err)
	}
	early, err := enc.RecoverySetID()
	if err != nil {
		t.Fatalf("not available right after 16 KiB: %v", err)
	}

	if _, err := enc.Write(data[16384:]); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	late, err := enc.RecoverySetID()
	if err != nil {
		t.Fatal(err)
	}
	if early != late {
		t.Fatalf("recovery set ID changed: %x → %x", early, late)
	}
	t.Logf("recovery set ID %x fixed after 16,384 of %d bytes", early, geo.ZipSize)
}

// Claim 4 (Spec §7.4): the closed-form size formula predicts the actual
// output exactly — the reader needs no discovery.
func TestSizeFormula(t *testing.T) {
	cases := []struct {
		name                    string
		zipSize                 int64
		blockLen, recov, target int
		wantM                   int
	}{
		{"M=1, last block full", 65536 * 20, 65536, 10, DefaultTargetBlocks, 1},
		{"M=1, last block remainder", 65536*20 + 7, 65536, 10, DefaultTargetBlocks, 1},
		{"M=3, forced", 65536 * 30, 65536, 12, 10, 3},
		{"M=7, forced", 65536*61 + 5, 65536, 25, 9, 7},
		{"1% redundancy", 65536 * 50, 65536, 1, DefaultTargetBlocks, 1},
		{"100% redundancy", 65536 * 12, 65536, 100, DefaultTargetBlocks, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			geo, err := NewGeometry(c.zipSize, c.blockLen, c.recov, c.target)
			if err != nil {
				t.Fatal(err)
			}
			if geo.M != c.wantM {
				t.Fatalf("M = %d, want %d", geo.M, c.wantM)
			}
			enc, err := NewEncoder(geo)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := enc.Write(deterministicBytes(c.zipSize, 3)); err != nil {
				t.Fatal(err)
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			stream, err := enc.Stream()
			if err != nil {
				t.Fatal(err)
			}
			if int64(len(stream)) != geo.Par2Size() {
				t.Errorf("stream is %d bytes, formula says %d (difference %d)",
					len(stream), geo.Par2Size(), int64(len(stream))-geo.Par2Size())
			}
			if n := scanPackets(t, stream); n == 0 {
				t.Error("no packet found")
			}
			t.Logf("M=%d nBlocks=%d parity=%d par2Size=%d nPar2Seg=%d",
				geo.M, geo.NBlocks, geo.ParityBlocks, geo.Par2Size(), geo.NPar2Seg())
		})
	}
}

// Claim 5 (Spec §7.3): the stream is scannable packet by packet the way
// par2cmdline and MultiPar read it — find the magic, follow the length,
// check the MD5. The repeated index sets don't get in the way.
func scanPackets(t *testing.T, stream []byte) int {
	t.Helper()
	counts := map[string]int{}
	n, off := 0, 0
	for off+64 <= len(stream) {
		if !bytes.Equal(stream[off:off+8], packetMagic) {
			t.Fatalf("offset %d: no PAR2 magic — stream not gaplessly scannable", off)
		}
		length := int(binary.LittleEndian.Uint64(stream[off+8 : off+16]))
		if length%4 != 0 || off+length > len(stream) || length < 64 {
			t.Fatalf("offset %d: implausible packet length %d", off, length)
		}
		pkt := stream[off : off+length]
		if sum := md5.Sum(pkt[32:]); !bytes.Equal(sum[:], pkt[16:32]) {
			t.Fatalf("offset %d: packet MD5 doesn't match", off)
		}
		counts[string(bytes.TrimRight(pkt[48:64], "\x00"))]++
		off += length
		n++
	}
	if off != len(stream) {
		t.Fatalf("stream ends mid-packet: %d of %d bytes consumed", off, len(stream))
	}
	t.Logf("%d packets, gaplessly scannable: %v", n, counts)
	return n
}

// Claim 6 (Spec §10): the geometry of the worked-through example.
func TestGeometrySpecExample(t *testing.T) {
	const (
		fileSize = 4_699_979_776
		blockLen = 375 * 1024
		recovery = 12
	)
	geo, err := NewGeometry(fileSize+284, blockLen, recovery, DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		got  int64
		want int64
	}{
		{"M", int64(geo.M), 3},
		{"par2BlockLen", int64(geo.Par2BlockLen), 1_152_000},
		{"nBlocks", int64(geo.NBlocks), 4080},
		{"parityBlocks", int64(geo.ParityBlocks), 490},
		// The spec computes with the derived name (13 characters + ".zip").
		{"indexLen", geo.IndexLenFor("aaaaaaaaaaaaa.zip"), 81_980},
		{"recvLen", geo.RecvLen(), 1_152_068},
		{"nGroups", geo.NGroups(), 8},
		{"par2Size", geo.Par2SizeFor("aaaaaaaaaaaaa.zip"), 565_251_140},
		{"nPar2Seg", geo.NPar2SegFor("aaaaaaaaaaaaa.zip"), 1473},
	} {
		if c.got != c.want {
			t.Errorf("%s = %d, spec says %d", c.name, c.got, c.want)
		}
	}
	t.Logf("recovery buffer %d MiB, GF work %.1f TB (at M=1 it would be %.1f TB)",
		int64(geo.ParityBlocks)*int64(geo.Par2BlockLen)>>20,
		float64(geo.ZipSize)*float64(geo.ParityBlocks)/1e12,
		float64(geo.ZipSize)*float64(ceilDiv(recovery*ceilDiv(geo.ZipSize, blockLen), 100))/1e12)
}

// Claim 7 (Spec §7.1): without the factor M, large files would blow the
// PAR2 block limit; with M that cannot happen.
func TestBlockLimit(t *testing.T) {
	const zip20GB = 20_000_000_000 // as computed in Spec §7.1
	blockLen := 375 * 1024

	if _, err := NewGeometry(zip20GB, blockLen, 10, 1<<30); err == nil {
		t.Error("uncapped geometry should have blown the 32768 limit")
	} else if want := int64(52084); ceilDiv(zip20GB, int64(blockLen)) != want {
		t.Errorf("uncapped it would be %d blocks, spec names %d",
			ceilDiv(zip20GB, int64(blockLen)), want)
	} else {
		t.Logf("without capping: %v (Spec §7.1 names %d)", err, want)
	}

	geo, err := NewGeometry(zip20GB, blockLen, 10, DefaultTargetBlocks)
	if err != nil {
		t.Fatalf("failed with capping: %v", err)
	}
	if geo.NBlocks > DefaultTargetBlocks {
		t.Errorf("nBlocks = %d over the target %d", geo.NBlocks, DefaultTargetBlocks)
	}
	t.Logf("with capping: M=%d nBlocks=%d (limit %d)", geo.M, geo.NBlocks, MaxDataBlocks)
}

func deterministicBytes(n int64, seed int64) []byte {
	b := make([]byte, n)
	r := rand.New(rand.NewSource(seed))
	r.Read(b)
	return b
}

func ExampleGeometry() {
	geo, _ := NewGeometry(4_699_979_776+284, 375*1024, 12, DefaultTargetBlocks)
	fmt.Printf("M=%d nBlocks=%d parity=%d par2Size=%d nPar2Seg=%d",
		geo.M, geo.NBlocks, geo.ParityBlocks, geo.Par2Size(), geo.NPar2Seg())
	// Output: M=3 nBlocks=4080 parity=490 par2Size=565251068 nPar2Seg=1473
}

// The uploader and NZB generation precompute the split without having the
// stream. If it diverges from the actual split, the NZB entries point
// nowhere. Both paths must therefore agree.
func TestSplitMatchesThePrecomputation(t *testing.T) {
	for _, c := range []struct {
		blockLen, recovery int
		zipSize            int64
		name               string
	}{
		{65536, 10, 3_000_000, "abc123.zip"},
		{65536, 50, 1_000_000, "eawvirc2qy2pc.zip"},
		{4096, 100, 200_000, "x.zip"},
		{131072, 5, 20_000_000, "longernamefile.zip"},
	} {
		t.Run(c.name, func(t *testing.T) {
			geo, err := NewGeometry(c.zipSize, c.blockLen, c.recovery, DefaultTargetBlocks)
			if err != nil {
				t.Fatal(err)
			}
			enc, err := NewEncoderNamed(geo, c.name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := enc.Write(deterministicBytes(c.zipSize, 11)); err != nil {
				t.Fatal(err)
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			stream, err := enc.Stream()
			if err != nil {
				t.Fatal(err)
			}
			got, err := SplitOrdered(stream, c.name)
			if err != nil {
				t.Fatal(err)
			}
			want := geo.PostedLayout(c.name, c.blockLen)

			if len(got) != len(want) {
				t.Fatalf("%d files produced, %d precomputed", len(got), len(want))
			}
			// The set must describe the ZIP file, not a PAR2 file.
			if !bytes.Contains(got[0].Data, []byte(c.name)) {
				t.Errorf("the index set doesn't name %q", c.name)
			}
			if bytes.Contains(got[0].Data, []byte(c.name+".par2")) {
				t.Errorf("the index set protects %q instead of the ZIP file", c.name+".par2")
			}
			totalParts := 0
			for i := range got {
				if got[i].Name != want[i].Name {
					t.Errorf("file %d is named %q, precomputed %q", i, got[i].Name, want[i].Name)
				}
				if int64(len(got[i].Data)) != want[i].Size {
					t.Errorf("%s is %d bytes, precomputed %d",
						got[i].Name, len(got[i].Data), want[i].Size)
				}
				totalParts += want[i].Parts
			}
			if n := geo.PostedParts(c.name, c.blockLen); n != totalParts {
				t.Errorf("PostedParts says %d, sum is %d", n, totalParts)
			}
			t.Logf("%d files, %d articles: %s …", len(got), totalParts, got[0].Name)
		})
	}
}
