package webui

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"strings"
)

// Static serves the shared files and the app's under /static/
// (docs/shared-webui-design.md §3).
func (u *UI) Static() http.Handler {
	return http.StripPrefix("/static/", http.FileServerFS(u.static))
}

// disjoint refuses an app file that would hide a shared one.
func disjoint(app, shared fs.FS) error {
	return fs.WalkDir(app, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if _, err := fs.Stat(shared, p); err == nil {
			return fmt.Errorf("webui: the app's static file %s hides the shared one", p)
		}
		return nil
	})
}

// overlay looks in the app's files first, then in the shared ones. A
// directory both have lists the entries of both, so /static/ lists every
// file it serves, as it did with one directory.
type overlay struct{ app, shared fs.FS }

func (o overlay) Open(name string) (fs.File, error) {
	f, err := o.app.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return o.shared.Open(name)
	}
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !st.IsDir() {
		return f, nil
	}
	more, err := fs.ReadDir(o.shared, name)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	own, err := fs.ReadDir(o.app, name)
	if err != nil {
		f.Close()
		return nil, err
	}
	all := slices.Clone(own)
	for _, e := range more {
		if !slices.ContainsFunc(own, func(a fs.DirEntry) bool { return a.Name() == e.Name() }) {
			all = append(all, e)
		}
	}
	slices.SortFunc(all, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return &mergedDir{File: f, entries: all}, nil
}

type mergedDir struct {
	fs.File
	entries []fs.DirEntry
	off     int
}

func (d *mergedDir) ReadDir(n int) ([]fs.DirEntry, error) {
	rest := d.entries[d.off:]
	if n <= 0 {
		d.off = len(d.entries)
		return rest, nil
	}
	if len(rest) == 0 {
		return nil, io.EOF
	}
	n = min(n, len(rest))
	d.off += n
	return rest[:n], nil
}
