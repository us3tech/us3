package par2

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"testing"
)

// dataBlocks cuts a stream into the blocks the encoder saw, zero-padding
// the last one exactly as PAR2 does.
func dataBlocks(data []byte, geo Geometry) map[int][]byte {
	out := make(map[int][]byte, geo.NBlocks)
	for i := 0; i < geo.NBlocks; i++ {
		b := make([]byte, geo.Par2BlockLen)
		copy(b, data[min(i*geo.Par2BlockLen, len(data)):min((i+1)*geo.Par2BlockLen, len(data))])
		out[i] = b
	}
	return out
}

func recoveryBlocks(enc *Encoder) map[int][]byte {
	out := make(map[int][]byte)
	for i, b := range enc.Recovery() {
		out[enc.Range().From+i] = b
	}
	return out
}

// The point of the whole PAR2 set: getting data back that no longer exists
// anywhere else. Without this, "PAR2 only" stays a warning the service can
// report but not act on (docs/daemon-analysis.md §9).
func TestRepairReconstructsMissingBlocks(t *testing.T) {
	data := source(200 * 1024)
	geo, err := NewGeometry(int64(len(data)), 1024, 30, 256)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := NewEncoder(geo)
	if err != nil {
		t.Fatal(err)
	}
	enc.Write(data)
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}

	all := dataBlocks(data, geo)
	recovery := recoveryBlocks(enc)

	// Three blocks gone, among them the last — the padded one, where an
	// off-by-one in the padding would show up.
	missing := []int{0, 7, geo.NBlocks - 1}
	have := map[int][]byte{}
	for i, b := range all {
		have[i] = b
	}
	for _, i := range missing {
		delete(have, i)
	}

	got, err := Repair(geo.NBlocks, geo.Par2BlockLen, have, recovery, missing)
	if err != nil {
		t.Fatalf("Repair: %v", err)
	}
	for _, i := range missing {
		if !bytes.Equal(got[i], all[i]) {
			t.Errorf("block %d was not reconstructed correctly", i)
		}
	}
}

// Exactly as many recovery blocks as gaps is the tight case — the one a
// repair actually runs into.
func TestRepairWorksAtTheLimit(t *testing.T) {
	data := source(200 * 1024)
	geo, err := NewGeometry(int64(len(data)), 1024, 30, 256)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := NewEncoder(geo)
	if err != nil {
		t.Fatal(err)
	}
	enc.Write(data)
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}

	all := dataBlocks(data, geo)
	full := recoveryBlocks(enc)

	// As many gaps as there are recovery blocks, and only those blocks
	// available.
	missing := make([]int, 0, geo.ParityBlocks)
	for i := 0; i < geo.ParityBlocks; i++ {
		missing = append(missing, i*2)
	}
	have := map[int][]byte{}
	for i, b := range all {
		have[i] = b
	}
	for _, i := range missing {
		delete(have, i)
	}

	got, err := Repair(geo.NBlocks, geo.Par2BlockLen, have, full, missing)
	if err != nil {
		t.Fatalf("Repair with %d gaps and %d recovery blocks: %v",
			len(missing), len(full), err)
	}
	for _, i := range missing {
		if !bytes.Equal(got[i], all[i]) {
			t.Errorf("block %d was not reconstructed correctly", i)
		}
	}
}

// More gaps than recovery blocks cannot be repaired. Saying so is the
// whole point — a repair that quietly returned garbage would write a
// corrupt stream over a merely incomplete one.
func TestRepairRefusesWhatItCannotCarry(t *testing.T) {
	data := source(200 * 1024)
	geo, err := NewGeometry(int64(len(data)), 1024, 30, 256)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := NewEncoder(geo)
	if err != nil {
		t.Fatal(err)
	}
	enc.Write(data)
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}

	all := dataBlocks(data, geo)
	recovery := recoveryBlocks(enc)

	missing := make([]int, 0, geo.ParityBlocks+1)
	for i := 0; i <= geo.ParityBlocks; i++ {
		missing = append(missing, i)
	}
	have := map[int][]byte{}
	for i, b := range all {
		have[i] = b
	}
	for _, i := range missing {
		delete(have, i)
	}

	if _, err := Repair(geo.NBlocks, geo.Par2BlockLen, have, recovery, missing); err == nil {
		t.Fatalf("%d gaps against %d recovery blocks were accepted",
			len(missing), len(recovery))
	}
}

// An incomplete inventory of present blocks would give a wrong result that
// looks right — every remaining block silently counted as zero.
func TestRepairRefusesAnIncompleteInventory(t *testing.T) {
	data := source(200 * 1024)
	geo, err := NewGeometry(int64(len(data)), 1024, 30, 256)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := NewEncoder(geo)
	if err != nil {
		t.Fatal(err)
	}
	enc.Write(data)
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}

	have := dataBlocks(data, geo)
	delete(have, 3) // gone, but not declared missing
	delete(have, 5)

	if _, err := Repair(geo.NBlocks, geo.Par2BlockLen, have,
		recoveryBlocks(enc), []int{5}); err == nil {
		t.Fatal("an inventory with an undeclared gap was accepted")
	}
}

// The tests above check our encoder against our repair — consistency, not
// correctness. This one takes a set par2cmdline built, with its
// own GF arithmetic and its own serialization, and reconstructs data blocks
// from it. If our constant order, exponent reading or matrix were wrong,
// the reconstruction would come out as noise.
func TestRepairReconstructsAPar2cmdlineSet(t *testing.T) {
	if testing.Short() {
		t.Skip("short run")
	}
	par2bin, err := exec.LookPath("par2")
	if err != nil {
		t.Skip("par2cmdline not installed (brew install par2)")
	}

	const (
		blockLen = 2048
		blocks   = 20
		name     = "foreign.dat"
	)
	dir := t.TempDir()
	data := source(blockLen * blocks)
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}

	// -s block size, -c recovery block count, -n1 keeps it to one volume file.
	cmd := exec.Command(par2bin, "create",
		"-s"+strconv.Itoa(blockLen), "-c8", "-n1", name)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("par2 create: %v\n%s", err, out)
	}

	var stream []byte
	entries, err := filepath.Glob(filepath.Join(dir, "*.par2"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(entries)
	for _, f := range entries {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		stream = append(stream, b...)
	}

	inv, err := ReadInventory(stream)
	if err != nil {
		t.Fatalf("ReadInventory: %v", err)
	}
	if inv.BlockLen != blockLen {
		t.Fatalf("block size %d, expected %d", inv.BlockLen, blockLen)
	}
	if inv.NBlocks != blocks {
		t.Fatalf("%d data blocks, expected %d", inv.NBlocks, blocks)
	}
	if len(inv.Recovery) < 3 {
		t.Fatalf("%d recovery blocks — too few for the test", len(inv.Recovery))
	}
	t.Logf("par2cmdline set: %d blocks of %d bytes, %d recovery blocks",
		inv.NBlocks, inv.BlockLen, len(inv.Recovery))

	all := map[int][]byte{}
	for i := 0; i < inv.NBlocks; i++ {
		b := make([]byte, inv.BlockLen)
		copy(b, data[i*inv.BlockLen:(i+1)*inv.BlockLen])
		all[i] = b
	}

	missing := []int{2, 11, inv.NBlocks - 1}
	have := map[int][]byte{}
	for i, b := range all {
		have[i] = b
	}
	for _, i := range missing {
		delete(have, i)
	}

	got, err := Repair(inv.NBlocks, inv.BlockLen, have, inv.Recovery, missing)
	if err != nil {
		t.Fatalf("Repair on the foreign set: %v", err)
	}
	for _, i := range missing {
		if !bytes.Equal(got[i], all[i]) {
			t.Errorf("block %d from the par2cmdline set was not reconstructed correctly", i)
		}
	}
}

// PAR2 data pulled out of Usenet has holes where articles are gone, and a
// hole falls in the middle of a packet. A reader that walked the stream
// strictly from front to back would stop at the first one and report
// nothing behind it — including recovery blocks that are perfectly intact.
func TestInventorySurvivesHolesInTheStream(t *testing.T) {
	data := source(200 * 1024)
	geo, err := NewGeometry(int64(len(data)), 1024, 30, 256)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := NewEncoder(geo)
	if err != nil {
		t.Fatal(err)
	}
	enc.Write(data)
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	stream, err := enc.Stream()
	if err != nil {
		t.Fatal(err)
	}

	whole, err := ReadInventory(stream)
	if err != nil {
		t.Fatal(err)
	}

	// Punch out a chunk the size of an article, right across a packet
	// boundary somewhere in the middle.
	const holeLen = 4096
	start := len(stream) / 3
	damaged := append([]byte(nil), stream...)
	for i := start; i < start+holeLen && i < len(damaged); i++ {
		damaged[i] ^= 0xFF
	}

	inv, err := ReadInventory(damaged)
	if err != nil {
		t.Fatalf("a stream with a hole was rejected outright: %v", err)
	}
	if inv.BlockLen != whole.BlockLen || inv.NBlocks != whole.NBlocks {
		t.Errorf("geometry lost: %d/%d instead of %d/%d",
			inv.BlockLen, inv.NBlocks, whole.BlockLen, whole.NBlocks)
	}
	if len(inv.Recovery) == 0 {
		t.Fatal("not a single recovery block survived the hole")
	}
	if len(inv.Recovery) >= len(whole.Recovery) {
		t.Errorf("%d recovery blocks despite the hole, %d without it — the damage "+
			"went unnoticed", len(inv.Recovery), len(whole.Recovery))
	}
	// What does come back has to be intact: a block read across a damaged
	// packet would repair to noise.
	for exp, block := range inv.Recovery {
		if !bytes.Equal(block, whole.Recovery[exp]) {
			t.Errorf("recovery block %d came back altered", exp)
		}
	}
}
