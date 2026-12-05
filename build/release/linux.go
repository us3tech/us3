package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"text/template"
)

// nfpmModule is pinned so a release does not change with the newest nfpm.
const nfpmModule = "github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.43.0"

var linuxArches = []string{"amd64", "arm64"}

var linuxTools = []struct{ name, pkg, description string }{
	{"pmpwrk", "./cmd/pumpwerk", "Posts files to Usenet with PAR2 recovery data"},
	{"turbine", "./cmd/turbine", "Streams and downloads from Usenet, serves the library over WebDAV"},
}

// debVersion turns a pre-release into the form deb and rpm sort correctly:
// 0.1.0-beta.1 becomes 0.1.0~beta.1 and sorts before 0.1.0.
func debVersion(ver string) string {
	return strings.Replace(ver, "-", "~", 1)
}

func packageName(tool, ver, arch, kind string) string {
	return fmt.Sprintf("%s-%s-linux-%s.%s", tool, ver, arch, kind)
}

// parseOnly validates the -only list; nil means every platform.
func parseOnly(s string) ([]string, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		switch p {
		case "windows", "macos", "linux", "synology":
			out = append(out, p)
		default:
			return nil, fmt.Errorf("unknown platform %q in -only (windows, macos, linux, synology)", p)
		}
	}
	return out, nil
}

func wants(only []string, platform string) bool {
	if len(only) == 0 {
		return true
	}
	for _, p := range only {
		if p == platform {
			return true
		}
	}
	return false
}

// stageLinux lays out the files shared by the tarball and the packages.
func stageLinux(stage, root, tool, bin string) error {
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return err
	}
	if err := copyFile(bin, filepath.Join(stage, tool), 0o755); err != nil {
		return err
	}
	if err := copyFile(filepath.Join(root, "build", "linux", tool+".service"), filepath.Join(stage, tool+".service"), 0o644); err != nil {
		return err
	}
	if err := copyFile(filepath.Join(root, "LICENSE"), filepath.Join(stage, "LICENSE"), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stage, "README.txt"), []byte(readmeFor(tool, "linux")), 0o644)
}

// nfpmConfig renders build/linux/nfpm.yaml.tmpl for one package.
func nfpmConfig(root, tool, ver, arch, stage string) (string, error) {
	tmpl, err := template.ParseFiles(filepath.Join(root, "build", "linux", "nfpm.yaml.tmpl"))
	if err != nil {
		return "", err
	}
	data := struct {
		Tool, Arch, Version, Stage, Description string
		Depends                                 []string
	}{Tool: tool, Arch: arch, Version: debVersion(ver), Stage: stage}
	for _, t := range linuxTools {
		if t.name == tool {
			data.Description = t.description
		}
	}
	if tool == "turbine" {
		data.Depends = []string{"fuse3"}
	}
	var b bytes.Buffer
	if err := tmpl.Execute(&b, data); err != nil {
		return "", err
	}
	return b.String(), nil
}

// nfpmPackages writes the .deb and .rpm for one tool and architecture into
// out, under the release file names.
func nfpmPackages(root, out, stage, tool, ver, arch string) error {
	cfg, err := nfpmConfig(root, tool, ver, arch, stage)
	if err != nil {
		return err
	}
	cfgPath := filepath.Join(filepath.Dir(stage), "nfpm-"+tool+"-"+arch+".yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		return err
	}
	for _, kind := range []string{"deb", "rpm"} {
		target, err := filepath.Abs(filepath.Join(out, packageName(tool, ver, arch, kind)))
		if err != nil {
			return err
		}
		cmd := exec.Command(goCommand(), "run", nfpmModule, "pkg",
			"--config", cfgPath, "--packager", kind, "--target", target)
		// Outside the module, so go run takes the pinned version as is.
		cmd.Dir = filepath.Dir(stage)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			msg := stderr.String()
			for _, net := range []string{"dial tcp", "no such host", "proxy.golang.org", "i/o timeout", "no matching versions", "unrecognized import"} {
				if strings.Contains(msg, net) {
					return fmt.Errorf("cannot fetch nfpm: %s", strings.TrimSpace(msg))
				}
			}
			return fmt.Errorf("nfpm %s %s %s: %w: %s", kind, tool, arch, err, strings.TrimSpace(msg))
		}
	}
	return nil
}

// tarGzDir writes the files directly under root into a .tar.gz in sorted
// order with fixed modes (0755 for exe, 0644 otherwise) and no
// timestamps or owners, so the same input gives the same bytes.
func tarGzDir(dst, root, exe string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			f.Close()
			return err
		}
		mode := int64(0o644)
		if name == exe {
			mode = 0o755
		}
		hdr := &tar.Header{Name: name, Mode: mode, Size: int64(len(data)), Typeflag: tar.TypeReg, Format: tar.FormatPAX}
		if err := tw.WriteHeader(hdr); err != nil {
			f.Close()
			return err
		}
		if _, err := io.Copy(tw, bytes.NewReader(data)); err != nil {
			f.Close()
			return err
		}
	}
	if err := tw.Close(); err != nil {
		f.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// linuxBinary builds a static, cgo-free Linux binary of tool into work and
// returns its path. The Synology package takes the same turbine binaries
// as the Linux packages; within one run they are built once.
func linuxBinary(root, work, version, tool, arch string) (string, error) {
	bin := filepath.Join(work, "linux-"+arch, tool)
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	for _, tl := range linuxTools {
		if tl.name == tool {
			return bin, goBuild(root, target{tl.name, tl.pkg, "linux", arch}, version, bin)
		}
	}
	return "", fmt.Errorf("no Linux tool %q", tool)
}

// buildLinux builds both tools for both architectures: a tarball, a deb
// and an rpm each.
func buildLinux(root, out, work, version string) error {
	ver := strings.TrimPrefix(version, "v")
	for _, tl := range linuxTools {
		for _, arch := range linuxArches {
			name := packageName(tl.name, ver, arch, "tar.gz")
			fmt.Println("building", name)
			bin, err := linuxBinary(root, work, version, tl.name, arch)
			if err != nil {
				return err
			}
			stage := filepath.Join(work, "stage-"+tl.name+"-linux-"+arch, "files")
			if err := stageLinux(stage, root, tl.name, bin); err != nil {
				return err
			}
			if err := tarGzDir(filepath.Join(out, name), stage, tl.name); err != nil {
				return err
			}
			fmt.Println("packaging", packageName(tl.name, ver, arch, "deb"), "and rpm")
			if err := nfpmPackages(root, out, stage, tl.name, ver, arch); err != nil {
				return err
			}
		}
	}
	return nil
}
