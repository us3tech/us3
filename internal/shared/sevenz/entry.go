// Package sevenz reads and writes the version 2 stream: a folder as one
// encrypted 7z archive (Spec §13).
package sevenz

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// maxEntries is the most entries an archive may hold (Spec §13.3).
const maxEntries = 65535

// Entry is a regular file or an empty directory (Spec §13.3).
type Entry struct {
	Path string // NFC, levels separated by "/"
	Size int64
	Dir  bool // an empty directory; Size is 0
}

// maxLevelLen is the longest name common file systems take (Spec §13.3).
const maxLevelLen = 255

// CheckPath applies the path rules of Spec §13.3.
func CheckPath(p string) error {
	switch {
	case p == "":
		return errors.New(i18n.T("a path in the folder is empty"))
	case !utf8.ValidString(p):
		return errors.New(i18n.Tf("the path %q is not valid UTF-8", p))
	case strings.ContainsFunc(p, unicode.IsControl):
		return errors.New(i18n.Tf("the path %q contains a control character", p))
	case strings.IndexByte(p, '\\') >= 0:
		return errors.New(i18n.Tf("the path %q contains a backslash", p))
	case !norm.NFC.IsNormalString(p):
		return errors.New(i18n.Tf("the path %q is not in Unicode normal form NFC", p))
	}
	for level := range strings.SplitSeq(p, "/") {
		switch level {
		case "":
			return errors.New(i18n.Tf("the path %q has an empty level or a leading or trailing slash", p))
		case ".", "..":
			return errors.New(i18n.Tf("the path %q contains . or .. as a level", p))
		}
		if len(level) > maxLevelLen {
			return errors.New(i18n.Tf("the path %q has a level longer than 255 bytes", p))
		}
	}
	return nil
}

// Arrange validates the entries and returns them in archive order: by size,
// then by the UTF-8 bytes of the path (Spec §13.3). The input is not
// modified.
func Arrange(entries []Entry) ([]Entry, error) { return arrange(entries, true) }

// arrange is Arrange with the case-fold rule optional: Spec §13.3 makes it a
// SHOULD for writers, so a reader must not reject an archive for it.
func arrange(entries []Entry, strict bool) ([]Entry, error) {
	if len(entries) > maxEntries {
		return nil, errors.New(i18n.Tf("the folder holds %d entries, but at most 65535 are allowed", len(entries)))
	}
	paths := make(map[string]bool, len(entries))
	folded := make(map[string]string)
	content := false
	for _, e := range entries {
		if err := CheckPath(e.Path); err != nil {
			return nil, err
		}
		if e.Size < 0 {
			return nil, errors.New(i18n.Tf("the entry %q has a negative size", e.Path))
		}
		if e.Dir && e.Size != 0 {
			return nil, errors.New(i18n.Tf("the empty folder %q has a size", e.Path))
		}
		if _, dup := paths[e.Path]; dup {
			return nil, errors.New(i18n.Tf("the path %q appears twice", e.Path))
		}
		paths[e.Path] = e.Dir
		if strict {
			key := foldKey(e.Path)
			if other, ok := folded[key]; ok {
				return nil, errors.New(i18n.Tf("the paths %q and %q differ only in case", other, e.Path))
			}
			folded[key] = e.Path
		}
		if e.Size > 0 {
			content = true
		}
	}
	for _, e := range entries {
		for i := range len(e.Path) {
			if e.Path[i] != '/' {
				continue
			}
			// An entry and a level of another path that differ only in case
			// are one name on a case-insensitive file system.
			if other, ok := folded[foldKey(e.Path[:i])]; strict && ok && other != e.Path[:i] {
				return nil, errors.New(i18n.Tf("the paths %q and %q differ only in case", other, e.Path[:i]))
			}
			isDir, ok := paths[e.Path[:i]]
			switch {
			case ok && isDir:
				return nil, errors.New(i18n.Tf("the empty folder %q contains %q", e.Path[:i], e.Path))
			case ok:
				return nil, errors.New(i18n.Tf("the path %q is a file and a folder at once", e.Path[:i]))
			}
		}
	}
	if !content {
		return nil, errors.New(i18n.T("the folder holds no file with content"))
	}
	out := slices.Clone(entries)
	slices.SortFunc(out, compare)
	return out, nil
}

func compare(a, b Entry) int {
	if c := cmp.Compare(a.Size, b.Size); c != 0 {
		return c
	}
	return strings.Compare(a.Path, b.Path)
}

// checkArranged accepts only entries that arrange would return unchanged, so
// a layout never silently reorders what the caller is about to write or read.
func checkArranged(entries []Entry) error {
	if _, err := arrange(entries, false); err != nil {
		return err
	}
	for i := 1; i < len(entries); i++ {
		if compare(entries[i-1], entries[i]) >= 0 {
			return errors.New(i18n.T("the entries are not in archive order"))
		}
	}
	return nil
}

// foldKey maps every rune to the smallest member of its simple case-fold
// orbit, so two paths share a key exactly when strings.EqualFold holds.
func foldKey(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		m := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			m = min(m, f)
		}
		b.WriteRune(m)
	}
	return b.String()
}

func pad16(x int64) int64 { return (x + 15) &^ 15 }

// number encodes v in the shortest 7z form (Spec §13.4).
func number(v uint64) []byte {
	e := numberLen(v) - 1
	if e == 8 {
		out := []byte{0xFF}
		for i := range 8 {
			out = append(out, byte(v>>(8*i)))
		}
		return out
	}
	out := []byte{byte(0xFF<<(8-e)) | byte(v>>(8*e))}
	for i := range e {
		out = append(out, byte(v>>(8*i)))
	}
	return out
}

func numberLen(v uint64) int {
	for e := range 8 {
		if v < 1<<(7*(e+1)) {
			return e + 1
		}
	}
	return 9
}
