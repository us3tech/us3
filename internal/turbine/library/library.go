// Package library is turbine's list of what it serves: a file of nzblnk:
// links, one per line (Spec §11, docs/webdav-design.md §3), and the tree
// built from it.
package library

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/i18n"
)

type Entry struct {
	Line int
	Link Link
}

// Node is a folder when Entry is nil, a file otherwise.
type Node struct {
	Name     string
	Entry    *Entry
	Children []*Node // sorted by name
}

func (n *Node) IsDir() bool { return n.Entry == nil }

func (n *Node) child(name string) *Node {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Problem is a line that could not become an entry. It never fails the
// file: a typo should not cost the whole library.
type Problem = appfile.Problem

// Build reads a library. Of two lines on the same path the first wins, so
// the result does not depend on which one a reader happens to keep.
func Build(r io.Reader) (*Node, []Problem) {
	root := &Node{}
	var problems []Problem
	taken := map[string]int{}

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for n := 1; sc.Scan(); n++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		l, err := ParseLink(text)
		if err != nil {
			problems = append(problems, Problem{Line: n, Err: err})
			continue
		}
		p := l.Path()
		if first, ok := taken[p]; ok {
			problems = append(problems, Problem{Line: n, Err: errors.New(i18n.Tf("%s is already taken by line %d", p, first))})
			continue
		}
		if err := insert(root, strings.Split(p, "/"), &Entry{Line: n, Link: l}); err != nil {
			problems = append(problems, Problem{Line: n, Err: err})
			continue
		}
		taken[p] = n
	}
	if err := sc.Err(); err != nil {
		problems = append(problems, Problem{Err: err})
	}
	sortTree(root)
	return root, problems
}

func insert(dir *Node, levels []string, e *Entry) error {
	for i, name := range levels {
		child := dir.child(name)
		last := i == len(levels)-1
		switch {
		case child == nil && last:
			dir.Children = append(dir.Children, &Node{Name: name, Entry: e})
			return nil
		case child == nil:
			child = &Node{Name: name}
			dir.Children = append(dir.Children, child)
		case last || !child.IsDir():
			return errors.New(i18n.Tf("%s clashes with a file or folder of the same name",
				strings.Join(levels[:i+1], "/")))
		}
		dir = child
	}
	return nil
}

func sortTree(n *Node) {
	sort.Slice(n.Children, func(i, j int) bool { return n.Children[i].Name < n.Children[j].Name })
	for _, c := range n.Children {
		sortTree(c)
	}
}

// Library is the file on disk and the tree last read from it. The tree is
// never modified, only replaced, so a Node handed out stays consistent.
type Library struct {
	path string

	mu     sync.RWMutex
	root   *Node
	mod    time.Time
	size   int64
	loaded bool
}

func Open(path string) *Library {
	return &Library{path: path, root: &Node{}}
}

// Refresh re-reads the file when size or mtime have changed. A missing file
// is an empty library — before the first link there is nothing to read.
func (l *Library) Refresh() ([]Problem, error) {
	fi, err := os.Stat(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		l.mu.Lock()
		l.root, l.mod, l.size, l.loaded = &Node{}, time.Time{}, 0, true
		l.mu.Unlock()
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l.mu.RLock()
	same := l.loaded && fi.ModTime().Equal(l.mod) && fi.Size() == l.size
	l.mu.RUnlock()
	if same {
		return nil, nil
	}

	f, err := os.Open(l.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	root, problems := Build(f)

	l.mu.Lock()
	l.root, l.mod, l.size, l.loaded = root, fi.ModTime(), fi.Size(), true
	l.mu.Unlock()
	return problems, nil
}

func (l *Library) Lookup(name string) (*Node, bool) {
	l.mu.RLock()
	n := l.root
	l.mu.RUnlock()
	for _, lv := range strings.Split(strings.Trim(path.Clean("/"+name), "/"), "/") {
		if lv == "" {
			continue
		}
		if n = n.child(lv); n == nil {
			return nil, false
		}
	}
	return n, true
}

func (l *Library) ModTime() time.Time {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.mod
}

// Dir is where turbine keeps its files: appfile.Dir, shared with pmpwrk.
func Dir() (string, error) { return appfile.Dir() }
