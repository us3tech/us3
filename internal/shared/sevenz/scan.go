package sevenz

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"golang.org/x/text/unicode/norm"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// Tree is a folder ready to be laid out and written.
type Tree struct {
	Entries []Entry  // arranged
	Skipped []string // symbolic links and special files, relative paths
	Open    OpenFunc
	Root    string // the folder or file scanned, as given
}

// ScanDir takes stock of a folder (Spec §13.3). The folder itself is not
// part of the paths; symbolic links and special files are skipped, and a
// folder that holds only skipped entries counts as empty.
func ScanDir(root string) (*Tree, error) { return ScanDirFunc(root, nil) }

// ScanDirFunc is ScanDir with a filter: an entry skip reports true for is
// left out like a link and listed in Skipped, a folder without being walked.
// rel is the entry's path below root as on disk, separated by "/".
func ScanDirFunc(root string, skip func(rel string, d fs.DirEntry) bool) (*Tree, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New(i18n.Tf("%q is not a folder", root))
	}
	tree, err := scanFS(os.DirFS(root), skip)
	if err != nil {
		return nil, err
	}
	tree.Root = root
	return tree, nil
}

// scanFS relies on fs.ReadDir reporting the entry's own type, as os.DirFS
// does with lstat semantics, so links are never followed.
func scanFS(fsys fs.FS, skip func(string, fs.DirEntry) bool) (*Tree, error) {
	s := &scanner{fsys: fsys, skip: skip, disk: map[string]string{}}
	if _, err := s.walk(".", ""); err != nil {
		return nil, err
	}
	arranged, err := Arrange(s.entries)
	if err != nil {
		return nil, err
	}
	disk := s.disk
	return &Tree{
		Entries: arranged,
		Skipped: s.skipped,
		Open: func(p string) (io.ReadCloser, error) {
			name, ok := disk[p]
			if !ok {
				return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
			}
			return fsys.Open(name)
		},
	}, nil
}

type scanner struct {
	fsys    fs.FS
	skip    func(string, fs.DirEntry) bool
	entries []Entry
	skipped []string
	disk    map[string]string // NFC path → name on disk
}

// walk adds what lies below dir and reports whether it added anything.
func (s *scanner) walk(dir, nfcDir string) (bool, error) {
	list, err := fs.ReadDir(s.fsys, dir)
	if err != nil {
		return false, err
	}
	seen := make(map[string]string, len(list))
	found := false
	for _, d := range list {
		name := d.Name()
		if s.skip != nil && s.skip(path.Join(dir, name), d) {
			s.skipped = append(s.skipped, path.Join(dir, name))
			continue
		}
		nfc := norm.NFC.String(name)
		if other, dup := seen[nfc]; dup {
			return false, errors.New(i18n.Tf("the names %q and %q are the same after Unicode normalization", other, name))
		}
		seen[nfc] = name
		diskPath, nfcPath := path.Join(dir, name), nfc
		if nfcDir != "" {
			nfcPath = nfcDir + "/" + nfc
		}
		switch t := d.Type(); {
		case t.IsDir():
			sub, err := s.walk(diskPath, nfcPath)
			if err != nil {
				return false, err
			}
			if !sub {
				s.entries = append(s.entries, Entry{Path: nfcPath, Dir: true})
			}
		case t.IsRegular():
			info, err := d.Info()
			if err != nil {
				return false, err
			}
			s.entries = append(s.entries, Entry{Path: nfcPath, Size: info.Size()})
			s.disk[nfcPath] = diskPath
		default:
			s.skipped = append(s.skipped, diskPath)
			continue
		}
		found = true
	}
	return found, nil
}

// ScanFile takes stock of a single file: one entry, named after the file
// (Spec §13.3).
func ScanFile(name string) (*Tree, error) {
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New(i18n.Tf("%q is not a regular file", name))
	}
	entryPath := norm.NFC.String(filepath.Base(name))
	arranged, err := Arrange([]Entry{{Path: entryPath, Size: info.Size()}})
	if err != nil {
		return nil, err
	}
	return &Tree{
		Entries: arranged,
		Root:    name,
		Open: func(p string) (io.ReadCloser, error) {
			if p != entryPath {
				return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
			}
			return os.Open(name)
		},
	}, nil
}
