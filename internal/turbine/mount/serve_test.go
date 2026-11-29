//go:build linux

package mount

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/shelf"
)

// With US3_MOUNT_CHILD set, the test binary only mounts an empty library
// there and waits to be killed — the crash TestPrepareReleasesAStaleMount
// needs.
func TestMain(m *testing.M) {
	if dir := os.Getenv("US3_MOUNT_CHILD"); dir != "" {
		sh := shelf.New(library.Open(filepath.Join(os.TempDir(), "no-library")), nil)
		if _, err := Mount(dir, sh); err != nil {
			os.Exit(3)
		}
		select {}
	}
	os.Exit(m.Run())
}

func emptyShelf(t *testing.T) *shelf.Shelf {
	return shelf.New(library.Open(filepath.Join(t.TempDir(), "library")), nil)
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 10s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPrepareRefusesWhatIsNoEmptyFolder(t *testing.T) {
	base := t.TempDir()
	full := filepath.Join(base, "full")
	os.Mkdir(full, 0o755)
	os.WriteFile(filepath.Join(full, "x"), nil, 0o644)
	file := filepath.Join(base, "file")
	os.WriteFile(file, nil, 0o644)

	for _, dir := range []string{full, file, filepath.Join(base, "missing")} {
		if err := Prepare(dir); err == nil {
			t.Errorf("Prepare(%s) accepted it", filepath.Base(dir))
		}
	}
	if err := Prepare(t.TempDir()); err != nil {
		t.Errorf("Prepare(empty folder) = %v", err)
	}
}

func TestPrepareReleasesAStaleMount(t *testing.T) {
	requireFUSE(t)
	dir := t.TempDir()
	child := exec.Command(os.Args[0], "-test.run=^$")
	child.Env = append(os.Environ(), "US3_MOUNT_CHILD="+dir)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the child's mount", func() bool { return mounted(dir) })
	child.Process.Kill()
	child.Wait()

	// Make sure the state under test is reached: a dead mount, not a gone one.
	if _, err := os.ReadDir(dir); !errors.Is(err, syscall.ENOTCONN) {
		t.Fatalf("after the kill: %v, want ENOTCONN", err)
	}
	if err := Prepare(dir); err != nil {
		t.Fatalf("Prepare on a stale mount: %v", err)
	}
	if mounted(dir) {
		t.Error("the stale mount is still listed")
	}
}

func TestServeUnmountsOnStop(t *testing.T) {
	requireFUSE(t)
	dir := t.TempDir()
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- Serve(dir, emptyShelf(t), stop) }()
	waitFor(t, "the mount", func() bool { return mounted(dir) })

	close(stop)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not return")
	}
	if mounted(dir) {
		t.Error("still mounted after Serve returned")
	}
}

func TestServeReturnsWhenTheMountIsRemovedFromOutside(t *testing.T) {
	requireFUSE(t)
	dir := t.TempDir()
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- Serve(dir, emptyShelf(t), stop) }()
	waitFor(t, "the mount", func() bool { return mounted(dir) })

	bin := ""
	for _, candidate := range []string{"fusermount3", "fusermount"} {
		if _, err := exec.LookPath(candidate); err == nil {
			bin = candidate
			break
		}
	}
	if bin == "" {
		t.Skip("no fusermount")
	}
	if out, err := exec.Command(bin, "-u", dir).CombinedOutput(); err != nil {
		t.Fatalf("%s -u %s: %v (%s)", bin, dir, err, out)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not return after the mount was removed from outside")
	}
	if mounted(dir) {
		t.Error("still listed after the outside unmount")
	}
}

// A media server holding a file open must not keep the process alive: the
// NAS would hang on shutdown (docs/fuse-design.md §4).
func TestServeUnmountsLazilyWhileAFolderIsOpen(t *testing.T) {
	requireFUSE(t)
	dir := t.TempDir()
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- Serve(dir, emptyShelf(t), stop) }()
	waitFor(t, "the mount", func() bool { return mounted(dir) })

	busy, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()

	close(stop)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Serve hung on a busy mount")
	}
	if mounted(dir) {
		t.Error("still listed after the lazy unmount")
	}
}
