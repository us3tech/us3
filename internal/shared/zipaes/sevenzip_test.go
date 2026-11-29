package zipaes

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Claim (Spec §1, §8.7): all articles concatenated in order yield a valid
// ZIP file that opens with standard tools and the password. That is the
// legacy promise of the whole format — and until now it was only asserted.
//
// The counter-check is 7-Zip, exactly the tool the spec invokes. The test
// password is public in Spec §10, so passing it on the command line here is
// harmless.
func TestSevenZipOpensTheFile(t *testing.T) {
	sevenZip := lookup7z(t)

	dir := t.TempDir()
	plain := deterministic(200_000, 11)
	zipPath := filepath.Join(dir, "stream.zip")
	if err := os.WriteFile(zipPath, build(t, plain, "mkv"), 0o644); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) (string, error) {
		cmd := exec.Command(sevenZip, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// 1) Integrity test — also checks the AE-2 HMAC over the whole stream.
	out, err := run("t", "-p"+testPassword, zipPath)
	if err != nil {
		t.Fatalf("7-Zip rejects the file: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Everything is Ok") {
		t.Errorf("no %q:\n%s", "Everything is Ok", out)
	}
	t.Logf("integrity test passed")

	// 2) Metadata — does 7-Zip see what the spec prescribes?
	out, err = run("l", "-slt", "-p"+testPassword, zipPath)
	if err != nil {
		t.Fatalf("listing failed: %v\n%s", err, out)
	}
	for _, want := range []string{"Path = stream.mkv", "Method = AES-256", "Encrypted = +"} {
		if !strings.Contains(out, want) {
			t.Errorf("metadata does not contain %q", want)
		}
	}
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "Path =") || strings.HasPrefix(l, "Size =") ||
			strings.HasPrefix(l, "Method =") || strings.HasPrefix(l, "Encrypted =") ||
			strings.HasPrefix(l, "Modified =") {
			t.Logf("  %s", l)
		}
	}

	// 3) Extract and compare bit for bit.
	cmd := exec.Command(sevenZip, "x", "-p"+testPassword, "-so", zipPath)
	cmd.Dir = dir
	var got, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &got, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("extraction failed: %v\n%s", err, stderr.String())
	}
	if !bytes.Equal(got.Bytes(), plain) {
		t.Fatalf("extracted content differs: %d bytes instead of %d", got.Len(), len(plain))
	}
	t.Logf("extracted content is bit-identical to the original (%d bytes)", len(plain))

	// 4) A wrong password must fail — otherwise the verifier would be
	// worthless.
	if out, err := run("t", "-pwrong", zipPath); err == nil {
		t.Errorf("wrong password was accepted:\n%s", out)
	} else {
		t.Logf("wrong password rejected")
	}
}

// The legacy path requires the file to open even when it was assembled
// from individually posted segments (Spec §8.7).
func TestAssembledFromSegments(t *testing.T) {
	sevenZip := lookup7z(t)

	const blockLen = 384_000 // Spec §10: blockSize 375
	plain := deterministic(1_000_000, 12)
	whole := build(t, plain, "mp4")

	// Split as it would be for posting, then reassemble in order.
	var segments [][]byte
	for off := 0; off < len(whole); off += blockLen {
		end := min(off+blockLen, len(whole))
		seg := make([]byte, end-off)
		copy(seg, whole[off:end])
		segments = append(segments, seg)
	}
	var rebuilt bytes.Buffer
	for _, s := range segments {
		rebuilt.Write(s)
	}
	if !bytes.Equal(rebuilt.Bytes(), whole) {
		t.Fatal("reassembly does not produce the original")
	}

	dir := t.TempDir()
	zipPath := filepath.Join(dir, "stream.zip")
	if err := os.WriteFile(zipPath, rebuilt.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sevenZip, "x", "-p"+testPassword, "-so", zipPath)
	var got bytes.Buffer
	cmd.Stdout = &got
	if err := cmd.Run(); err != nil {
		t.Fatalf("7-Zip fails on the assembled file: %v", err)
	}
	if !bytes.Equal(got.Bytes(), plain) {
		t.Fatal("assembled file yields different content")
	}
	t.Logf("%d segments of %d bytes each -> 7-Zip returns the original",
		len(segments), blockLen)
}

func lookup7z(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"7zz", "7z", "7za"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	t.Skip("no 7-Zip found, skipping the counter-check")
	return ""
}
