package watch

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// rename is os.Rename, swapped out in the test: the copy path only runs
// across filesystem boundaries, and a test can't produce one portably.
var rename = os.Rename

// Move lays the file or folder down in destDir and returns the new path.
//
// It first tries a rename; that's instant and atomic. But it fails across
// filesystem boundaries — the normal case on a Synology with several volumes
// (docs/daemon-analysis.md §5). Then it copies instead, under an intermediate
// name: an aborted copy must not look like a finished file. A folder is
// copied as a whole tree before its source goes.
func Move(source, destDir string) (string, error) {
	st, err := os.Stat(source)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	dest, err := freeName(destDir, filepath.Base(source), st.IsDir())
	if err != nil {
		return "", err
	}

	if err := rename(source, dest); err == nil {
		return dest, nil
	}

	// Fall back to copying. What already sits under the intermediate name is
	// not this call's to remove: it may be someone's, or a copy that is
	// still running.
	tmp := dest + ".transfer"
	if _, err := os.Lstat(tmp); !errors.Is(err, fs.ErrNotExist) {
		if err == nil {
			err = errors.New(i18n.Tf("%s already exists, so nothing can be copied under that name. Remove it if it is a leftover.", tmp))
		}
		return "", err
	}
	cp, rm := copyFile, os.Remove
	if st.IsDir() {
		cp, rm = copyTree, os.RemoveAll
	}
	if err := cp(source, tmp); err != nil {
		// Both copies create tmp exclusively: if that failed, it is not ours.
		var pe *fs.PathError
		if !errors.As(err, &pe) || pe.Path != tmp || !errors.Is(err, fs.ErrExist) {
			rm(tmp)
		}
		return "", err
	}
	if err := rename(tmp, dest); err != nil {
		rm(tmp)
		return "", err
	}
	if err := rm(source); err != nil {
		// The copy stands; not being able to remove the original is
		// unfortunate but nothing is lost — the caller should know about it.
		return dest, fmt.Errorf("%s: %w",
			i18n.Tf("copied to %s, but couldn't remove %s", dest, source), err)
	}
	return dest, nil
}

// freeName appends " (2)", " (3)" … until a name is free. Two movies with the
// same name must not overwrite each other. A folder's name has no extension
// to keep at the end: "Film.2024" becomes "Film.2024 (2)".
func freeName(dir, name string, isDir bool) (string, error) {
	p := filepath.Join(dir, name)
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return p, nil
	}
	ext := filepath.Ext(name)
	if isDir {
		ext = ""
	}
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

// copyTree copies the folder src to dst, which must not exist yet: files
// with their content synced, folders, and links as links. Anything else
// stops the copy, so the source is never removed with something left behind.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		switch t := d.Type(); {
		case t.IsDir():
			info, err := d.Info()
			if err != nil {
				return err
			}
			return os.Mkdir(to, info.Mode().Perm()|0o700)
		case t.IsRegular():
			return copyFile(p, to)
		case t&fs.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, to)
		}
		return errors.New(i18n.Tf("%s is neither a file, a folder nor a link and cannot be copied to another volume.", p))
	})
}
