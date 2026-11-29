package par2

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// source builds a deterministic byte stream — the same input on every run,
// so a difference in the output can only come from the encoding.
func source(n int) []byte {
	b := make([]byte, n)
	r := rand.New(rand.NewSource(1))
	r.Read(b)
	return b
}

// A recovery set computed group by group has to come out byte-identical to
// one computed in a single pass. That equality is what lets a run split the
// work when the blocks don't fit in memory: each group holds only its own
// slice of them, and the groups are simply concatenated (spec §7.3).
func TestGroupedEncodingEqualsSinglePass(t *testing.T) {
	data := source(512 * 1024)
	geo, err := NewGeometry(int64(len(data)), 1024, 20, 512)
	if err != nil {
		t.Fatal(err)
	}
	if geo.ParityBlocks <= IndexGroupSize {
		t.Fatalf("%d recovery blocks — the test needs more than %d, or it only "+
			"ever sees a single group", geo.ParityBlocks, IndexGroupSize)
	}

	full, err := NewEncoder(geo)
	if err != nil {
		t.Fatal(err)
	}
	full.Write(data)
	if err := full.Close(); err != nil {
		t.Fatal(err)
	}
	want, err := full.Stream()
	if err != nil {
		t.Fatal(err)
	}

	// Group sizes that have nothing to do with IndexGroupSize are the
	// point: the pass size follows the memory budget, so it will rarely be
	// a neat multiple of 64. 7 and 100 straddle an index boundary, 64 sits
	// exactly on it, 1 is the degenerate case.
	for _, size := range []int{IndexGroupSize, 7, 100, 1} {
		var got []byte
		groups := 0
		for from := 0; from < geo.ParityBlocks; from += size {
			to := min(from+size, geo.ParityBlocks)
			e, err := NewEncoderRange(geo, DefaultFileName, Range{From: from, To: to})
			if err != nil {
				t.Fatal(err)
			}
			e.Write(data)
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			part, err := e.Stream()
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, part...)
			groups++
		}
		if groups < 2 {
			t.Fatalf("group size %d gives a single group — that proves nothing", size)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("group size %d: %d groups give %d bytes, one pass gives %d — "+
				"the streams differ", size, groups, len(got), len(want))
		}
	}
}

// The blocks of a group have to match what the full encoder computed for
// exactly those positions. Comparing the streams alone could hide an error
// that shifts index packets and recovery data in the same way.
func TestGroupHoldsTheSameBlocksAsTheWhole(t *testing.T) {
	data := source(512 * 1024)
	geo, err := NewGeometry(int64(len(data)), 1024, 20, 512)
	if err != nil {
		t.Fatal(err)
	}

	full, err := NewEncoder(geo)
	if err != nil {
		t.Fatal(err)
	}
	full.Write(data)
	if err := full.Close(); err != nil {
		t.Fatal(err)
	}

	// The second group, not the first: only there does a wrong exponent
	// offset show up — a group starting at 0 would look right even if the
	// offset were ignored entirely.
	from, to := IndexGroupSize, geo.ParityBlocks
	if from >= to {
		t.Fatalf("%d recovery blocks — too few for a second group", geo.ParityBlocks)
	}
	part, err := NewEncoderRange(geo, DefaultFileName, Range{From: from, To: to})
	if err != nil {
		t.Fatal(err)
	}
	part.Write(data)
	if err := part.Close(); err != nil {
		t.Fatal(err)
	}

	for i, block := range part.Recovery() {
		if !bytes.Equal(block, full.Recovery()[from+i]) {
			t.Errorf("block %d of the group does not match block %d of the whole",
				i, from+i)
		}
	}
}

// A group outside the set, or an empty one, is a caller's mistake and has
// to be refused — an encoder that silently computed nothing would produce a
// set missing blocks nobody notices until a repair fails.
func TestGroupOutsideTheSetIsRefused(t *testing.T) {
	geo, err := NewGeometry(200*1024, 1024, 30, 256)
	if err != nil {
		t.Fatal(err)
	}
	for _, rng := range []Range{
		{From: 0, To: 0},                    // empty
		{From: 5, To: 5},                    // empty, further in
		{From: -1, To: 4},                   // before the start
		{From: 0, To: geo.ParityBlocks + 1}, // past the end
		{From: 9, To: 4},                    // inverted
	} {
		if _, err := NewEncoderRange(geo, DefaultFileName, rng); err == nil {
			t.Errorf("group %d..%d was accepted", rng.From, rng.To)
		}
	}

	// An offset start, on the other hand, is legitimate — that is what
	// lets the pass size follow the memory budget.
	if _, err := NewEncoderRange(geo, DefaultFileName, Range{From: 1, To: 9}); err != nil {
		t.Errorf("group 1..9 was refused: %v", err)
	}
}

// The group tests above compare two of our own computations — that shows
// consistency, not correctness. So the set assembled from
// groups goes to par2cmdline, which shares no code with us: if the
// exponents or the index positions were wrong, it would refuse the set or
// repair to something else.
func TestPar2cmdlineAcceptsAGroupedSet(t *testing.T) {
	if testing.Short() {
		t.Skip("short run")
	}
	par2bin, err := exec.LookPath("par2")
	if err != nil {
		t.Skip("par2cmdline not installed (brew install par2)")
	}

	const (
		blockLen = 1024
		recovery = 20
		name     = "grouped.zip"
	)
	dir := t.TempDir()
	data := source(512 * 1024)
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}

	geo, err := NewGeometry(int64(len(data)), blockLen, recovery, 512)
	if err != nil {
		t.Fatal(err)
	}
	if geo.ParityBlocks <= IndexGroupSize {
		t.Fatalf("%d recovery blocks — one group would prove nothing", geo.ParityBlocks)
	}

	// Exactly the path a memory-constrained run would take: one pass per
	// group over the same reproducible stream.
	// A pass size that straddles the index boundaries, because that is what
	// a memory budget produces in practice.
	const perPass = 37
	var stream []byte
	groups := 0
	for from := 0; from < geo.ParityBlocks; from += perPass {
		to := min(from+perPass, geo.ParityBlocks)
		e, err := NewEncoderRange(geo, name, Range{From: from, To: to})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		part, err := e.Stream()
		if err != nil {
			t.Fatal(err)
		}
		stream = append(stream, part...)
		groups++
	}

	files, err := SplitOrdered(stream, name)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f.Name), f.Data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d groups, %d recovery blocks, %d PAR2 files",
		groups, geo.ParityBlocks, len(files))

	run := func(args ...string) (string, error) {
		cmd := exec.Command(par2bin, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	indexFile := name + ".par2"

	out, err := run("verify", indexFile)
	if err != nil {
		t.Fatalf("verify failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "All files are correct") {
		t.Errorf("no \"All files are correct\":\n%s", indent(out))
	}

	// Damage a block that only a late group's recovery data can restore —
	// a wrong exponent in group two would show up exactly here.
	damaged := append([]byte(nil), data...)
	for i := 100 * blockLen; i < 101*blockLen; i++ {
		damaged[i] ^= 0xFF
	}
	if err := os.WriteFile(filepath.Join(dir, name), damaged, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("verify", indexFile); err == nil {
		t.Errorf("the damage went unnoticed:\n%s", indent(out))
	} else if !strings.Contains(out, "Repair is possible") {
		t.Errorf("repair not considered possible:\n%s", indent(out))
	}

	if out, err := run("repair", indexFile); err != nil {
		t.Fatalf("repair failed: %v\n%s", err, out)
	} else if !strings.Contains(out, "Repair complete") {
		t.Errorf("no \"Repair complete\":\n%s", indent(out))
	}
	repaired, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(repaired, data) {
		t.Fatal("the repaired file is not bit-identical to the original")
	}
	t.Log("par2cmdline: grouped set verified, damage repaired, bit-identical")
}
