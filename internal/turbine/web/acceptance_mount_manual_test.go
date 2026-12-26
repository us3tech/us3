//go:build manual && linux

package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/turbine/mount"
)

// TestAcceptanceMount is the mount half of the acceptance run: turbine's
// interface mounts the library through FUSE, as cmd/turbine wires it on
// Linux, and the system's own tools read it. Needs /dev/fuse.
func TestAcceptanceMount(t *testing.T) {
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("no /dev/fuse")
	}
	a := newAcceptance(t)
	dir := filepath.Join(t.TempDir(), "us3")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	before := a.fetches()
	s, _ := a.serve(mount.Serve, dir)
	deadline := time.Now().Add(10 * time.Second)
	for !mountedAt(dir) {
		if time.Now().After(deadline) {
			t.Fatalf("d) %s not mounted; standing notices %+v", dir, s.st.Standing())
		}
		time.Sleep(50 * time.Millisecond)
	}
	run := func(name string, args ...string) string {
		t.Helper()
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("d) %s %v: %v\n%s", name, args, err, out)
		}
		return string(out)
	}
	ls := run("ls", "-la", dir)
	t.Logf("d) ls -la %s, %d articles fetched:\n%s", dir, a.fetches()-before, ls)
	if a.fetches() != before {
		t.Error("d) listing the mount's root fetched articles")
	}
	before = a.fetches()
	entry := filepath.Join(dir, acceptTitle)
	found := run("find", entry, "-printf", "%y %s %P\n")
	t.Logf("d) find, %d articles fetched (directory segments %d):\n%s", a.fetches()-before,
		a.fetchedSince(before, a.dirIDs()...), found)
	if err := a.dirFetchedOnce(before); err != nil {
		t.Errorf("d) find: %v", err)
	}
	for p, d := range a.src {
		if !strings.Contains(found, "f "+strconv.Itoa(len(d))+" "+p+"\n") {
			t.Errorf("d) find does not list %q with %d bytes", p, len(d))
		}
	}
	for _, d := range a.dirs {
		if !strings.Contains(found, "d 0 "+d+"\n") && !strings.Contains(found, "d 4096 "+d+"\n") {
			t.Errorf("d) find does not list the folder %q", d)
		}
	}
	// Before sha256sum: afterwards the kernel's page cache would answer.
	video := a.src[a.video]
	skip := int64(len(video))/2/4096 + 3
	before = a.fetches()
	got, err := exec.Command("dd", "if="+filepath.Join(entry, a.video), "bs=4096", "skip="+strconv.FormatInt(skip, 10), "count=64", "status=none").Output()
	if err != nil {
		t.Fatalf("d) dd: %v", err)
	}
	want := video[skip*4096 : skip*4096+64*4096]
	t.Logf("d) dd bs=4096 skip=%d count=64: %d bytes, equal %v, %d articles fetched", skip, len(got), bytes.Equal(got, want), a.fetches()-before)
	if !bytes.Equal(got, want) {
		t.Error("d) dd at an offset differs")
	}
	for p, d := range a.src {
		out := run("sha256sum", filepath.Join(entry, p))
		h := sha256.Sum256(d)
		ok := strings.HasPrefix(out, hex.EncodeToString(h[:])+" ")
		t.Logf("d) sha256sum %q: %s…, equal %v", p, out[:16], ok)
		if !ok {
			t.Errorf("d) %q differs through the mount", p)
		}
	}
	s.Close()
	t.Logf("d) after Close mounted %v", mountedAt(dir))
	if mountedAt(dir) {
		t.Error("d) still mounted after Close")
	}
}

func mountedAt(dir string) bool {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) > 4 && f[4] == dir {
			return true
		}
	}
	return false
}
