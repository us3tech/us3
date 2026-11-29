package web

import (
	"testing"

	"github.com/us3tech/us3/internal/shared/browsertest"
)

// browser and startBrowser keep the browser tests reading as before the
// driver moved to internal/shared (docs/shared-webui-design.md §2).
type browser = browsertest.Browser

func startBrowser(t *testing.T) *browser { return browsertest.Start(t) }
