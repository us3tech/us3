package main

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// manifestFile is one download in release.json (docs/release-design.md §6).
type manifestFile struct {
	Product  string `json:"product"`
	Platform string `json:"platform"`
	Arch     string `json:"arch"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	// MD5 is what DSM's package source checks a download against
	// (docs/synology-package-design.md §7.1, 2).
	MD5 string `json:"md5"`
	// DSMVersion is set on the Synology package only: the package source
	// shows it, and the site would otherwise have to map it itself.
	DSMVersion string `json:"dsm_version,omitempty"`
}

// manifest is release.json, which the website reads.
type manifest struct {
	Version string         `json:"version"`
	Date    string         `json:"date"`
	Files   []manifestFile `json:"files"`
}

// The version group is greedy and may contain dashes, so pre-releases such as
// 0.1.0-beta.1 are matched as a whole. A checksum file such as
// turbine-0.1.0-linux-amd64.tar.gz.sha256 does not match because of the $ anchor.
var nameRE = regexp.MustCompile(`^([a-z]+)-(.+)-(windows|macos|linux|synology)-(amd64|arm64|x64|armv8|x86_64|noarch)\.(zip|msi|dmg|spk|deb|rpm|tar\.gz)$`)

// classify reads product, platform, architecture and kind from a release
// file name. Architectures are normalised to amd64 and arm64; the Synology
// package carries both and stays noarch.
func classify(name string) (product, platform, arch, kind string, ok bool) {
	m := nameRE.FindStringSubmatch(name)
	if m == nil {
		return "", "", "", "", false
	}
	arch = m[4]
	switch arch {
	case "x64", "x86_64":
		arch = "amd64"
	case "armv8":
		arch = "arm64"
	}
	return m[1], m[3], arch, m[5], true
}

// writeManifest writes dir/release.json for every recognised file in dir,
// sorted by name so that the output is reproducible.
func writeManifest(dir, ver, date string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	m := manifest{Version: ver, Date: date, Files: []manifestFile{}}
	for _, e := range entries {
		product, platform, arch, kind, ok := classify(e.Name())
		if !ok || e.IsDir() {
			continue
		}
		size, sum, md5sum, err := hashFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		f := manifestFile{product, platform, arch, kind, e.Name(), size, sum, md5sum, ""}
		if kind == "spk" {
			if f.DSMVersion, err = dsmVersion(ver); err != nil {
				return err
			}
		}
		m.Files = append(m.Files, f)
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Name < m.Files[j].Name })
	if len(m.Files) == 0 {
		return fmt.Errorf("no release files recognised in %s", dir)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "release.json"), append(data, '\n'), 0o644)
}

func hashFile(path string) (size int64, sha, md string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", "", err
	}
	defer f.Close()
	h, m := sha256.New(), md5.New()
	n, err := io.Copy(io.MultiWriter(h, m), f)
	return n, hex.EncodeToString(h.Sum(nil)), hex.EncodeToString(m.Sum(nil)), err
}
