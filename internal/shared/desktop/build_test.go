package desktop

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The package splits by build tags per system (darwin, windows, linux,
// and the rest); a tag that stops matching leaves a system without Detach,
// Alert, NewTray or onMainThread, or with two of them.
func TestTheDesktopPackageBuildsForEverySystem(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compiles")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	for _, target := range []string{"darwin/arm64", "darwin/amd64", "linux/amd64", "linux/arm64", "windows/amd64", "windows/arm64", "freebsd/amd64"} {
		goos, goarch, _ := strings.Cut(target, "/")
		cmd := exec.Command(goBin, "vet", ".")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", target, err, out)
		}
	}
}
