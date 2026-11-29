package i18n

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// templateCall finds {{.T "…"}}, {{$.Tf "…" …}} and {{.P.T "…"}} in a
// template: the page type of internal/shared/webui carries T and Tf as
// methods, so a template key is as checkable as one in Go. A variable
// ({{$p.T "…"}}) is not found — templates reach the page through . or $.
var templateCall = regexp.MustCompile(`\{\{-?\s*\$?(?:\.\w+)*\.Tf?\s+"((?:[^"\\]|\\.)*)"`)

// i18nImportPath is what every call site imports to reach T and Tf.
const i18nImportPath = "github.com/us3tech/us3/internal/shared/i18n"

// allowedUncataloged lists i18n.T/Tf keys that are deliberately absent from
// catalogDE. Empty for now: the four language-neutral protocol strings this
// once would have needed (cmd/us3probe's MODE READER lines, STAT %s → 430,
// "  ok ") were given real identity entries instead, so they need no
// exemption here. Kept so a future language-neutral string has somewhere to
// go without weakening the check for everything else.
var allowedUncataloged = map[string]bool{}

// repoRoot walks up from the current package directory to the module root,
// identified by go.mod. Tests run with their package directory as the
// working directory, so this is more reliable than a relative path, which
// would break if the package ever moved.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no go.mod found above %s", dir)
		}
		dir = parent
	}
}

// callSite is one i18n.T/Tf invocation found in the tree.
type callSite struct {
	key      string
	position string
}

// constString evaluates an expression that is a string literal, or string
// literals joined with +, to its constant value. Concatenation is exactly
// the shape long message keys take (see cmd/us3probe/main.go's read-probe
// message), so a checker blind to it would have its blind spot precisely
// where keys are most likely to hide.
func constString(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		if err != nil {
			return "", false
		}
		return s, true
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		x, ok := constString(e.X)
		if !ok {
			return "", false
		}
		y, ok := constString(e.Y)
		if !ok {
			return "", false
		}
		return x + y, true
	default:
		return "", false
	}
}

// findCallSites parses every non-test .go file under root and collects the
// literal string key of every call to the i18n package's T, Tf, TIn or TfIn
// function, however it was imported and aliased, plus every {{.T "…"}} /
// {{.Tf "…"}} style key found in a *.tmpl file (see templateCall).
//
// Only a compile-time constant key (a literal, or literals joined with +)
// can be checked statically; a call built from a runtime value — e.g. a
// variable, a fmt.Sprintf result, string(x) — would need a dynamic check
// instead, so it is skipped here rather than misreported. As of this
// writing every call site in the repo resolves to a constant, so nothing is
// silently excluded in practice.
func findCallSites(t *testing.T, root string) []callSite {
	t.Helper()
	var sites []callSite
	fset := token.NewFileSet()

	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".tmpl") {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range templateCall.FindAllSubmatchIndex(data, -1) {
				key, err := strconv.Unquote(`"` + string(data[m[2]:m[3]]) + `"`)
				if err != nil {
					return fmt.Errorf("%s: unreadable key %s", path, data[m[2]:m[3]])
				}
				line := 1 + bytes.Count(data[:m[0]], []byte("\n"))
				sites = append(sites, callSite{key: key, position: fmt.Sprintf("%s:%d", path, line)})
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return fmt.Errorf("parsing %s: %w", path, err)
		}

		// Resolve whatever local name this file gave the i18n import — a
		// plain import takes the package name "i18n", but an alias would
		// change what identifier the call sites use.
		alias := ""
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil || p != i18nImportPath {
				continue
			}
			if imp.Name != nil {
				alias = imp.Name.Name
			} else {
				alias = "i18n"
			}
		}
		if alias == "" {
			return nil // file doesn't import i18n at all
		}

		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != alias {
				return true
			}
			argIdx := 0
			switch sel.Sel.Name {
			case "T", "Tf":
			case "TIn", "TfIn":
				argIdx = 1
			default:
				return true
			}
			if len(call.Args) <= argIdx {
				return true
			}
			key, ok := constString(call.Args[argIdx])
			if !ok {
				return true // dynamic key, can't check statically
			}
			sites = append(sites, callSite{
				key:      key,
				position: fset.Position(call.Args[argIdx].Pos()).String(),
			})
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}
	return sites
}

// TestCallSiteKeysAreCataloged guards the promise that every new message
// gets its catalog entry immediately. Without this, a message can compile,
// pass every other test, and still silently fall back to English for German
// operators because nobody ran the program in German to notice.
func TestCallSiteKeysAreCataloged(t *testing.T) {
	for _, site := range findCallSites(t, repoRoot(t)) {
		if allowedUncataloged[site.key] {
			continue
		}
		if _, ok := catalogDE[site.key]; !ok {
			t.Errorf("%s: i18n key %q has no entry in catalogDE", site.position, site.key)
		}
	}
}

// TestCatalogHasNoDeadEntries is the other direction: an entry whose call site
// is gone stays behind as a translation nobody reads. It survives every other
// test, and it makes the catalog look more complete than it is — the next
// reader assumes a message is covered because a similar-looking key is there.
//
// Dynamic keys (a variable passed to T/Tf) can't be seen statically, so a key
// only reachable that way would be reported here wrongly. There is none today;
// should one appear, it belongs in allowedUnused with its reason.
func TestCatalogHasNoDeadEntries(t *testing.T) {
	used := map[string]bool{}
	for _, site := range findCallSites(t, repoRoot(t)) {
		used[site.key] = true
	}
	for key := range catalogDE {
		if !used[key] && !allowedUnused[key] {
			t.Errorf("catalogDE has %q, but nothing calls T/Tf with it any more", key)
		}
	}
}

// allowedUnused lists catalog entries kept on purpose even though no call site
// mentions them literally.
var allowedUnused = map[string]bool{}

func TestCallSitesIncludeTInAndTemplates(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n"), 0o600)
	os.WriteFile(filepath.Join(root, "a.go"), []byte(`package a

import "github.com/us3tech/us3/internal/shared/i18n"

func f(lang string) string { return i18n.TIn(lang, "from TIn") + i18n.TfIn(lang, "from %s", "TfIn") }
`), 0o600)
	os.MkdirAll(filepath.Join(root, "web"), 0o700)
	os.WriteFile(filepath.Join(root, "web", "page.tmpl"), []byte(
		`<h1>{{.T "Library"}}</h1>{{range .Rows}}{{$.T "Rename"}}{{end}}`+
			`{{- .Tf "%d of %d" .A .B}} {{ $.Tf "Say \"hi\"" }} {{.P.T "Nested"}} {{.Tab}}`), 0o600)

	got := map[string]bool{}
	for _, s := range findCallSites(t, root) {
		got[s.key] = true
	}
	for _, want := range []string{"from TIn", "from %s", "Library", "Rename", "%d of %d", `Say "hi"`, "Nested"} {
		if !got[want] {
			t.Errorf("key %q not found; found %v", want, got)
		}
	}
}
