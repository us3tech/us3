package dav

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"time"

	"golang.org/x/net/webdav"

	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/turbine/shelf"
	"github.com/us3tech/us3/internal/turbine/stream"
)

type fileInfo struct {
	name string
	size int64
	mod  time.Time
	dir  bool
	ext  string
}

func (i fileInfo) Name() string       { return i.name }
func (i fileInfo) Size() int64        { return i.size }
func (i fileInfo) ModTime() time.Time { return i.mod }
func (i fileInfo) IsDir() bool        { return i.dir }
func (i fileInfo) Sys() any           { return nil }

func (i fileInfo) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0o555
	}
	return 0o444
}

// ContentType answers from the extension. Without it, x/net/webdav opens
// the file and sniffs 512 bytes — a network fetch per entry per PROPFIND.
func (i fileInfo) ContentType(context.Context) (string, error) {
	if i.dir {
		return "", webdav.ErrNotImplemented
	}
	return stream.MIME(i.ext), nil
}

func infoOf(i shelf.Info) fileInfo {
	return fileInfo{name: i.Name, size: i.Size, mod: i.Mod, dir: i.Dir, ext: i.Ext}
}

// entryFile loads nothing until the first Read: x/net/webdav opens every
// file a PROPFIND lists, and Seek needs only the size from the token.
type entryFile struct {
	fs   *FS
	tok  token.Token
	info fileInfo
	off  int64
}

func (e *entryFile) Read(p []byte) (int, error) {
	if e.off >= e.info.size {
		return 0, io.EOF
	}
	r, err := e.fs.sh.Reader(e.tok, e.info.name)
	if err != nil {
		return 0, err
	}
	n, err := r.ReadAt(p, e.off)
	e.off += int64(n)
	if err != nil && err != io.EOF {
		slog.Warn("entry_read_failed", "entry", e.info.name, "offset", e.off, "err", err)
	}
	return n, err
}

func (e *entryFile) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += e.off
	case io.SeekEnd:
		offset += e.info.size
	default:
		return 0, os.ErrInvalid
	}
	if offset < 0 {
		return 0, os.ErrInvalid
	}
	e.off = offset
	return offset, nil
}

func (e *entryFile) Readdir(int) ([]fs.FileInfo, error) { return nil, os.ErrInvalid }
func (e *entryFile) Stat() (fs.FileInfo, error)         { return e.info, nil }
func (e *entryFile) Write([]byte) (int, error)          { return 0, os.ErrPermission }
func (e *entryFile) Close() error                       { return nil }

type dirFile struct {
	info     fileInfo
	children []fs.FileInfo
	pos      int
}

func (d *dirFile) Readdir(count int) ([]fs.FileInfo, error) {
	rest := d.children[d.pos:]
	if count <= 0 {
		d.pos = len(d.children)
		return rest, nil
	}
	if len(rest) == 0 {
		return nil, io.EOF
	}
	n := min(count, len(rest))
	d.pos += n
	return rest[:n], nil
}

func (d *dirFile) Read([]byte) (int, error)       { return 0, os.ErrInvalid }
func (d *dirFile) Seek(int64, int) (int64, error) { return 0, nil }
func (d *dirFile) Stat() (fs.FileInfo, error)     { return d.info, nil }
func (d *dirFile) Write([]byte) (int, error)      { return 0, os.ErrPermission }
func (d *dirFile) Close() error                   { return nil }
