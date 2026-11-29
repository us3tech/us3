//go:build linux

package mount

import (
	"context"
	"errors"
	"hash/fnv"
	"io"
	"log/slog"
	"os"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/turbine/shelf"
)

const (
	// A file's attributes never change: its token fixes every byte
	// (Spec §8.2).
	fileTimeout = time.Hour
	// Names — of files too — expire this fast, so a link added or
	// re-pointed in the library shows within it.
	dirTimeout = time.Second
)

type dirNode struct {
	fs.Inode
	sh   *shelf.Shelf
	path string // "" is the root
}

type fileNode struct {
	fs.Inode
	sh   *shelf.Shelf
	name string // for the log, never the token (Spec §9.1)
	tok  token.Token
	info shelf.Info
}

var (
	_ fs.NodeLookuper  = (*dirNode)(nil)
	_ fs.NodeReaddirer = (*dirNode)(nil)
	_ fs.NodeGetattrer = (*dirNode)(nil)
	_ fs.NodeGetattrer = (*fileNode)(nil)
	_ fs.NodeOpener    = (*fileNode)(nil)
	_ fs.NodeReader    = (*fileNode)(nil)
)

// Mount serves sh read-only on dir. allow_other lets the media server,
// which runs as a user of its own, in; /etc/fuse.conf must permit it for
// anyone but root.
func Mount(dir string, sh *shelf.Shelf) (*fuse.Server, error) {
	return fs.Mount(dir, &dirNode{sh: sh}, &fs.Options{
		MountOptions: fuse.MountOptions{
			AllowOther: true,
			FsName:     "us3",
			Name:       "turbine",
			Options:    []string{"ro"},
		},
		RootStableAttr: &fs.StableAttr{Ino: 1},
	})
}

func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// ino is derived rather than handed out, so a file keeps its number when
// the library is reread (docs/fuse-design.md §3).
func ino(path string, tok *token.Token) uint64 {
	h := fnv.New64a()
	h.Write([]byte(path))
	if tok != nil {
		h.Write([]byte{0})
		h.Write([]byte(tok.String()))
	}
	n := h.Sum64()
	switch {
	case n < 2: // 0 is no inode, 1 is the root
		n += 2
	case n == ^uint64(0): // go-fuse's StableAttr.Reserved() panics on this one
		n--
	}
	return n
}

func setAttr(out *fuse.Attr, i shelf.Info) {
	if i.Dir {
		out.Mode = syscall.S_IFDIR | 0o555
	} else {
		out.Mode = syscall.S_IFREG | 0o444
		out.Size = uint64(i.Size)
		out.Blocks = (out.Size + 511) / 512
	}
	out.Nlink = 1
	t := uint64(i.Mod.Unix())
	out.Atime, out.Mtime, out.Ctime = t, t, t
	out.Owner = fuse.Owner{Uid: uint32(os.Getuid()), Gid: uint32(os.Getgid())}
}

// Lookup always rereads the library: shelf.Lookup would skip that for a
// name it already knows, and a re-pointed title would keep its old token.
func (d *dirNode) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	d.sh.Refresh()
	p := join(d.path, name)
	n, err := d.sh.Lookup(p)
	if err != nil {
		return nil, syscall.ENOENT
	}
	info := d.sh.Info(n)
	setAttr(&out.Attr, info)
	if n.IsDir() {
		out.SetEntryTimeout(dirTimeout)
		out.SetAttrTimeout(dirTimeout)
		child := &dirNode{sh: d.sh, path: p}
		return d.NewInode(ctx, child, fs.StableAttr{Mode: syscall.S_IFDIR, Ino: ino(p, nil)}), 0
	}
	tok := n.Entry.Link.Token
	out.SetEntryTimeout(dirTimeout)
	out.SetAttrTimeout(fileTimeout)
	child := &fileNode{sh: d.sh, name: n.Name, tok: tok, info: info}
	return d.NewInode(ctx, child, fs.StableAttr{Mode: syscall.S_IFREG, Ino: ino(p, &tok)}), 0
}

func (d *dirNode) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	n, err := d.sh.Lookup(d.path)
	if err != nil || !n.IsDir() {
		return nil, syscall.ENOENT
	}
	list := make([]fuse.DirEntry, 0, len(n.Children))
	for _, c := range n.Children {
		p := join(d.path, c.Name)
		e := fuse.DirEntry{Name: c.Name, Mode: syscall.S_IFDIR, Ino: ino(p, nil)}
		if !c.IsDir() {
			tok := c.Entry.Link.Token
			e.Mode, e.Ino = syscall.S_IFREG, ino(p, &tok)
		}
		list = append(list, e)
	}
	return fs.NewListDirStream(list), 0
}

func (d *dirNode) Getattr(ctx context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	n, err := d.sh.Lookup(d.path)
	if err != nil {
		return syscall.ENOENT
	}
	setAttr(&out.Attr, d.sh.Info(n))
	out.SetTimeout(dirTimeout)
	return 0
}

func (f *fileNode) Getattr(ctx context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	setAttr(&out.Attr, f.info)
	out.SetTimeout(fileTimeout)
	return 0
}

// Open keeps the page cache across opens: the token fixes every byte, so
// what the kernel holds is never stale (Spec §8.2).
func (f *fileNode) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	if flags&(syscall.O_WRONLY|syscall.O_RDWR|syscall.O_TRUNC|syscall.O_APPEND) != 0 {
		return nil, 0, syscall.EROFS
	}
	return nil, fuse.FOPEN_KEEP_CACHE, 0
}

// Read answers a failure with EIO and never with fewer bytes: a short read
// is how a file ends, and a player would stop there and call it success
// (Spec §8.2, docs/spike-fehlstellen.md).
func (f *fileNode) Read(ctx context.Context, _ fs.FileHandle, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	r, err := f.sh.Reader(f.tok, f.name)
	if err != nil {
		slog.Warn("entry_open_failed", "entry", f.name, "err", err)
		return nil, syscall.EIO
	}
	n, err := r.ReadAt(dest, off)
	if err != nil && !errors.Is(err, io.EOF) {
		slog.Warn("entry_read_failed", "entry", f.name, "offset", off, "err", err)
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(dest[:n]), 0
}
