package appfile

import (
	"errors"
	"io/fs"
	"os"
	"strings"
)

// The instance file tells a second start where the first one listens, so a
// double click opens the running interface instead of starting twice
// (docs/web-design.md §2.4). A crash leaves it behind; the second start
// finds nobody answering there and takes over.
func WriteInstance(path, url string) error { return WriteAtomic(path, []byte(url+"\n")) }

func ReadInstance(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(data)), err
}

func RemoveInstance(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
