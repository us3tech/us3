// Package dav serves the library as a read-only WebDAV share
// (docs/webdav-design.md §5).
package dav

import (
	"context"
	"errors"
	"os"

	"golang.org/x/net/webdav"

	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/shelf"
)

type Opener = shelf.Opener

// Pooled is shelf.Pooled; kept here so a WebDAV caller needs one import.
func Pooled(conns source.Conns, depth int) Opener { return shelf.Pooled(conns, depth) }

type FS struct {
	sh *shelf.Shelf
}

func NewFS(lib *library.Library, open Opener) *FS {
	return &FS{sh: shelf.New(lib, open)}
}

// NewFSOn serves a shelf another front end shares: turbine serve runs
// WebDAV and the mount on one shelf and one pool (docs/fuse-design.md §2.4).
func NewFSOn(sh *shelf.Shelf) *FS { return &FS{sh: sh} }

func (f *FS) Mkdir(context.Context, string, os.FileMode) error { return os.ErrPermission }
func (f *FS) RemoveAll(context.Context, string) error          { return os.ErrPermission }
func (f *FS) Rename(context.Context, string, string) error     { return os.ErrPermission }

func (f *FS) Stat(_ context.Context, name string) (os.FileInfo, error) {
	it, err := f.sh.Resolve(name)
	if err != nil {
		return nil, err
	}
	return infoOf(it.Info), nil
}

func (f *FS) OpenFile(_ context.Context, name string, flag int, _ os.FileMode) (webdav.File, error) {
	if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0 {
		return nil, os.ErrPermission
	}
	it, err := f.sh.Resolve(name)
	if err != nil {
		return nil, err
	}
	if it.Info.Dir {
		return &dirFile{fs: f, item: it, info: infoOf(it.Info)}, nil
	}
	return &entryFile{fs: f, item: it, name: name, info: infoOf(it.Info)}, nil
}

// reachable is nil unless name lies in an archive whose directory cannot be
// fetched; list also looks into a folder. A missing path is nil as well:
// x/net/webdav answers it with 404 itself.
func (f *FS) reachable(name string, list bool) error {
	it, err := f.sh.Resolve(name)
	if err == nil && list && it.Info.Dir {
		_, err = f.sh.Children(it)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
