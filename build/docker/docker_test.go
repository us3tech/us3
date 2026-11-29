package docker

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const version = "0.0.1-dockertest"

func needDocker(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("builds Docker images")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("docker daemon not running")
	}
}

func run(t *testing.T, dir string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return string(out)
}

// buildImage builds one image for the host architecture from a freshly
// built release tarball, as the workflow does for both architectures.
func buildImage(t *testing.T, tool string) string {
	t.Helper()
	dist := t.TempDir()
	run(t, "../..", "go", "run", "./build/release", "-version", version, "-out", dist, "-only", "linux")
	dockerfile, err := filepath.Abs(tool + ".Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	image := "us3-test-" + tool + ":" + version
	run(t, dist, "docker", "build", "--platform", "linux/"+runtime.GOARCH,
		"--build-arg", "VERSION="+version, "-f", dockerfile, "-t", image, ".")
	t.Cleanup(func() { exec.Command("docker", "rmi", "-f", image).Run() })
	return image
}

func TestImagesReportVersion(t *testing.T) {
	needDocker(t)
	for _, tool := range []string{"turbine", "pmpwrk"} {
		image := buildImage(t, tool)
		if out := run(t, "", "docker", "run", "--rm", image, "version"); !strings.Contains(out, version) {
			t.Errorf("%s version output %q lacks %q", tool, out, version)
		}
	}
}

func TestServeInContainerIsHeadless(t *testing.T) {
	needDocker(t)
	image := buildImage(t, "pmpwrk")
	cfg := t.TempDir()
	conf := "MainDir = /config/pmpwrk\nInDir = ${MainDir}/in\nDoneDir = ${MainDir}/done\n" +
		"StateDir = ${MainDir}/state\nApi.Bind = 0.0.0.0:8666\nApi.Token = test-token\n"
	if err := os.WriteFile(filepath.Join(cfg, "pmpwrk.conf"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	name := "us3-headless-test"
	exec.Command("docker", "rm", "-f", name).Run()
	run(t, "", "docker", "run", "-d", "--name", name, "-v", cfg+":/config", image)
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", name).Run() })
	time.Sleep(3 * time.Second)

	logs := run(t, "", "docker", "logs", name)
	if !strings.Contains(logs, "8666") {
		t.Errorf("serve did not report its address:\n%s", logs)
	}
	for _, word := range []string{"tray", "browser", "autostart", "login item"} {
		if strings.Contains(strings.ToLower(logs), word) {
			t.Errorf("log mentions %q in a headless container:\n%s", word, logs)
		}
	}
	noDesktopTraces(t, name)
	filepath.WalkDir(cfg, func(p string, d os.DirEntry, err error) error {
		if err == nil && (strings.Contains(p, "autostart") || strings.HasSuffix(p, ".desktop") || strings.HasSuffix(p, ".plist")) {
			t.Errorf("autostart file %s written in a container", p)
		}
		return nil
	})
}

// noDesktopTraces fails on files a desktop session would leave outside the
// volume: autostart entries, desktop files, anything under the home folder.
func noDesktopTraces(t *testing.T, container string) {
	t.Helper()
	for _, line := range strings.Split(run(t, "", "docker", "diff", container), "\n") {
		l := strings.ToLower(line)
		if strings.Contains(l, "autostart") || strings.Contains(l, "/root/") ||
			strings.Contains(l, "applications") || strings.Contains(l, ".desktop") {
			t.Errorf("container wrote %q", line)
		}
	}
}

func TestTurbineDefaultServesTheWebInterface(t *testing.T) {
	needDocker(t)
	image := buildImage(t, "turbine")
	name := "us3-turbine-default-test"
	exec.Command("docker", "rm", "-f", name).Run()
	run(t, "", "docker", "run", "-d", "--name", name, "-v", t.TempDir()+":/config", image)
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", name).Run() })
	time.Sleep(3 * time.Second)

	logs := run(t, "", "docker", "logs", name)
	if !strings.Contains(logs, "8765") {
		t.Errorf("default command did not start the web interface:\n%s", logs)
	}
	// turbine counts "no terminal" as desktop mode, so a tray warning in the
	// log is expected; what must not appear are files outside the volume.
	noDesktopTraces(t, name)
}
