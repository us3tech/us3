package dav

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// The foreign reference: macOS' own WebDAV client mounts the
// share and reads it like a disk. A self-written PROPFIND parser would only
// confirm what the server believes it sends.
func TestMacOSMountsTheLibrary(t *testing.T) {
	if testing.Short() {
		t.Skip("mounts a filesystem")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("mount_webdav exists on macOS only")
	}
	if _, err := exec.LookPath("mount_webdav"); err != nil {
		t.Skip("mount_webdav not found")
	}

	f := newFixture(t, "")
	mnt := t.TempDir()

	mountCtx, cancelMount := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelMount()
	if out, err := exec.CommandContext(mountCtx, "mount_webdav", "-S", f.srv.URL+"/", mnt).CombinedOutput(); err != nil {
		if mountCtx.Err() == context.DeadlineExceeded {
			t.Fatalf("mount_webdav: timed out after 30s: %v\n%s", err, out)
		}
		t.Fatalf("mount_webdav: %v\n%s", err, out)
	}
	// Registered after TempDir and the server, so it runs before both.
	t.Cleanup(func() {
		umountCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		out, err := exec.CommandContext(umountCtx, "umount", mnt).CombinedOutput()
		if err == nil {
			return
		}
		// diskutil's force unmount is the fallback Finder itself uses
		// when a plain umount finds the mount still busy.
		forceCtx, cancelForce := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancelForce()
		forceOut, forceErr := exec.CommandContext(forceCtx, "diskutil", "unmount", "force", mnt).CombinedOutput()
		if forceErr != nil {
			t.Errorf("leftover mount at %s\numount: %v\n%s\ndiskutil unmount force: %v\n%s", mnt, err, out, forceErr, forceOut)
		}
	})

	entries, err := os.ReadDir(mnt)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.Name()] = e.IsDir()
	}
	if isDir, ok := seen["Series"]; !ok || !isDir {
		t.Errorf("mount lists %v, want the folder Series", seen)
	}

	path := filepath.Join(mnt, release+".mkv")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != int64(len(f.data)) {
		t.Errorf("size %d, want %d", fi.Size(), len(f.data))
	}

	fh, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	buf := make([]byte, 100_000)
	if _, err := fh.ReadAt(buf, 300_000); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf, f.data[300_000:400_000]) {
		t.Error("bytes read through the mount differ")
	}
}
