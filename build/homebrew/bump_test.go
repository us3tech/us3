package homebrew_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const releaseJSON = `{"version":"0.1.0-beta.2","files":[
{"product":"turbine","platform":"macos","arch":"arm64","kind":"dmg","name":"turbine-0.1.0-beta.2-macos-arm64.dmg","sha256":"aaaa1111"},
{"product":"pmpwrk","platform":"macos","arch":"arm64","kind":"dmg","name":"pmpwrk-0.1.0-beta.2-macos-arm64.dmg","sha256":"bbbb2222"},
{"product":"turbine","platform":"linux","arch":"arm64","kind":"deb","name":"x.deb","sha256":"cccc3333"}]}`

// fakeGH answers "release list" from STABLE_TAG (with --exclude-pre-releases)
// or ANY_TAG, logs the downloaded tag and writes a fixed release.json to -D.
const fakeGH = `#!/bin/sh
case "$1 $2" in
"release list")
  case "$*" in
  *--exclude-pre-releases*) printf '%s' "$STABLE_TAG" ;;
  *) printf '%s' "$ANY_TAG" ;;
  esac ;;
"release download")
  echo "$3" >> "$GH_LOG"
  while [ $# -gt 0 ]; do
    [ "$1" = "-D" ] && out=$2
    shift
  done
  cp "$RELEASE_JSON" "$out/release.json" ;;
*) echo "unexpected: $*" >&2; exit 1 ;;
esac
`

func run(t *testing.T, stable, anyTag string) (tap, log string) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available")
	}
	script, err := filepath.Abs("bump.sh")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, body string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("gh", fakeGH, 0o755)
	rj := write("release.json", releaseJSON, 0o644)
	tap = filepath.Join(dir, "tap")
	log = filepath.Join(dir, "log")
	cmd := exec.Command("bash", script, tap)
	cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STABLE_TAG="+stable, "ANY_TAG="+anyTag, "GH_LOG="+log, "RELEASE_JSON="+rj)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bump.sh failed: %v\n%s", err, out)
	}
	return tap, log
}

func TestCaskContents(t *testing.T) {
	tap, _ := run(t, "", "v0.1.0-beta.2")
	for tool, sum := range map[string]string{"turbine": "aaaa1111", "pmpwrk": "bbbb2222"} {
		b, err := os.ReadFile(filepath.Join(tap, "Casks", tool+".rb"))
		if err != nil {
			t.Fatal(err)
		}
		got := string(b)
		for _, want := range []string{
			`version "0.1.0-beta.2"`,
			`sha256 "` + sum + `"`,
			`url "https://github.com/us3tech/us3/releases/download/v#{version}/` + tool + `-#{version}-macos-arm64.dmg"`,
			`app "` + tool + `.app"`,
			`homepage "https://us3.tech/` + tool + `/"`,
			`depends_on arch: :arm64`,
			`depends_on macos: :ventura`,
			"~/Library/LaunchAgents/us3." + tool + ".plist",
			"~/Library/Preferences/us3." + tool + ".app.plist",
			`Open Anyway`,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%s.rb lacks %q", tool, want)
			}
		}
		if strings.Contains(got, `trash: "~/Library/Application Support/us3"`) {
			t.Errorf("%s.rb zaps the shared data folder", tool)
		}
		if strings.Contains(got, "@") {
			t.Errorf("%s.rb has an unreplaced placeholder", tool)
		}
		if _, err := exec.LookPath("brew"); err == nil {
			// brew style takes a path, not a cask name.
			if out, err := exec.Command("brew", "style", filepath.Join(tap, "Casks", tool+".rb")).CombinedOutput(); err != nil {
				t.Errorf("brew style %s: %v\n%s", tool, err, out)
			}
		}
	}
}

func TestReleaseSelection(t *testing.T) {
	cases := []struct {
		name, stable, any, want string
	}{
		{"only prereleases", "", "v0.1.0-beta.2", "v0.1.0-beta.2"},
		{"stable beats newer prerelease", "v0.1.0", "v0.2.0-beta.1", "v0.1.0"},
		{"no releases", "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tap, log := run(t, c.stable, c.any)
			got, _ := os.ReadFile(log)
			if strings.TrimSpace(string(got)) != c.want {
				t.Errorf("downloaded %q, want %q", strings.TrimSpace(string(got)), c.want)
			}
			_, err := os.Stat(filepath.Join(tap, "Casks", "turbine.rb"))
			if (err == nil) != (c.want != "") {
				t.Errorf("cask written = %v, want %v", err == nil, c.want != "")
			}
		})
	}
}

// TestCaskLoadsInHomebrew loads the generated casks through brew from a
// throwaway tap; brew style alone does not prove the DSL loads.
func TestCaskLoadsInHomebrew(t *testing.T) {
	if _, err := exec.LookPath("brew"); err != nil {
		t.Skip("brew not available")
	}
	tap, _ := run(t, "", "v0.1.0-beta.2")
	const name = "local/us3test"
	if out, err := exec.Command("brew", "tap-new", "--no-git", name).CombinedOutput(); err != nil {
		t.Skipf("brew tap-new: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("brew", "untap", name).Run() })
	t.Cleanup(func() { _ = exec.Command("brew", "untrust", "--tap", name).Run() })
	repo, err := exec.Command("brew", "--repository", name).Output()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("brew", "trust", "--tap", name).CombinedOutput(); err != nil {
		t.Fatalf("brew trust: %v\n%s", err, out)
	}
	casks := filepath.Join(strings.TrimSpace(string(repo)), "Casks")
	if err := os.MkdirAll(casks, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"turbine", "pmpwrk"} {
		b, err := os.ReadFile(filepath.Join(tap, "Casks", tool+".rb"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(casks, tool+".rb"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("brew", "info", "--cask", name+"/"+tool)
		cmd.Env = append(os.Environ(), "HOMEBREW_NO_AUTO_UPDATE=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("brew info %s: %v\n%s", tool, err, out)
		}
	}
}
