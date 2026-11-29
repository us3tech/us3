//go:build windows

package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// These run on Windows itself, against the real registry, under a name of
// their own — never the Run values turbine or pmpwrk. cmd/turbine's
// TestTheSystemSwitchesOnARealWindows copies them to a Windows host.
func realWindows(t *testing.T) {
	t.Helper()
	if testing.Short() || os.Getenv("US3_WINDOWS_REAL") != "1" {
		t.Skip("changes the registry; set US3_WINDOWS_REAL=1 on a Windows machine")
	}
}

func TestRealWindowsRunValueComesAndGoes(t *testing.T) {
	realWindows(t)
	const name = "turbine-us3test"
	s, err := Autostart(name, "us3."+name)
	if err != nil {
		t.Fatal(err)
	}
	if on, _ := s.On(); on {
		t.Fatalf("%s\\%s already exists; remove it first", runKeyPath, name)
	}
	prior, _ := Run("reg", "query", runKeyPath, "/v", "turbine")
	t.Cleanup(func() {
		s.Disable()
		if after, _ := Run("reg", "query", runKeyPath, "/v", "turbine"); string(after) != string(prior) {
			t.Errorf("the real Run value changed from %q to %q", prior, after)
		}
	})

	command := []string{`C:\Users\Jürgen Müller\us3 test\turbine.exe`, "serve", "-no-browser"}
	if err := s.Enable(command); err != nil {
		t.Fatal(err)
	}
	if on, err := s.On(); err != nil || !on {
		t.Fatalf("On after Enable: %v, %v", on, err)
	}
	// Read through the API, not reg query: reg.exe prints a piped value in
	// the OEM code page, which would garble the umlauts.
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := k.GetStringValue(name)
	k.Close()
	if err != nil {
		t.Fatal(err)
	}
	if want := runValue(command); got != want {
		t.Errorf("Run value %q, want %q", got, want)
	}

	if err := s.Disable(); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.On(); on {
		t.Error("On after Disable")
	}
	if err := s.Disable(); err != nil {
		t.Errorf("a second Disable: %v", err)
	}
}

// docs/release-design.md §3.5: Register writes the icon into the given
// directory and both values under HKCU, also for a path with a space.
func TestRealWindowsAUMIDRegisters(t *testing.T) {
	realWindows(t)
	id := AppID{ID: "us3.us3test", Name: "us3test", Icon: []byte("\x89PNG test")}
	const sub = `Software\Classes\AppUserModelId\us3.us3test`
	if k, err := registry.OpenKey(registry.CURRENT_USER, sub, registry.QUERY_VALUE); err == nil {
		k.Close()
		t.Fatalf("HKCU\\%s already exists; remove it first", sub)
	}
	t.Cleanup(func() { Run("reg", "delete", `HKCU\`+sub, "/f") })
	dir := filepath.Join(t.TempDir(), "Max Muster", "us3")

	if err := Register(id, dir); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "us3test-notify.png")); err != nil || string(got) != string(id.Icon) {
		t.Errorf("icon %q, %v", got, err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, sub, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	for name, want := range map[string]string{"DisplayName": "us3test", "IconUri": filepath.Join(dir, "us3test-notify.png")} {
		if got, _, err := k.GetStringValue(name); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
	out, _ := Run("reg", "query", `HKCU\`+sub)
	t.Logf("reg query:\n%s", out)
}
