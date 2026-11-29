package siterelease_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGH answers "release list" from STABLE_TAG (when --exclude-pre-releases
// is given) or ANY_TAG, and logs "release download" calls.
const fakeGH = `#!/bin/sh
case "$1 $2" in
"release list")
  case "$*" in
  *--exclude-pre-releases*) printf '%s' "$STABLE_TAG" ;;
  *) printf '%s' "$ANY_TAG" ;;
  esac ;;
"release download") echo "$3" >> "$GH_LOG"; [ -z "$NO_ASSET" ] || { echo "no assets match" >&2; exit 1; } ;;
*) echo "unexpected: $*" >&2; exit 1 ;;
esac
`

func TestSiteReleasePicksStableOnceOneExists(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	script, err := filepath.Abs("../site-release.sh")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, stable, any, want, noAsset string
	}{
		{"only prereleases", "", "v0.1.0-beta.2", "v0.1.0-beta.2", ""},
		{"stable beats newer prerelease", "v0.1.0", "v0.2.0-beta.1", "v0.1.0", ""},
		{"no releases", "", "", "", ""},
		{"release without release.json", "v0.1.0", "v0.1.0", "v0.1.0", "1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(fakeGH), 0o755); err != nil {
				t.Fatal(err)
			}
			log := filepath.Join(dir, "log")
			cmd := exec.Command("bash", script, "us3tech/us3", filepath.Join(dir, "out"))
			cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"NO_ASSET="+c.noAsset, "STABLE_TAG="+c.stable, "ANY_TAG="+c.any, "GH_LOG="+log)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("script failed: %v\n%s", err, out)
			}
			if c.noAsset != "" {
				if !strings.Contains(string(out), "no release.json in v0.1.0") {
					t.Errorf("no warning on stderr: %s", out)
				}
				if _, err := os.Stat(filepath.Join(dir, "out", "release.json")); err == nil {
					t.Error("release.json written")
				}
			}
			got, _ := os.ReadFile(log)
			if strings.TrimSpace(string(got)) != c.want {
				t.Errorf("downloaded %q, want %q", strings.TrimSpace(string(got)), c.want)
			}
		})
	}
}
