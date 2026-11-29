package main

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

// A task scheduler starts turbine without the user's environment; both
// files must be reachable by flag alone.
func TestAccessAndLibraryComeFromFlags(t *testing.T) {
	dir := t.TempDir()
	access := filepath.Join(dir, "elsewhere-access")
	if err := os.WriteFile(access, []byte("Host = news.example.invalid\nUser = u\nPass = p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("US3_ACCESS", "")
	t.Setenv("NNTP_USER", "")
	t.Setenv("NNTP_PASS", "")

	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	c := addCommon(fs)
	if err := fs.Parse([]string{"-access", access, "-library", filepath.Join(dir, "lib")}); err != nil {
		t.Fatal(err)
	}
	acc, _, p := c.open()
	defer p.Close()
	if acc.Host != "news.example.invalid" || acc.User != "u" {
		t.Errorf("access = %+v, want the file named by -access", acc)
	}
}
