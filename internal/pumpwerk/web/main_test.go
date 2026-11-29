package web

import (
	"os"
	"testing"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// What the daemon words in the process language — why a file cannot be
// uploaded — must read the same on every machine the snapshots run on.
func TestMain(m *testing.M) {
	i18n.SetLang("en")
	os.Exit(m.Run())
}
