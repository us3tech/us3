package main

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testScheme = "us3desktoptest"

// docs/desktop-design.md §3.2 and §6: a real bundle under LaunchServices,
// started by a link and handed a second one while it runs.
func TestLinksReachTheRunningBundle(t *testing.T) {
	if testing.Short() || os.Getenv("US3_LAUNCHSERVICES") != "1" {
		t.Skip("needs LaunchServices; set US3_LAUNCHSERVICES=1")
	}
	app, config, port := buildTestBundle(t)

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	t.Cleanup(func() {
		http.PostForm(base+"/settings/desktop", url.Values{"action": {"quit"}})
	})

	openURL(t, testScheme+":?t=Cold&h=us3SECRETcold")
	waitAlive(t, base)
	logPath := filepath.Join(config, "turbine.log")
	waitLog(t, logPath, "msg=launched")
	pid := pidOf(t, app)

	openURL(t, testScheme+":?t=Warm&h=us3SECRETwarm")
	waitLog(t, logPath, "msg=link_received", "msg=link_received")
	if again := pidOf(t, app); again != pid {
		t.Errorf("the second link started process %s next to %s", again, pid)
	}

	log, _ := os.ReadFile(logPath)
	if !strings.Contains(string(log), "default=false") {
		t.Errorf("a link start was taken for a plain start:\n%s", log)
	}
	if strings.Contains(string(log), "us3SECRET") {
		t.Errorf("the log carries a token:\n%s", log)
	}

	// The systray fix (third_party/systray/US3-PATCH.md): each Show
	// re-creates the NSStatusItem, and an unpatched systray frees it right
	// away, so the second Hide crashes the bundle. Toggle enough times to
	// catch a regression.
	for i, on := range []bool{true, false, true, false} {
		toggleTray(t, base, on)
		time.Sleep(time.Second)
		if again := pidOf(t, app); again != pid {
			t.Fatalf("toggle %d (tray=%v) started process %s next to %s", i, on, again, pid)
		}
		waitAlive(t, base)
	}
}

// docs/desktop-design.md §4.2: a start at login runs the bundle through
// open -a, so that LaunchServices knows the process as the app and a
// clicked link reaches it instead of starting a second one. The command is
// the LaunchAgent's own; --env and --stderr only go in before --args.
func TestAStartThroughOpenReceivesTheLinks(t *testing.T) {
	if testing.Short() || os.Getenv("US3_LAUNCHSERVICES") != "1" {
		t.Skip("needs LaunchServices; set US3_LAUNCHSERVICES=1")
	}
	app, config, port := buildTestBundle(t)
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	exe := filepath.Join(app, "Contents", "MacOS", "turbine")
	t.Cleanup(func() {
		http.PostForm(base+"/settings/desktop", url.Values{"action": {"quit"}})
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if exec.Command("pgrep", "-f", exe).Run() != nil {
				return
			}
		}
		exec.Command("pkill", "-f", exe).Run()
		t.Errorf("the bundle did not quit")
	})

	command := startCommand(exe, app)
	if want := []string{"/usr/bin/open", "-a", app, "--args", "-no-browser"}; strings.Join(command, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("start command %q, want %q", command, want)
	}
	stderr := filepath.Join(config, "stderr")
	args := append([]string{}, command[1:3]...)
	args = append(args, "--env", "US3_CONFIG_DIR="+config, "--stderr", stderr)
	args = append(args, command[3:]...)
	if out, err := exec.Command(command[0], args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %q: %v\n%s", command[0], args, err, out)
	}
	waitAlive(t, base)
	logPath := filepath.Join(config, "turbine.log")
	waitLog(t, logPath, "msg=launched")
	pid := pidOf(t, app)
	if ps, _ := exec.Command("ps", "-o", "args=", "-p", pid).Output(); !strings.Contains(string(ps), "-no-browser") {
		t.Errorf("the bundle runs as %q, without -no-browser", strings.TrimSpace(string(ps)))
	}

	openURL(t, testScheme+":?t=Login&h=us3SECRETlogin")
	waitLog(t, logPath, "msg=link_received")
	if again := pidOf(t, app); again != pid {
		t.Errorf("the link started process %s next to %s", again, pid)
	}

	log, _ := os.ReadFile(logPath)
	if !strings.Contains(string(log), "default=true") {
		t.Errorf("a start through open -a was not taken for a plain start:\n%s", log)
	}
	if strings.Contains(string(log), "us3SECRET") {
		t.Errorf("the log carries a token:\n%s", log)
	}
	if t.Failed() {
		errOut, _ := os.ReadFile(stderr)
		t.Logf("stderr of the bundle:\n%s", errOut)
	}
}

// buildTestBundle builds turbine into ~/Applications/US3DesktopTest.app
// under a scheme and ID of its own and registers it; the cleanup
// deregisters and deletes it again.
func buildTestBundle(t *testing.T) (app, config string, port int) {
	t.Helper()
	home, _ := os.UserHomeDir()
	app = filepath.Join(home, "Applications", "US3DesktopTest.app")
	config = t.TempDir()
	port = freePort(t)
	os.WriteFile(filepath.Join(config, "settings"), []byte(fmt.Sprintf("Port = %d\n", port)), 0o600)

	os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755)
	t.Cleanup(func() {
		lsregister("-u", app)
		os.RemoveAll(app)
	})
	build := exec.Command("go", "build", "-o", filepath.Join(app, "Contents", "MacOS", "turbine"), ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>us3.turbine.desktoptest</string>
<key>CFBundleName</key><string>US3DesktopTest</string>
<key>CFBundleExecutable</key><string>turbine</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
<key>LSEnvironment</key><dict><key>US3_CONFIG_DIR</key><string>%s</string></dict>
<key>CFBundleURLTypes</key><array><dict><key>CFBundleURLName</key><string>test</string>
<key>CFBundleURLSchemes</key><array><string>%s</string></array></dict></array>
</dict></plist>`, config, testScheme)), 0o644)
	lsregister("-f", app)
	return app, config, port
}

func toggleTray(t *testing.T, base string, on bool) {
	t.Helper()
	form := url.Values{"action": {"save"}}
	if on {
		form.Set("tray", "on")
	}
	resp, err := http.PostForm(base+"/settings/desktop", form)
	if err != nil {
		t.Fatalf("toggle tray to %v: %v", on, err)
	}
	resp.Body.Close()
}

func lsregister(args ...string) {
	exec.Command("/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister", args...).Run()
}

func openURL(t *testing.T, link string) {
	t.Helper()
	if out, err := exec.Command("/usr/bin/open", link).CombinedOutput(); err != nil {
		t.Fatalf("open: %v\n%s", err, out)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func waitAlive(t *testing.T, base string) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if resp, err := http.Get(base + "/_turbine"); err == nil {
			resp.Body.Close()
			return
		}
	}
	t.Fatal("the bundle never answered")
}

// waitLog waits until each of wants occurs as often as it is listed.
func waitLog(t *testing.T, path string, wants ...string) {
	t.Helper()
	count := map[string]int{}
	for _, w := range wants {
		count[w]++
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		log, _ := os.ReadFile(path)
		ok := true
		for w, n := range count {
			if strings.Count(string(log), w) < n {
				ok = false
			}
		}
		if ok {
			return
		}
	}
	log, _ := os.ReadFile(path)
	t.Fatalf("log never showed %v:\n%s", wants, log)
}

func pidOf(t *testing.T, app string) string {
	t.Helper()
	out, _ := exec.Command("pgrep", "-f", filepath.Join(app, "Contents", "MacOS", "turbine")).Output()
	pids := strings.Fields(string(out))
	if len(pids) != 1 {
		t.Fatalf("processes of the bundle: %v, want exactly one", pids)
	}
	return pids[0]
}
