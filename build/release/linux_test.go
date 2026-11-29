package main

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDebVersion(t *testing.T) {
	for in, want := range map[string]string{
		"0.1.0-beta.1": "0.1.0~beta.1",
		"0.1.0":        "0.1.0",
	} {
		if got := debVersion(in); got != want {
			t.Errorf("debVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPackageName(t *testing.T) {
	if got := packageName("turbine", "0.1.0-beta.1", "arm64", "deb"); got != "turbine-0.1.0-beta.1-linux-arm64.deb" {
		t.Errorf("got %q", got)
	}
	if got := packageName("pmpwrk", "0.1.0", "amd64", "tar.gz"); got != "pmpwrk-0.1.0-linux-amd64.tar.gz" {
		t.Errorf("got %q", got)
	}
}

func TestParseOnly(t *testing.T) {
	if got, err := parseOnly(""); err != nil || got != nil {
		t.Errorf("empty: %v %v", got, err)
	}
	got, err := parseOnly("linux, windows")
	if err != nil || !slices.Equal(got, []string{"linux", "windows"}) {
		t.Errorf("got %v %v", got, err)
	}
	if _, err := parseOnly("beos"); err == nil {
		t.Error("want error for an unknown platform")
	}
}

func TestSystemdUnits(t *testing.T) {
	for tool, want := range map[string]string{
		"turbine": "ExecStart=/usr/bin/turbine serve -no-browser",
		"pmpwrk":  "ExecStart=/usr/bin/pmpwrk serve -no-browser",
	} {
		b, err := os.ReadFile(filepath.Join("..", "linux", tool+".service"))
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range []string{want, "Restart=on-failure", "WantedBy=default.target"} {
			if !strings.Contains(string(b), w) {
				t.Errorf("%s.service lacks %q", tool, w)
			}
		}
	}
}

func TestReadmeLinux(t *testing.T) {
	for _, tool := range []string{"pmpwrk", "turbine"} {
		r := readmeFor(tool, "linux")
		for _, want := range []string{"systemctl --user enable --now " + tool, "~/.config/us3"} {
			if !strings.Contains(r, want) {
				t.Errorf("%s README lacks %q", tool, want)
			}
		}
		if strings.Contains(r, "{tool}") {
			t.Error("placeholder left in README")
		}
		if got := strings.Contains(r, "fuse3"); got != (tool == "turbine") {
			t.Errorf("%s README mentions fuse3: %v", tool, got)
		}
	}
}

func TestNfpmConfigFor(t *testing.T) {
	tb, err := nfpmConfig(filepath.Join("..", ".."), "turbine", "0.1.0-beta.1", "amd64", "/stage")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"version: 0.1.0~beta.1", "fuse3", "/usr/lib/systemd/user/turbine.service",
		"/usr/bin/turbine", "/usr/share/doc/turbine/README.txt", "/usr/share/doc/turbine/LICENSE",
		"arch: amd64", "/stage/turbine.service",
	} {
		if !strings.Contains(tb, want) {
			t.Errorf("turbine config lacks %q:\n%s", want, tb)
		}
	}
	pm, err := nfpmConfig(filepath.Join("..", ".."), "pmpwrk", "0.1.0-beta.1", "arm64", "/stage")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pm, "fuse3") {
		t.Errorf("pmpwrk config mentions fuse3:\n%s", pm)
	}
	if !strings.Contains(pm, "/usr/lib/systemd/user/pmpwrk.service") {
		t.Errorf("pmpwrk config lacks its unit:\n%s", pm)
	}
}

// stageFake lays out what stageLinux would, with a fake binary.
func stageFake(t *testing.T, tool string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), tool)
	if err := os.WriteFile(bin, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(t.TempDir(), "stage")
	if err := stageLinux(stage, filepath.Join("..", ".."), tool, bin); err != nil {
		t.Fatal(err)
	}
	return stage
}

func TestLinuxTarballContents(t *testing.T) {
	stage := stageFake(t, "turbine")
	dst := filepath.Join(t.TempDir(), "turbine-0.0.0-t-linux-amd64.tar.gz")
	if err := tarGzDir(dst, stage, "turbine"); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var names []string
	modes := map[string]int64{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
		modes[h.Name] = h.Mode & 0o777
	}
	want := []string{"LICENSE", "README.txt", "turbine", "turbine.service"}
	if !slices.Equal(names, want) {
		t.Errorf("entries %v, want %v", names, want)
	}
	if modes["turbine"] != 0o755 || modes["README.txt"] != 0o644 {
		t.Errorf("modes %v", modes)
	}
}

func TestLinuxPackagesBuildWithNfpm(t *testing.T) {
	if testing.Short() {
		t.Skip("runs nfpm")
	}
	if _, err := exec.LookPath(goCommand()); err != nil {
		t.Skip("no go command")
	}
	stage := stageFake(t, "turbine")
	out := t.TempDir()
	if err := nfpmPackages(filepath.Join("..", ".."), out, stage, "turbine", "0.1.0-beta.1", "amd64"); err != nil {
		if strings.Contains(err.Error(), "cannot fetch nfpm") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	for _, kind := range []string{"deb", "rpm"} {
		p := filepath.Join(out, packageName("turbine", "0.1.0-beta.1", "amd64", kind))
		if fi, err := os.Stat(p); err != nil || fi.Size() == 0 {
			t.Errorf("%s: %v", p, err)
		}
	}
}
