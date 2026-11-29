package web

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/webui"
)

// The translation of a refused login against a real server. The user name
// is invented on every run: a real account must not collect failed logins
// (docs/web-design.md §6.3). A read host costs nothing.
func TestARealServerRefusesAnInventedUser(t *testing.T) {
	if testing.Short() {
		t.Skip("talks to Usenet")
	}
	readHost := os.Getenv("US3_TEST_READ_HOST")
	if readHost == "" || os.Getenv("US3_TEST_ACCESS") == "" || os.Getenv("US3_TEST_POST_HOST") == "" {
		t.Skip("US3_TEST_ACCESS, US3_TEST_POST_HOST or US3_TEST_READ_HOST not set")
	}
	b := make([]byte, 6)
	rand.Read(b)
	a := cli.Access{ReadHost: readHost, Port: 563, User: "us3-probe-" + hex.EncodeToString(b), Pass: "x", Timeout: 20 * time.Second}
	c, err := a.DialRead()
	if err == nil {
		c.Close()
		t.Fatal("an invented user was let in")
	}
	if got := webui.Classify(err); got == "unreachable" {
		t.Skipf("no network: %v", err)
	} else if got != "login" {
		t.Errorf("classify(%v) = %s, want login", err, got)
	}
}
