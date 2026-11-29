// Package appfile is the Key = Value format both tools keep their settings
// in, the atomic write behind every file they own, and the instance file a
// second start reads (docs/shared-webui-design.md §2). It knows the format,
// not the keys.
package appfile

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// Problem is a wrong line of a file, with its number.
type Problem struct {
	Line int
	Err  error
}

func (p Problem) Error() string { return i18n.Tf("line %d: %v", p.Line, p.Err) }

// Pair is one "Key = Value" line.
type Pair struct {
	Line       int
	Key, Value string
}

// Read returns the pairs of path in order; a missing file has none. Only
// whole lines are comments: a folder may contain "#". At a line without
// "=" it returns the pairs before it together with the problem, so a
// caller that checks those first reports the earliest wrong line, as
// reading line by line would.
func Read(path string) ([]Pair, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var pairs []Pair
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		key, value, ok := strings.Cut(text, "=")
		if !ok {
			return pairs, Problem{Line: n, Err: errors.New(i18n.T("expected Key = Value"))}
		}
		pairs = append(pairs, Pair{Line: n, Key: strings.TrimSpace(key), Value: strings.TrimSpace(value)})
	}
	return pairs, sc.Err()
}

func (p Pair) Bool() (bool, error) {
	switch strings.ToLower(p.Value) {
	case "yes":
		return true, nil
	case "no":
		return false, nil
	}
	return false, Problem{Line: p.Line, Err: errors.New(i18n.Tf("%s wants yes or no, got %q", p.Key, p.Value))}
}

func (p Pair) Port() (int, error) {
	v, err := strconv.Atoi(p.Value)
	if err != nil || v <= 0 || v > 65535 {
		return 0, Problem{Line: p.Line, Err: errors.New(i18n.Tf("%s wants a positive number, got %q", p.Key, p.Value))}
	}
	return v, nil
}

func (p Pair) Unknown() error {
	return Problem{Line: p.Line, Err: errors.New(i18n.Tf("unknown key %q", p.Key))}
}

func YesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// Write writes every pair, so the file shows what can be set, with the
// keys padded to the longest: "Port     = 8765".
func Write(path, header string, pairs []Pair) error {
	width := 0
	for _, p := range pairs {
		width = max(width, len(p.Key))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", header)
	for _, p := range pairs {
		fmt.Fprintf(&b, "%-*s = %s\n", width, p.Key, p.Value)
	}
	return WriteAtomic(path, []byte(b.String()))
}
