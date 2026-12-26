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
	path string // for the log, never the token (Spec §9.1)
	item shelf.Item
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

// errno tells a missing path from one the network could not answer: a
// folder whose archive cannot be fetched now is no empty folder.
func errno(event, p string, err error) syscall.Errno {
	if errors.Is(err, os.ErrNotExist) {
		return syscall.ENOENT
	}
	slog.Warn(event, "entry", p, "err", err)
	return syscall.EIO
}

// Lookup always rereads the library: shelf.Resolve would skip that for a
// name it already knows, and a re-pointed title would keep its old token.
func (d *dirNode) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	d.sh.Refresh()
	p := join(d.path, name)
	it, err := d.sh.Resolve(p)
	if err != nil {
		return nil, errno("entry_open_failed", p, err)
	}
	setAttr(&out.Attr, it.Info)
	out.SetEntryTimeout(dirTimeout)
	if it.Info.Dir {
		out.SetAttrTimeout(dirTimeout)
		child := &dirNode{sh: d.sh, path: p}
		return d.NewInode(ctx, child, fs.StableAttr{Mode: syscall.S_IFDIR, Ino: ino(p, nil)}), 0
	}
	out.SetAttrTimeout(fileTimeout)
	child := &fileNode{sh: d.sh, path: p, item: it}
	return d.NewInode(ctx, child, fs.StableAttr{Mode: syscall.S_IFREG, Ino: ino(p, &it.Token)}), 0
}

func (d *dirNode) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	it, err := d.sh.Resolve(d.path)
	if err != nil {
		return nil, errno("entry_open_failed", d.path, err)
	}
	children, err := d.sh.Children(it)
	if err != nil {
		return nil, errno("entry_open_failed", d.path, err)
	}
	tokens := libraryTokens(it)
	list := make([]fuse.DirEntry, 0, len(children))
	for _, c := range children {
		p := join(d.path, c.Name)
		e := fuse.DirEntry{Name: c.Name, Mode: syscall.S_IFDIR, Ino: ino(p, nil)}
		if !c.Dir {
			tok := it.Token // inside an archive
			if tokens != nil {
				tok = tokens[c.Name]
			}
			e.Mode, e.Ino = syscall.S_IFREG, ino(p, &tok)
		}
		list = append(list, e)
	}
	return fs.NewListDirStream(list), 0
}

// libraryTokens maps the files of a library folder to their tokens by name,
// so the pairing does not depend on the order Children lists them in; nil
// for any other folder.
func libraryTokens(it shelf.Item) map[string]token.Token {
	if it.Node == nil || !it.Node.IsDir() {
		return nil
	}
	m := make(map[string]token.Token, len(it.Node.Children))
	for _, c := range it.Node.Children {
		if !c.IsDir() {
			m[c.Name] = c.Entry.Link.Token
		}
	}
	return m
}

func (d *dirNode) Getattr(ctx context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	it, err := d.sh.Resolve(d.path)
	if err != nil {
		return errno("entry_open_failed", d.path, err)
	}
	setAttr(&out.Attr, it.Info)
	out.SetTimeout(dirTimeout)
	return 0
}

func (f *fileNode) Getattr(ctx context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	setAttr(&out.Attr, f.item.Info)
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
	r, err := f.sh.ReaderAt(f.item)
	if err != nil {
		slog.Warn("entry_open_failed", "entry", f.path, "err", err)
		return nil, syscall.EIO
	}
	n, err := r.ReadAt(dest, off)
	if err != nil && !errors.Is(err, io.EOF) {
		slog.Warn("entry_read_failed", "entry", f.path, "offset", off, "err", err)
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(dest[:n]), 0
}
