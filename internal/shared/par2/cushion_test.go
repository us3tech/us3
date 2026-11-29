package par2

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

func TestLostRecoveryBlocksBounds(t *testing.T) {
	geo, err := NewGeometry(4_000_000, 131072, 50, DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	const name = "abc.zip"
	parts := geo.PostedParts(name, 131072)
	var all []uint64
	for j := 0; j < parts; j++ {
		all = append(all, uint64(j))
	}
	if n := geo.LostRecoveryBlocks(name, 131072, nil); n != 0 {
		t.Errorf("nothing lost: %d blocks, expected 0", n)
	}
	if n := geo.LostRecoveryBlocks(name, 131072, all); n != geo.ParityBlocks {
		t.Errorf("everything lost: %d blocks, expected %d", n, geo.ParityBlocks)
	}
	if n := geo.LostRecoveryBlocks(name, 131072, []uint64{uint64(parts), uint64(parts) + 7}); n != 0 {
		t.Errorf("indexes past the set: %d blocks, expected 0", n)
	}
}

// The count of recovery blocks a set of lost PAR2 articles takes with it,
// checked against par2cmdline: the lost articles are zeroed in the posted
// files, and par2cmdline says how many recovery blocks it still finds.
func TestLostRecoveryBlocksMatchPar2cmdline(t *testing.T) {
	if testing.Short() {
		t.Skip("short run")
	}
	par2bin, err := exec.LookPath("par2")
	if err != nil {
		t.Skip("par2cmdline not installed (brew install par2)")
	}
	const (
		blockLen = 4096
		recovery = 60
		name     = "probe.zip"
	)
	zipSize := int64(blockLen*30) - 333
	// targetBlocks 10 gives M = 3: a recovery packet spans more than three
	// articles, and the article borders fall inside packets.
	geo, err := NewGeometry(zipSize, blockLen, recovery, 10)
	if err != nil {
		t.Fatal(err)
	}
	original := deterministicBytes(zipSize, 77)
	enc, err := NewEncoderNamed(geo, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := enc.Write(original); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	stream, err := enc.Stream()
	if err != nil {
		t.Fatal(err)
	}
	files, err := SplitOrdered(stream, name)
	if err != nil {
		t.Fatal(err)
	}
	parts := geo.PostedParts(name, blockLen)
	t.Logf("M=%d nBlocks=%d parity=%d, %d files, %d articles",
		geo.M, geo.NBlocks, geo.ParityBlocks, len(files), parts)

	available := regexp.MustCompile(`You have (\d+) recovery blocks? available`)
	for _, lost := range [][]uint64{
		{0},            // index file only
		{1},            // the first article of vol00+01
		{2, 3},         // inside vol00+01
		{8},            // straddles the two packets of vol01+02
		{5, 9, 13, 14}, // scattered
		{uint64(parts - 1)},
		{1, 2, 3, 4, 5, 6, 7, 8},
	} {
		dir := t.TempDir()
		// One damaged data block, so par2cmdline goes on to count the
		// recovery blocks it has instead of stopping at "All files are correct".
		damaged := append([]byte(nil), original...)
		clear(damaged[:blockLen])
		if err := os.WriteFile(filepath.Join(dir, name), damaged, 0o644); err != nil {
			t.Fatal(err)
		}
		gone := map[uint64]bool{}
		for _, j := range lost {
			gone[j] = true
		}
		j := uint64(0)
		for _, f := range files {
			data := append([]byte(nil), f.Data...)
			for off := 0; off < len(data); off += blockLen {
				if gone[j] {
					clear(data[off:min(off+blockLen, len(data))])
				}
				j++
			}
			if err := os.WriteFile(filepath.Join(dir, f.Name), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// Index file lost too: par2cmdline still reads the copies in the volumes.
		target := name + ".par2"
		if gone[0] {
			target = files[1].Name
		}
		cmd := exec.Command(par2bin, "verify", target)
		cmd.Dir = dir
		out, _ := cmd.CombinedOutput()
		var have int
		if m := available.FindSubmatch(out); m != nil {
			have, _ = strconv.Atoi(string(m[1]))
		} else {
			t.Fatalf("lost %v: no recovery block count in par2cmdline's output:\n%s", lost, indent(string(out)))
		}
		want := geo.ParityBlocks - have
		t.Logf("lost articles %v: par2cmdline finds %d of %d recovery blocks", lost, have, geo.ParityBlocks)
		if got := geo.LostRecoveryBlocks(name, blockLen, lost); got != want {
			t.Errorf("lost %v: %d recovery blocks lost, par2cmdline finds %d of %d (%d lost)",
				lost, got, have, geo.ParityBlocks, want)
		}
	}
}

// A data block spans M posting segments. When ceil(articles/M) rounds up,
// articles/NBlocks falls below M, and dividing by that sends segments to the
// wrong blocks.
func TestLostDataBlocksUseM(t *testing.T) {
	const blockLen = 4096
	geo, err := NewGeometry(22*blockLen, blockLen, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	if geo.M != 3 || geo.NBlocks != 8 {
		t.Fatalf("M=%d nBlocks=%d, the test needs M=3 nBlocks=8", geo.M, geo.NBlocks)
	}
	for _, c := range []struct {
		lost []uint64
		want int
	}{
		{nil, 0},
		{[]uint64{2, 3}, 2},    // blocks 0 and 1
		{[]uint64{3, 4, 5}, 1}, // all of block 1
		{[]uint64{21}, 1},      // the short last block
		{[]uint64{0, 3, 6, 9, 12, 15, 18, 21}, 8},
		{[]uint64{22, 40}, 0}, // past the set
	} {
		if got := geo.LostDataBlocks(c.lost); got != c.want {
			t.Errorf("segments %v: %d data blocks lost, expected %d", c.lost, got, c.want)
		}
	}
}
