package main

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

type target struct {
	tool, pkg, goos, arch string
}

// targets lists the six builds: both tools for Windows on amd64 and arm64,
// and for macOS on arm64 only (docs/release-design.md §6).
func targets() []target {
	var ts []target
	for _, goos := range []string{"windows", "darwin"} {
		for _, tool := range []struct{ name, pkg string }{
			{"pmpwrk", "./cmd/pumpwerk"}, {"turbine", "./cmd/turbine"},
		} {
			for _, arch := range []string{"amd64", "arm64"} {
				if goos == "darwin" && arch == "amd64" {
					continue
				}
				ts = append(ts, target{tool.name, tool.pkg, goos, arch})
			}
		}
	}
	return ts
}

// zipName names a release ZIP; ver is without the leading v.
func zipName(tool, ver, goos, arch string) string {
	if goos == "darwin" {
		goos = "macos"
	}
	return fmt.Sprintf("%s-%s-%s-%s.zip", tool, ver, goos, arch)
}

// run builds every target from the module at root into out. version may
// carry the leading v of a tag; date (2006-01-02) goes into release.json.
// only limits the run to some platforms; nil builds all of them.
func run(root, out, version, date string, only []string) error {
	ver := strings.TrimPrefix(version, "v")
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "us3-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	for _, t := range targets() {
		platform := "windows"
		if t.goos == "darwin" {
			platform = "macos"
		}
		if !wants(only, platform) {
			continue
		}
		name := zipName(t.tool, ver, t.goos, t.arch)
		fmt.Println("building", name)
		bin := filepath.Join(work, t.goos+"-"+t.arch, t.tool)
		if t.goos == "windows" {
			bin += ".exe"
		}
		if err := goBuild(root, t, version, bin); err != nil {
			return err
		}
		stage := filepath.Join(work, "stage-"+name)
		if t.goos == "windows" {
			if err := stageWindows(stage, t.tool, bin); err != nil {
				return err
			}
		} else {
			icns := filepath.Join(root, "build", "desktop", t.tool, "app.icns")
			if err := assembleBundle(stage, t.tool, ver, bin, icns); err != nil {
				return err
			}
			app := filepath.Join(stage, t.tool+".app")
			signAdHoc(app)
			if err := maybeBuildDMG(out, ver, t.tool, app); err != nil {
				return err
			}
		}
		if err := os.WriteFile(filepath.Join(stage, "README.txt"), []byte(readmeFor(t.tool, t.goos)), 0o644); err != nil {
			return err
		}
		if err := zipDir(filepath.Join(out, name), stage); err != nil {
			return err
		}
	}
	if wants(only, "linux") {
		if err := buildLinux(root, out, work, version); err != nil {
			return err
		}
	}
	if err := synologyStep(only, ver, func() error { return buildSynology(root, out, work, version) }); err != nil {
		return err
	}
	return writeManifest(out, ver, date)
}

// synologyStep runs build when the package is wanted. A build from an
// untagged tree has no DSM version, so a run without -only skips the
// package then; every other failure fails the run.
func synologyStep(only []string, ver string, build func() error) error {
	if !wants(only, "synology") {
		return nil
	}
	if _, err := dsmVersion(ver); err != nil {
		if len(only) > 0 {
			return err
		}
		fmt.Println("note: no Synology package:", err)
		return nil
	}
	return build()
}

// goCommand is the Makefile's $(GO), passed as GO, so a release builds
// with the same toolchain as the rest of make.
func goCommand() string {
	if g := os.Getenv("GO"); g != "" {
		return g
	}
	return "go"
}

func goBuild(root string, t target, version, outPath string) error {
	cmd := exec.Command(goCommand(), "build", "-trimpath",
		"-ldflags", "-s -w -X github.com/us3tech/us3/internal/shared/version.Version="+version,
		"-o", outPath, t.pkg)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+t.goos, "GOARCH="+t.arch)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build %s %s/%s: %w", t.tool, t.goos, t.arch, err)
	}
	return nil
}

func stageWindows(stage, tool, bin string) error {
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return err
	}
	return copyFile(bin, filepath.Join(stage, tool+".exe"), 0o755)
}

// assembleBundle lays out <tool>.app/Contents/{Info.plist,MacOS,Resources}
// under stage (docs/release-design.md §5).
func assembleBundle(stage, tool, ver, bin, icns string) error {
	contents := filepath.Join(stage, tool+".app", "Contents")
	for _, d := range []string{"MacOS", "Resources"} {
		if err := os.MkdirAll(filepath.Join(contents, d), 0o755); err != nil {
			return err
		}
	}
	plist := infoPlist(tool, "us3."+tool+".app", ver)
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), plist, 0o644); err != nil {
		return err
	}
	if err := copyFile(bin, filepath.Join(contents, "MacOS", tool), 0o755); err != nil {
		return err
	}
	return copyFile(icns, filepath.Join(contents, "Resources", "app.icns"), 0o644)
}

// signAdHoc signs the bundle only where codesign works; without an
// accepted Xcode license it fails, and the Go linker's own ad-hoc
// signature has to do (docs/release-design.md §5).
func signAdHoc(app string) {
	if out, err := exec.Command("codesign", "-s", "-", "--force", app).CombinedOutput(); err != nil {
		fmt.Printf("note: %s left without codesign signature (%v: %s)\n",
			filepath.Base(app), err, strings.TrimSpace(string(out)))
	}
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// zipDir writes the tree under root into a ZIP with slash paths and
// explicit modes: 0755 for directories, anything under MacOS/ and *.exe,
// 0644 otherwise. A ZIP carries the mode of each file, and the bundle
// does not start without its executable bit.
func zipDir(dst, root string) error {
	var paths []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && p != root {
			paths = append(paths, p)
		}
		return err
	})
	if err != nil {
		return err
	}
	sort.Strings(paths)

	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	for _, p := range paths {
		rel, _ := filepath.Rel(root, p)
		name := filepath.ToSlash(rel)
		info, err := os.Stat(p)
		if err != nil {
			f.Close()
			return err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			f.Close()
			return err
		}
		hdr.Name = name
		switch {
		case info.IsDir():
			hdr.Name += "/"
			hdr.SetMode(fs.ModeDir | 0o755)
		default:
			mode := fs.FileMode(0o644)
			if strings.Contains(name, ".app/Contents/MacOS/") || strings.HasSuffix(name, ".exe") {
				mode = 0o755
			}
			hdr.SetMode(mode)
			hdr.Method = zip.Deflate
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			f.Close()
			return err
		}
		if info.IsDir() {
			continue
		}
		in, err := os.Open(p)
		if err != nil {
			f.Close()
			return err
		}
		_, err = io.Copy(w, in)
		in.Close()
		if err != nil {
			f.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
