package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// dmgName names a release DMG; ver is without the leading v.
func dmgName(tool, ver string) string {
	return fmt.Sprintf("%s-%s-macos-arm64.dmg", tool, ver)
}

// buildDMG packs app next to an Applications link into a compressed disk
// image at dst. ditto keeps the bundle's signature and modes intact.
func buildDMG(dst, tool, app string) error {
	stage, err := os.MkdirTemp("", "us3-dmg-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if out, err := exec.Command("ditto", app, filepath.Join(stage, tool+".app")).CombinedOutput(); err != nil {
		return fmt.Errorf("ditto %s: %w: %s", tool, err, strings.TrimSpace(string(out)))
	}
	if err := os.Symlink("/Applications", filepath.Join(stage, "Applications")); err != nil {
		return err
	}
	out, err := exec.Command("hdiutil", "create", "-volname", tool, "-srcfolder", stage,
		"-format", "UDZO", "-ov", dst).CombinedOutput()
	if err != nil {
		return fmt.Errorf("hdiutil create %s: %w: %s", tool, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// maybeBuildDMG builds the DMG where hdiutil exists; elsewhere it only says so.
func maybeBuildDMG(out, ver, tool, app string) error {
	if runtime.GOOS != "darwin" {
		fmt.Printf("note: no DMG for %s, hdiutil needs macOS\n", tool)
		return nil
	}
	return buildDMG(filepath.Join(out, dmgName(tool, ver)), tool, app)
}
