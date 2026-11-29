//go:build linux

package mount

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/hanwen/go-fuse/v2/fs"
)

// requireFUSE skips where the kernel cannot be asked: no /dev/fuse, no
// fusermount for an ordinary user, or a short run.
func requireFUSE(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("mounts a file system")
	}
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("no /dev/fuse")
	}
	if os.Geteuid() != 0 {
		_, err3 := exec.LookPath("fusermount3")
		_, err2 := exec.LookPath("fusermount")
		if err3 != nil && err2 != nil {
			t.Skip("no fusermount")
		}
	}
}

// mounted reads the kernel's own list rather than trusting a return value:
// an unmount that reports success but leaves the mount behind is the bug
// the lifecycle tests look for.
func mounted(dir string) bool {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) > 4 && f[4] == dir {
			return true
		}
	}
	return false
}

func TestKernelMountsAnEmptyRoot(t *testing.T) {
	requireFUSE(t)
	dir := t.TempDir()
	srv, err := fs.Mount(dir, &fs.Inode{}, &fs.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !mounted(dir) {
		t.Fatal("fs.Mount returned, but the kernel lists no mount")
	}
	if err := srv.Unmount(); err != nil {
		t.Fatal(err)
	}
	if mounted(dir) {
		t.Error("still mounted after Unmount")
	}
}
