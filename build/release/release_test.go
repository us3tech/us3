package main

import (
	"archive/zip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestZipNames(t *testing.T) {
	if got := zipName("pmpwrk", "0.1.0", "windows", "amd64"); got != "pmpwrk-0.1.0-windows-amd64.zip" {
		t.Errorf("windows: %q", got)
	}
	if got := zipName("turbine", "0.1.0", "darwin", "arm64"); got != "turbine-0.1.0-macos-arm64.zip" {
		t.Errorf("darwin: %q", got)
	}
}

func TestSixTargets(t *testing.T) {
	seen := map[string]bool{}
	for _, tg := range targets() {
		if tg.goos == "darwin" && tg.arch == "amd64" {
			t.Errorf("Intel Mac target %s", tg.tool)
		}
		seen[zipName(tg.tool, "1", tg.goos, tg.arch)] = true
	}
	if len(seen) != 6 {
		t.Errorf("got %d distinct targets, want 6", len(seen))
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name, product, platform, arch, kind string
		ok                                  bool
	}{
		{"turbine-0.1.0-windows-amd64.zip", "turbine", "windows", "amd64", "zip", true},
		{"turbine-0.1.0-x64.msi", "", "", "", "", false},
		{"pmpwrk-0.1.0-macos-arm64.zip", "pmpwrk", "macos", "arm64", "zip", true},
		{"turbine-0.1.0-synology-x86_64.spk", "turbine", "synology", "amd64", "spk", true},
		{"turbine-0.1.0-synology-armv8.spk", "turbine", "synology", "arm64", "spk", true},
		{"turbine-0.2.0-rc1-windows-amd64.zip", "turbine", "windows", "amd64", "zip", true},
		{"pmpwrk-0.1.0-3-gabc123-dirty-macos-arm64.zip", "pmpwrk", "macos", "arm64", "zip", true},
		{"release.json", "", "", "", "", false},
		{"notes.txt", "", "", "", "", false},
	}
	for _, c := range cases {
		p, pl, a, k, ok := classify(c.name)
		if p != c.product || pl != c.platform || a != c.arch || k != c.kind || ok != c.ok {
			t.Errorf("classify(%q) = %q %q %q %q %v", c.name, p, pl, a, k, ok)
		}
	}
}

func TestClassifyRecognisesEveryTargetZip(t *testing.T) {
	for _, tg := range targets() {
		name := zipName(tg.tool, "0.1.0", tg.goos, tg.arch)
		p, pl, a, k, ok := classify(name)
		wantPl := tg.goos
		if wantPl == "darwin" {
			wantPl = "macos"
		}
		if !ok || p != tg.tool || pl != wantPl || a != tg.arch || k != "zip" {
			t.Errorf("classify(%q) = %q %q %q %q %v", name, p, pl, a, k, ok)
		}
	}
}

func TestClassifyLinuxAndPrerelease(t *testing.T) {
	cases := []struct {
		name, product, platform, arch, kind string
		ok                                  bool
	}{
		{"turbine-0.1.0-beta.1-linux-arm64.deb", "turbine", "linux", "arm64", "deb", true},
		{"turbine-0.1.0-beta.1-linux-amd64.rpm", "turbine", "linux", "amd64", "rpm", true},
		{"pmpwrk-0.1.0-beta.1-linux-amd64.tar.gz", "pmpwrk", "linux", "amd64", "tar.gz", true},
		{"turbine-0.1.0-beta.1-macos-arm64.dmg", "turbine", "macos", "arm64", "dmg", true},
		{"turbine-0.1.0-beta.1-windows-amd64.msi", "turbine", "windows", "amd64", "msi", true},
		{"turbine-0.1.0-linux-amd64.tar.gz.sha256", "", "", "", "", false},
	}
	for _, c := range cases {
		p, pl, a, k, ok := classify(c.name)
		if p != c.product || pl != c.platform || a != c.arch || k != c.kind || ok != c.ok {
			t.Errorf("classify(%q) = %q %q %q %q %v", c.name, p, pl, a, k, ok)
		}
	}
}

func TestWriteManifest(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "turbine-0.1.0-windows-amd64.zip"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeManifest(dir, "0.1.0", "2026-12-01"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != "0.1.0" || m.Date != "2026-12-01" || len(m.Files) != 1 {
		t.Fatalf("manifest = %+v", m)
	}
	f := m.Files[0]
	want := manifestFile{"turbine", "windows", "amd64", "zip", "turbine-0.1.0-windows-amd64.zip", 3,
		"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", "900150983cd24fb0d6963f7d28e17f72", ""}
	if f != want {
		t.Errorf("file = %+v, want %+v", f, want)
	}
	// A second run must not list release.json itself and must be identical.
	if err := writeManifest(dir, "0.1.0", "2026-12-01"); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(filepath.Join(dir, "release.json"))
	if string(again) != string(raw) {
		t.Error("manifest not reproducible")
	}
}

// The package source shows the DSM form of the version; the site reads it
// from release.json instead of mapping the version itself.
func TestWriteManifestDSMVersion(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"turbine-0.2.0-beta.3-synology-noarch.spk", "turbine-0.2.0-beta.3-linux-amd64.deb"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeManifest(dir, "0.2.0-beta.3", "2026-12-01"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Files []map[string]any `json:"files"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for _, f := range m.Files {
		got[f["kind"].(string)] = f["dsm_version"]
	}
	if got["spk"] != "0.2.0-1003" {
		t.Errorf("spk dsm_version = %v, want 0.2.0-1003", got["spk"])
	}
	if v, ok := got["deb"]; v != nil || !ok {
		t.Errorf("deb carries dsm_version %v", v)
	}
	// A package whose version DSM cannot express must not reach the source.
	if err := writeManifest(dir, "0.2.0-alpha.1", "2026-12-01"); err == nil {
		t.Error("manifest written for a version without a DSM form")
	}
}

func TestInfoPlist(t *testing.T) {
	pm := string(infoPlist("pmpwrk", "us3.pmpwrk.app", "0.1.0"))
	for _, want := range []string{
		"<key>CFBundleIdentifier</key>\n\t<string>us3.pmpwrk.app</string>",
		"<key>CFBundleExecutable</key>\n\t<string>pmpwrk</string>",
		"<key>LSUIElement</key>\n\t<true/>",
		"<key>CFBundleShortVersionString</key>\n\t<string>0.1.0</string>",
		"<key>CFBundleIconFile</key>\n\t<string>app</string>",
	} {
		if !strings.Contains(pm, want) {
			t.Errorf("pmpwrk plist lacks %q", want)
		}
	}
	if strings.Contains(pm, "CFBundleURLTypes") {
		t.Error("pmpwrk plist declares URL types")
	}
	tb := string(infoPlist("turbine", "us3.turbine.app", "0.1.0"))
	for _, want := range []string{"us3.turbine.app", "CFBundleURLTypes", "<string>nzblnk</string>"} {
		if !strings.Contains(tb, want) {
			t.Errorf("turbine plist lacks %q", want)
		}
	}

	if testing.Short() {
		t.Skip("plutil check skipped under -short")
	}
	plutil, err := exec.LookPath("plutil")
	if err != nil {
		t.Skip("plutil not installed")
	}
	for name, body := range map[string]string{"pmpwrk": pm, "turbine": tb} {
		p := filepath.Join(t.TempDir(), "Info.plist")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(plutil, "-lint", p).CombinedOutput(); err != nil {
			t.Errorf("plutil -lint %s: %v: %s", name, err, out)
		}
	}
}

func TestReadmeWindows(t *testing.T) {
	r := readmeFor("pmpwrk", "windows")
	for _, want := range []string{
		"Unblock", "Run anyway", "Smart App Control",
		"Zulassen", "Trotzdem ausführen", "Intelligente App-Steuerung",
		`%AppData%\us3`, "pmpwrk.exe",
	} {
		if !strings.Contains(r, want) {
			t.Errorf("README lacks %q", want)
		}
	}
	if strings.Contains(r, "{tool}") {
		t.Error("placeholder left in README")
	}
}

func TestReadmeMac(t *testing.T) {
	for _, tool := range []string{"pmpwrk", "turbine"} {
		r := readmeFor(tool, "darwin")
		for _, want := range []string{"xattr -c /Applications/" + tool + ".app", "Library/Application Support/us3"} {
			if !strings.Contains(r, want) {
				t.Errorf("%s README lacks %q", tool, want)
			}
		}
	}
}

func TestTheBundleZipKeepsTheExecutableBit(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake")
	icns := filepath.Join(dir, "app.icns")
	for _, p := range []string{bin, icns} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stage := filepath.Join(dir, "stage")
	if err := assembleBundle(stage, "pmpwrk", "0.1.0", bin, icns); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "out.zip")
	if err := zipDir(dst, stage); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	modes := map[string]os.FileMode{}
	for _, f := range zr.File {
		if strings.Contains(f.Name, `\`) {
			t.Errorf("backslash in %q", f.Name)
		}
		modes[f.Name] = f.Mode().Perm()
	}
	for name, want := range map[string]os.FileMode{
		"pmpwrk.app/Contents/MacOS/pmpwrk":       0o755,
		"pmpwrk.app/Contents/Info.plist":         0o644,
		"pmpwrk.app/Contents/Resources/app.icns": 0o644,
	} {
		if got, ok := modes[name]; !ok || got != want {
			t.Errorf("%s: mode %v (present %v), want %v", name, got, ok, want)
		}
	}
}

func TestTheReleaseBuildsWithTheMakefilesGo(t *testing.T) {
	t.Setenv("GO", "")
	if g := goCommand(); g != "go" {
		t.Errorf("without GO: %q, want go", g)
	}
	t.Setenv("GO", "/opt/go1.25/bin/go")
	if g := goCommand(); g != "/opt/go1.25/bin/go" {
		t.Errorf("with GO: %q", g)
	}
}

func TestWriteManifestFailsWithoutFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeManifest(dir, "0.1.0", "2026-12-01"); err == nil {
		t.Error("want error for a directory without release files")
	}
}

func TestBuiltBinaryReportsVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	if _, err := exec.LookPath(goCommand()); err != nil {
		t.Skip("no go command")
	}
	bin := filepath.Join(t.TempDir(), "turbine")
	tg := target{"turbine", "./cmd/turbine", runtime.GOOS, runtime.GOARCH}
	if err := goBuild(filepath.Join("..", ".."), tg, "9.9.9-test", bin); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "version")
	home := t.TempDir()
	cmd.Env = append(os.Environ(), "US3_LANG=en", "HOME="+home, "US3_CONFIG_DIR="+home)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if !strings.Contains(string(out), "9.9.9-test") {
		t.Errorf("output %q does not report the injected version", out)
	}
}

func TestManifestCommandWritesReleaseJSON(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{
		"turbine-0.1.0-beta.1-linux-amd64.deb",
		"turbine-0.1.0-beta.1-windows-arm64.msi",
		"pmpwrk-0.1.0-beta.1-macos-arm64.dmg",
		"notes.txt",
	} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := manifestCommand([]string{"-dir", dir, "-version", "v0.1.0-beta.1", "-date", "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != "0.1.0-beta.1" || m.Date != "2026-12-01" || len(m.Files) != 3 {
		t.Fatalf("manifest = %+v", m)
	}
	if err := manifestCommand([]string{"-dir", dir}); err == nil {
		t.Error("missing -version must fail")
	}
}
