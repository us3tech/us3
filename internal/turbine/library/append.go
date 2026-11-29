package library

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// A path that stays taken after this many numbers runs through a file; no
// suffix on the last level will free it.
const maxNumber = 100

// Append adds l to the library file (docs/webdav-design.md §3). A token
// already in the file is not added again; a path already taken gets " (2)",
// " (3)", … on its title, written that way so the resolution is visible in
// the file. It returns the link as the file holds it and whether a line was
// added.
//
// Reading and writing are not one step: two different links with the same
// title clicked at the same moment can pick the same number. Build then
// reports the second line and keeps the rest — not worth a lock.
func Append(path string, l Link) (Link, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Link{}, false, err
	}
	// By line, not by tree: a line Build dropped for a clash still holds its
	// token, and a second click must not revive it under another name.
	for _, text := range strings.Split(string(data), "\n") {
		if have, err := ParseLink(text); err == nil && have.Token.String() == l.Token.String() {
			return have, false, nil
		}
	}

	root, _ := Build(bytes.NewReader(data))
	title := l.Title
	for n := 2; !free(root, l.Path()); n++ {
		if n > maxNumber {
			return Link{}, false, errors.New(i18n.Tf("There is no free place for %s in the library.", title))
		}
		l.Title = title + " (" + strconv.Itoa(n) + ")"
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Link{}, false, err
	}
	text := l.String() + "\n"
	if len(data) > 0 && data[len(data)-1] != '\n' {
		text = "\n" + text
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return Link{}, false, err
	}
	// One write of one line: with O_APPEND it lands whole, even with two
	// clicks at once.
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		return Link{}, false, err
	}
	return l, true, f.Close()
}

// free reports whether p names nothing yet and does not run through a file.
func free(root *Node, p string) bool {
	n := root
	for _, lv := range strings.Split(p, "/") {
		if n = n.child(lv); n == nil {
			return true
		}
		if !n.IsDir() {
			return false
		}
	}
	return false
}
