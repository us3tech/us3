package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/template"
	"time"
)

// synologyPort is turbine's default interface port, the one the tile and
// app/turbine.sc name.
const synologyPort = 8765

// spkTime stamps every entry; GNU tar calls the zero time "implausibly old".
var spkTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

var synologyIconSizes = []int{16, 24, 32, 48, 64, 72, 256}

// dsmVersion maps a release version to DSM's <x.y.z>-<build> form, whose
// parts DSM compares as numbers: beta.N becomes 1000+N, rc.N 5000+N and a
// stable release 9000, so 0.1.0-beta.2 < 0.1.0-rc.1 < 0.1.0.
func dsmVersion(ver string) (string, error) {
	base, pre, hasPre := strings.Cut(ver, "-")
	parts := strings.Split(base, ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("version %q is not x.y.z", ver)
	}
	for _, p := range parts {
		if !digits(p) {
			return "", fmt.Errorf("version %q is not x.y.z", ver)
		}
	}
	if !hasPre {
		return base + "-9000", nil
	}
	kind, n, _ := strings.Cut(pre, ".")
	offset := map[string]int{"beta": 1000, "rc": 5000}[kind]
	if offset == 0 || !digits(n) || len(n) > 3 {
		return "", fmt.Errorf("DSM has no build number for pre-release %q (beta.N or rc.N, N below 1000)", pre)
	}
	num, _ := strconv.Atoi(n)
	return fmt.Sprintf("%s-%d", base, offset+num), nil
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func spkName(ver string) string {
	return fmt.Sprintf("turbine-%s-synology-noarch.spk", ver)
}

type tarFile struct {
	name string
	mode int64
	data []byte
}

// writeTar writes files and their parent directories in sorted order as
// plain ustar entries, owned by 0/0 at spkTime: no PAX records, which is
// where host xattrs would travel.
func writeTar(w *bytes.Buffer, files []tarFile) error {
	all := map[string]tarFile{}
	for _, f := range files {
		all[f.name] = f
		for d := path.Dir(f.name); d != "."; d = path.Dir(d) {
			all[d+"/"] = tarFile{name: d + "/", mode: 0o755}
		}
	}
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	sort.Strings(names)
	tw := tar.NewWriter(w)
	for _, n := range names {
		f := all[n]
		hdr := &tar.Header{Name: n, Mode: f.mode, ModTime: spkTime, Format: tar.FormatUSTAR}
		if strings.HasSuffix(n, "/") {
			hdr.Typeflag = tar.TypeDir
		} else {
			hdr.Typeflag = tar.TypeReg
			hdr.Size = int64(len(f.data))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if _, err := tw.Write(f.data); err != nil {
			return err
		}
	}
	return tw.Close()
}

func renderTemplate(file string, data any) ([]byte, error) {
	tmpl, err := template.ParseFiles(file)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	err = tmpl.Execute(&b, data)
	return b.Bytes(), err
}

// synologyUIConfig is the tile as shipped; the start script only rewrites
// its port from turbine's settings.
func synologyUIConfig(root string) ([]byte, error) {
	return renderTemplate(filepath.Join(root, "build", "synology", "ui", "config.tmpl"), struct{ Port int }{synologyPort})
}

// writeSPK writes the package into out (docs/synology-package-design.md
// §5.1). bins maps linuxArches to static turbine binaries.
func writeSPK(root, out, ver string, bins map[string]string) error {
	dsm, err := dsmVersion(ver)
	if err != nil {
		return err
	}
	syn := filepath.Join(root, "build", "synology")
	icons := filepath.Join(root, "build", "desktop", "turbine")

	var inner []tarFile
	for _, arch := range linuxArches {
		b, err := os.ReadFile(bins[arch])
		if err != nil {
			return err
		}
		inner = append(inner, tarFile{"bin/turbine-" + arch, 0o755, b})
	}
	uiConfig, err := synologyUIConfig(root)
	if err != nil {
		return err
	}
	inner = append(inner, tarFile{"ui/config", 0o644, uiConfig})
	for _, s := range synologyIconSizes {
		b, err := os.ReadFile(filepath.Join(icons, fmt.Sprintf("nas-%d.png", s)))
		if err != nil {
			return err
		}
		inner = append(inner, tarFile{fmt.Sprintf("ui/images/icon_%d.png", s), 0o644, b})
	}
	sc, err := os.ReadFile(filepath.Join(syn, "app", "turbine.sc"))
	if err != nil {
		return err
	}
	inner = append(inner, tarFile{"app/turbine.sc", 0o644, sc})

	var innerTar, tgz bytes.Buffer
	if err := writeTar(&innerTar, inner); err != nil {
		return err
	}
	gz := gzip.NewWriter(&tgz)
	if _, err := gz.Write(innerTar.Bytes()); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}

	info, err := renderTemplate(filepath.Join(syn, "INFO.tmpl"), struct{ Version string }{dsm})
	if err != nil {
		return err
	}
	outer := []tarFile{{"INFO", 0o644, info}, {"package.tgz", 0o644, tgz.Bytes()}}
	for name, size := range map[string]int{"PACKAGE_ICON.PNG": 64, "PACKAGE_ICON_256.PNG": 256} {
		b, err := os.ReadFile(filepath.Join(icons, fmt.Sprintf("nas-%d.png", size)))
		if err != nil {
			return err
		}
		outer = append(outer, tarFile{name, 0o644, b})
	}
	for dir, mode := range map[string]int64{"scripts": 0o755, "conf": 0o644, "WIZARD_UIFILES": 0o644} {
		entries, err := os.ReadDir(filepath.Join(syn, dir))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(syn, dir, e.Name()))
			if err != nil {
				return err
			}
			outer = append(outer, tarFile{dir + "/" + e.Name(), mode, b})
		}
	}
	var spk bytes.Buffer
	if err := writeTar(&spk, outer); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, spkName(ver)), spk.Bytes(), 0o644)
}

// buildSynology builds turbine for both Linux architectures, through the
// same routine as the Linux packages, and packs one noarch .spk.
func buildSynology(root, out, work, version string) error {
	ver := strings.TrimPrefix(version, "v")
	if _, err := dsmVersion(ver); err != nil {
		return err
	}
	fmt.Println("building", spkName(ver))
	bins := map[string]string{}
	for _, arch := range linuxArches {
		bin, err := linuxBinary(root, work, version, "turbine", arch)
		if err != nil {
			return err
		}
		bins[arch] = bin
	}
	return writeSPK(root, out, ver, bins)
}
