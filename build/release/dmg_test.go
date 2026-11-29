package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDMGHoldsTheSignedApp(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("hdiutil exists on macOS only")
	}
	if testing.Short() {
		t.Skip("mounts a disk image; skipped under -short")
	}
	if _, err := exec.LookPath("hdiutil"); err != nil {
		t.Skip("hdiutil not installed")
	}
	work := t.TempDir()
	bin := filepath.Join(work, "turbine-bin")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	icns := filepath.Join(work, "app.icns")
	if err := os.WriteFile(icns, []byte("icns"), 0o644); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(work, "stage")
	if err := assembleBundle(stage, "turbine", "0.1.0-beta.1", bin, icns); err != nil {
		t.Fatal(err)
	}
	signAdHoc(filepath.Join(stage, "turbine.app"))

	dmg := filepath.Join(work, "turbine.dmg")
	if err := buildDMG(dmg, "turbine", filepath.Join(stage, "turbine.app")); err != nil {
		t.Fatal(err)
	}

	mnt := filepath.Join(work, "mnt")
	if err := os.Mkdir(mnt, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("hdiutil", "attach", "-readonly", "-nobrowse", "-mountpoint", mnt, dmg).CombinedOutput(); err != nil {
		t.Fatalf("hdiutil attach: %v: %s", err, out)
	}
	t.Cleanup(func() {
		if out, err := exec.Command("hdiutil", "detach", "-force", mnt).CombinedOutput(); err != nil {
			t.Errorf("hdiutil detach: %v: %s", err, out)
		}
	})

	plist, err := os.ReadFile(filepath.Join(mnt, "turbine.app", "Contents", "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(plist), "0.1.0-beta.1") {
		t.Error("Info.plist lacks the version")
	}
	if dest, err := os.Readlink(filepath.Join(mnt, "Applications")); err != nil || dest != "/Applications" {
		t.Errorf("Applications link = %q, %v", dest, err)
	}
	if _, err := os.Stat(filepath.Join(mnt, "README.txt")); err == nil {
		t.Error("README.txt inside the DMG")
	}
}
