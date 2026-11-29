package watch

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// rename is os.Rename, swapped out in the test: the copy path only runs
// across filesystem boundaries, and a test can't produce one portably.
var rename = os.Rename

// Move lays the file down in destDir and returns the new path.
//
// It first tries a rename; that's instant and atomic. But it fails across
// filesystem boundaries — the normal case on a Synology with several volumes
// (docs/daemon-analysis.md §5). Then it copies instead, under an intermediate
// name: an aborted copy must not look like a finished file.
func Move(source, destDir string) (string, error) {
	if _, err := os.Stat(source); err != nil {
		return "", err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	dest, err := freeName(destDir, filepath.Base(source))
	if err != nil {
		return "", err
	}

	if err := rename(source, dest); err == nil {
		return dest, nil
	}

	// Fall back to copying.
	tmp := dest + ".transfer"
	if err := copyFile(source, tmp); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := rename(tmp, dest); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Remove(source); err != nil {
		// The copy stands; not being able to remove the original is
		// unfortunate but nothing is lost — the caller should know about it.
		return dest, fmt.Errorf("%s: %w",
			i18n.Tf("copied to %s, but couldn't remove %s", dest, source), err)
	}
	return dest, nil
}

// freeName appends " (2)", " (3)" … until a name is free. Two movies with the
// same name must not overwrite each other.
func freeName(dir, name string) (string, error) {
	p := filepath.Join(dir, name)
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return p, nil
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 2; i < 1000; i++ {
		p := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p, nil
		}
	}
	return "", errors.New(i18n.Tf("no free name for %s in %s", name, dir))
}

func copyFile(src, dst string) error {
	q, err := os.Open(src)
	if err != nil {
		return err
	}
	defer q.Close()
	st, err := q.Stat()
	if err != nil {
		return err
	}
	z, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(z, q); err != nil {
		z.Close()
		return err
	}
	// Without a sync, a power loss shortly after the rename could leave a
	// file that exists by name but not by content.
	if err := z.Sync(); err != nil {
		z.Close()
		return err
	}
	return z.Close()
}
