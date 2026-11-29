package appfile

import (
	"os"
	"path/filepath"
)

// syncFile is (*os.File).Sync; a test watches it.
var syncFile = (*os.File).Sync

// WriteAtomic replaces path in one step, readable by the owner only, so an
// interrupted write never leaves half a file — or half a password — behind.
func WriteAtomic(path string, data []byte) error {
	_, err := WriteAtomicIf(path, data, func() bool { return true })
	return err
}

// WriteAtomicIf moves the new file into place only if still says so; it
// reports whether it did. library's rewrite uses it to give up when the file
// changed meanwhile.
func WriteAtomicIf(path string, data []byte, still func() bool) (moved bool, err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name()) // a no-op once moved
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return false, err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return false, err
	}
	// On the disk before the rename: otherwise a power loss right after can
	// leave an empty file where the old one was.
	if err := syncFile(tmp); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if !still() {
		return false, nil
	}
	return true, os.Rename(tmp.Name(), path)
}
