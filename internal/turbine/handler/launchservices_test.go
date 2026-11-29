//go:build darwin

package handler

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Registers a real applet under a scheme and bundle ID of its own — never
// nzblnk:, so the user's handler stays as it is. It changes the
// LaunchServices database for a moment, hence opt-in.
func TestLaunchServicesDeliversTheLink(t *testing.T) {
	if testing.Short() || os.Getenv("US3_LAUNCHSERVICES") == "" {
		t.Skip("set US3_LAUNCHSERVICES=1 to register a test applet with LaunchServices")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	m := mac{run: execRun, apps: filepath.Join(home, "Applications"), app: "US3Test.app", bundleID: "invalid.us3.test"}
	before, err := m.Current(Scheme)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		execRun(lsregister, "-u", m.dest())
		os.RemoveAll(m.dest())
		if after, _ := m.Current(Scheme); after != before {
			t.Errorf("%s: handler changed from %q to %q", Scheme, before, after)
		}
	})

	// Stands in for turbine: writes down what it was given.
	dir := t.TempDir()
	got := filepath.Join(dir, "argv")
	script := filepath.Join(dir, "fake-turbine")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + got + "'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := m.Claim("us3test", []string{script, "open"}); err != nil {
		t.Fatal(err)
	}
	if cur, _ := m.Current("us3test"); !m.Own(cur) {
		t.Fatalf("us3test opens with %q", cur)
	}

	// The form measured in the spike. Quotes in a link are not tried here:
	// open percent-encodes some characters on its own, and the applet's
	// quoting is covered by TestAppletSourceCompiles.
	link := "us3test:?t=Mountain+Hike+(2026)&h=us3TESTTOKEN"
	if out, err := exec.Command("/usr/bin/open", link).CombinedOutput(); err != nil {
		t.Fatalf("open: %v: %s", err, out)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		data, err := os.ReadFile(got)
		if err == nil {
			if want := "open\n" + link + "\n"; string(data) != want {
				t.Errorf("applet passed\n%q\nwant\n%q", data, want)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the applet never called the command")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// plutil -replace must insert what osacompile did not write.
func TestLaunchServicesBundleCarriesItsKeys(t *testing.T) {
	if testing.Short() || os.Getenv("US3_LAUNCHSERVICES") == "" {
		t.Skip("set US3_LAUNCHSERVICES=1")
	}
	home, _ := os.UserHomeDir()
	m := mac{run: execRun, apps: filepath.Join(home, "Applications"), app: "US3Test.app", bundleID: "invalid.us3.test"}
	t.Cleanup(func() {
		execRun(lsregister, "-u", m.dest())
		os.RemoveAll(m.dest())
	})
	if err := m.Claim("us3test", []string{"/usr/bin/true"}); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("/usr/bin/plutil", "-p", filepath.Join(m.dest(), "Contents", "Info.plist")).Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"LSUIElement" => true`, `"us3test"`, `"invalid.us3.test"`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("no %s in\n%s", want, out)
		}
	}
}

// Bundle mode (docs/desktop-design.md §4.1): the running bundle itself
// becomes the handler, and with no predecessor Release cannot hand the
// scheme anywhere. The bundle gets a scheme and ID of its own; apps points
// into a temp directory, so the old-applet cleanup never looks at the
// user's ~/Applications/turbine.app.
func TestLaunchServicesTakesTheBundleItself(t *testing.T) {
	if testing.Short() || os.Getenv("US3_LAUNCHSERVICES") == "" {
		t.Skip("set US3_LAUNCHSERVICES=1 to register a test bundle with LaunchServices")
	}
	const scheme, id = "us3bundletest", "invalid.us3.bundletest"
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(home, "Applications", "US3BundleTest.app")
	if _, err := os.Stat(bundle); err == nil {
		t.Fatalf("%s already exists; remove it first", bundle)
	}
	m := mac{run: execRun, apps: t.TempDir(), app: "turbine.app", bundleID: "invalid.us3.applettest", bundle: bundle, appID: id}
	before, err := m.Current(Scheme)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		execRun(lsregister, "-u", bundle)
		os.RemoveAll(bundle)
		if after, _ := m.Current(Scheme); after != before {
			t.Errorf("%s: handler changed from %q to %q", Scheme, before, after)
		}
	})

	if err := os.MkdirAll(filepath.Join(bundle, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "MacOS", "bundletest"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>` + id + `</string>
<key>CFBundleName</key><string>US3BundleTest</string>
<key>CFBundleExecutable</key><string>bundletest</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
<key>CFBundleURLTypes</key><array><dict><key>CFBundleURLName</key><string>test</string>
<key>CFBundleURLSchemes</key><array><string>` + scheme + `</string></array></dict></array>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := m.Claim(scheme, nil); err != nil {
		t.Fatal(err)
	}
	if cur, _ := m.Current(scheme); !strings.EqualFold(cur, id) {
		t.Fatalf("%s opens with %q, want %s", scheme, cur, id)
	}
	if _, err := os.Stat(m.dest()); err == nil {
		t.Errorf("bundle mode built an applet at %s", m.dest())
	}
	if err := m.Release(scheme, ""); !errors.Is(err, ErrNoPredecessor) {
		t.Errorf("Release with no predecessor: %v, want ErrNoPredecessor", err)
	}
	if cur, _ := m.Current(scheme); !strings.EqualFold(cur, id) {
		t.Errorf("after Release %s opens with %q, want it left at %s", scheme, cur, id)
	}
}
