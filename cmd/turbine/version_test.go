package main

import (
	"os/exec"
	"testing"
)

func TestVersionSubcommandPrintsNameAndVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	bin := t.TempDir() + "/turbine"
	if out, err := exec.Command(goBin, "build", "-ldflags", "-X github.com/us3tech/us3/internal/shared/version.Version=v0.1.0", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	out, err := exec.Command(bin, "version").Output()
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if string(out) != "turbine 0.1.0\n" {
		t.Errorf("output %q, want %q", out, "turbine 0.1.0\n")
	}
}
