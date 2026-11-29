//go:build linux

package mount

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"syscall"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/shelf"
)

// Prepare makes dir ready to mount on: an existing, empty folder. A dead
// mount left by a crash is released first — otherwise the folder stays
// unusable until someone steps in by hand (docs/fuse-design.md §4).
func Prepare(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, syscall.ENOTCONN) {
		slog.Warn("stale_mount_released", "dir", dir)
		if err := release(dir); err != nil {
			return err
		}
		entries, err = os.ReadDir(dir)
	}
	if err != nil {
		return errors.New(i18n.Tf("%s must be an existing, empty folder (%v).", dir, err))
	}
	if len(entries) > 0 {
		return errors.New(i18n.Tf("%s must be empty to mount the library on it.", dir))
	}
	return nil
}

// release detaches dir even while something still has a file open in it.
func release(dir string) error {
	if os.Geteuid() == 0 {
		return syscall.Unmount(dir, syscall.MNT_DETACH)
	}
	for _, bin := range []string{"fusermount3", "fusermount"} {
		path, err := exec.LookPath(bin)
		if err != nil {
			continue
		}
		if out, err := exec.Command(path, "-u", "-z", dir).CombinedOutput(); err != nil {
			return errors.New(i18n.Tf("Releasing %s failed: %v (%s).", dir, err, bytes.TrimSpace(out)))
		}
		return nil
	}
	return errors.New(i18n.T("Neither fusermount3 nor fusermount was found."))
}

// Serve mounts sh on dir and returns once stop is closed and the mount is
// gone. A busy mount is detached lazily rather than waited for: this
// process keeps serving handles opened earlier until it exits, and reads
// through them fail once it has. It also returns, without trying to
// unmount, when the mount disappears on its own — a user running
// `fusermount -u`, or the connection getting aborted.
func Serve(dir string, sh *shelf.Shelf, stop <-chan struct{}) error {
	if err := Prepare(dir); err != nil {
		return err
	}
	srv, err := Mount(dir, sh)
	if err != nil {
		return errors.New(i18n.Tf("Mounting %s failed: %v.", dir, err))
	}
	slog.Info("mounted", "dir", dir)

	gone := make(chan struct{})
	go func() {
		srv.Wait()
		close(gone)
	}()

	select {
	case <-gone:
		slog.Info("unmounted", "dir", dir)
		return nil
	case <-stop:
	}
	if err := srv.Unmount(); err != nil {
		slog.Warn("unmount_lazy", "dir", dir, "err", err)
		if err := release(dir); err != nil {
			return err
		}
	}
	slog.Info("unmounted", "dir", dir)
	return nil
}
