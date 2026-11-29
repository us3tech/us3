package config

import (
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/us3tech/us3/internal/shared/appfile"
)

//go:embed first.conf
var first string

// NewToken is a fresh API token: 32 random bytes, URL-safe.
func NewToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Create writes the file a start without one carries on with
// (docs/pumpwerk-ui-design.md §3): mainDir with the three paths derived
// from it, today's server defaults without credentials, the interface on
// this computer only, a random API token, and the manual mode — posted
// articles cannot be taken back, so nothing goes out on a desktop unasked.
// It also creates the source and done folders, so the first page has
// somewhere to look.
func Create(path, mainDir string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s: %w", path, fs.ErrExist)
	}
	if err := check("MainDir", mainDir); err != nil {
		return err
	}
	text := strings.NewReplacer("{{MainDir}}", mainDir, "{{Token}}", NewToken()).Replace(first)
	for _, sub := range []string{"in", "done"} {
		if err := os.MkdirAll(filepath.Join(mainDir, sub), 0o700); err != nil {
			return err
		}
	}
	return appfile.WriteAtomic(path, []byte(text))
}
