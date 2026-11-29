package layering

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// rules: what each tree may not import. Shared code knows neither tool,
// the tools know nothing of each other, and neither command reaches into
// the other tool (docs/shared-webui-design.md §5,
// docs/pumpwerk-ui-design.md §8).
var rules = []struct {
	dir       string
	forbidden []string
}{
	{"internal/shared", []string{"github.com/us3tech/us3/internal/turbine", "github.com/us3tech/us3/internal/pumpwerk"}},
	{"internal/turbine", []string{"github.com/us3tech/us3/internal/pumpwerk"}},
	{"internal/pumpwerk", []string{"github.com/us3tech/us3/internal/turbine"}},
	{"cmd/turbine", []string{"github.com/us3tech/us3/internal/pumpwerk"}},
	{"cmd/pumpwerk", []string{"github.com/us3tech/us3/internal/turbine"}},
}

// moduleRoot walks up to go.mod, as the i18n catalog test does.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no go.mod above %s", dir)
		}
		dir = parent
	}
}

// violations lists every import under dir of a path in forbidden or below
// it, test files included: a test that imports a tool drags it into the
// package's test binary all the same.
func violations(root, dir string, forbidden []string) ([]string, error) {
	var out []string
	fset := token.NewFileSet()
	err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			for _, bad := range forbidden {
				if path == bad || strings.HasPrefix(path, bad+"/") {
					rel, _ := filepath.Rel(root, p)
					out = append(out, filepath.ToSlash(rel)+" imports "+path)
				}
			}
		}
		return nil
	})
	return out, err
}

func TestTheLayersImportOnlyDownwards(t *testing.T) {
	root := moduleRoot(t)
	for _, r := range rules {
		found, err := violations(root, r.dir, r.forbidden)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range found {
			t.Error(v)
		}
	}
}

func TestTheCheckFindsAForbiddenImport(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "internal", "shared", "x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := "package x\n\nimport _ \"github.com/us3tech/us3/internal/turbine/web\"\n"
	if err := os.WriteFile(filepath.Join(dir, "x_test.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	found, err := violations(root, "internal/shared", []string{"github.com/us3tech/us3/internal/turbine"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || !strings.Contains(found[0], "internal/shared/x/x_test.go imports github.com/us3tech/us3/internal/turbine/web") {
		t.Errorf("found %q, want the one import in x_test.go", found)
	}
	if found, _ := violations(root, "internal/shared", []string{"github.com/us3tech/us3/internal/turb"}); len(found) != 0 {
		t.Errorf("a prefix that is not a whole path segment matched: %q", found)
	}
}
