package layering

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The whole module vets clean for every system it ships to, so a Unix-only
// call cannot sneak back into a Windows build (docs/release-design.md §8).
func TestTheModuleVetsForEverySystem(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-vets the whole module")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	root := moduleRoot(t)
	for _, target := range []string{"windows/amd64", "windows/arm64", "linux/amd64", "darwin/arm64", "darwin/amd64"} {
		goos, goarch, _ := strings.Cut(target, "/")
		cmd := exec.Command(goBin, "vet", "./...")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", target, err, out)
		}
	}
}
