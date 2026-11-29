package library

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/us3tech/us3/internal/shared/appfile"
)

// English on purpose, like handler.ErrUnsupported: the web interface picks
// the sentence in the viewer's language.
var (
	// ErrGone: the line no longer holds the entry the caller saw.
	ErrGone = errors.New("library entry moved or gone")
	// ErrTaken: the new title names a path already in use.
	ErrTaken = errors.New("library path taken")
	// ErrNoTitle: the new title has no usable level.
	ErrNoTitle = errors.New("library title empty")
	// ErrBusy: the file changed under every attempt.
	ErrBusy = errors.New("library file keeps changing")
)

// beforeMove runs between writing the new file and the check before the
// move; a test uses it to append at exactly the wrong moment.
var beforeMove = func() {}

const attempts = 5

// Rename gives the entry on line (1-based, as Build counts) a new title.
// title is what the caller saw there.
func Rename(path string, line int, title, newTitle string) error {
	return rewrite(path, func(lines []string, root *Node) ([]string, error) {
		l, err := entryAt(lines, line, title)
		if err != nil {
			return nil, err
		}
		next := Link{Title: strings.TrimSpace(newTitle), Token: l.Token}
		if next.Path() == "" {
			return nil, ErrNoTitle
		}
		if next.Path() != l.Path() && !free(root, next.Path()) {
			return nil, ErrTaken
		}
		lines[line-1] = next.String() + lineEnd(lines[line-1])
		return lines, nil
	})
}

func Remove(path string, line int, title string) error {
	return rewrite(path, func(lines []string, _ *Node) ([]string, error) {
		if _, err := entryAt(lines, line, title); err != nil {
			return nil, err
		}
		return append(lines[:line-1], lines[line:]...), nil
	})
}

func entryAt(lines []string, line int, title string) (Link, error) {
	if line < 1 || line > len(lines) {
		return Link{}, ErrGone
	}
	l, err := ParseLink(strings.TrimSpace(lines[line-1]))
	if err != nil || l.Title != title {
		return Link{}, ErrGone
	}
	return l, nil
}

// lineEnd keeps a Windows line end on the line that changes.
func lineEnd(s string) string {
	if strings.HasSuffix(s, "\r") {
		return "\r"
	}
	return ""
}

// rewrite replaces the file with what edit makes of its lines. The new file
// is written beside the old one and moved over it, so a reader never sees
// half of it. If the original changed meanwhile — turbine open appending a
// link from the browser — the edit starts over on the new content
// (docs/web-design.md §6.2). A window of microseconds remains between the
// last check and the move; not worth a lock.
func rewrite(path string, edit func(lines []string, root *Node) ([]string, error)) error {
	for range attempts {
		before, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return ErrGone
		}
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		root, _ := Build(bytes.NewReader(data))
		// Split on "\n" alone, as bufio.ScanLines numbers them; a "\r"
		// stays on its line and is written back unchanged.
		lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		lines, err = edit(lines, root)
		if err != nil {
			return err
		}
		out := strings.Join(lines, "\n")
		if len(lines) > 0 {
			out += "\n"
		}
		moved, err := appfile.WriteAtomicIf(path, []byte(out), func() bool {
			beforeMove()
			after, err := os.Stat(path)
			return err == nil && after.Size() == before.Size() && after.ModTime().Equal(before.ModTime())
		})
		if err != nil || moved {
			return err
		}
	}
	return ErrBusy
}
