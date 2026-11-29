package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLaunchAgentPlist(t *testing.T) {
	plist := launchAgent("us3.turbine", []string{"/usr/bin/open", "-a", "/Applications/turbine 2.app", "--args", "-no-browser"})
	for _, want := range []string{
		"<key>Label</key>\n\t<string>us3.turbine</string>",
		"<key>RunAtLoad</key>\n\t<true/>",
		"<key>ProcessType</key>\n\t<string>Interactive</string>",
		"<string>/usr/bin/open</string>",
		"<string>-a</string>",
		"<string>/Applications/turbine 2.app</string>",
		"<string>--args</string>",
		"<string>-no-browser</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("no %q in\n%s", want, plist)
		}
	}
	if escaped := launchAgent("us3.turbine", []string{"a & b", "<c>"}); !strings.Contains(escaped, "<string>a &amp; b</string>") ||
		!strings.Contains(escaped, "<string>&lt;c&gt;</string>") {
		t.Errorf("not XML-escaped:\n%s", escaped)
	}
}

func TestTheLabelNamesThePlist(t *testing.T) {
	plist := launchAgent("us3.pmpwrk", []string{"/usr/bin/open", "-a", "/Applications/pmpwrk.app", "--args", "-no-browser"})
	if !strings.Contains(plist, "<key>Label</key>\n\t<string>us3.pmpwrk</string>") {
		t.Errorf("no us3.pmpwrk label in\n%s", plist)
	}
	if strings.Contains(plist, "turbine") {
		t.Errorf("turbine in pmpwrk's plist:\n%s", plist)
	}
	if p := launchAgentPath("/Users/x", "us3.pmpwrk"); p != filepath.Join("/Users/x", "Library", "LaunchAgents", "us3.pmpwrk.plist") {
		t.Errorf("plist path %q", p)
	}
}

// The bytes turbine wrote before its switches moved here
// (testdata/*.golden, taken from internal/turbine/handler before the move).
func TestTurbinesEntriesAreUnchanged(t *testing.T) {
	for _, tc := range []struct {
		golden, got string
	}{
		{"turbine-plist.golden", launchAgent("us3.turbine", []string{"/usr/bin/open", "-a", "/A/turbine.app", "--args", "-no-browser"})},
		{"turbine-run.golden", runValue([]string{`C:\Users\Jürgen Müller\turbine.exe`, "serve", "-no-browser"})},
		{"turbine-autostart.golden", autostartEntry("turbine", []string{"/home/jürgen müller/turbine", "serve", "-no-browser"})},
	} {
		want, err := os.ReadFile(filepath.Join("testdata", tc.golden))
		if err != nil {
			t.Fatal(err)
		}
		if tc.got != string(want) {
			t.Errorf("%s: got\n%q\nwant\n%q", tc.golden, tc.got, want)
		}
	}
}

// WinCommandLine quotes every argument, not only the ones with spaces —
// the same rule reg.exe and CreateProcess both accept.
func TestRunValue(t *testing.T) {
	cmd := []string{`C:\Users\Jürgen Müller\turbine.exe`, "serve", "-no-browser"}
	want := `"C:\Users\Jürgen Müller\turbine.exe" "serve" "-no-browser"`
	if got := runValue(cmd); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAutostartDesktopEntry(t *testing.T) {
	command := []string{"/opt/turbine", "serve", "-no-browser"}
	entry := autostartEntry("turbine", command)
	for _, want := range []string{
		"Type=Application\n",
		"Name=turbine\n",
		"Exec=" + EntryExec(command) + "\n",
		"X-GNOME-Autostart-enabled=true\n",
	} {
		if !strings.Contains(entry, want) {
			t.Errorf("no %q in\n%s", want, entry)
		}
	}
	if strings.Contains(entry, "MimeType") {
		t.Errorf("unexpected MimeType in\n%s", entry)
	}
	if entry := autostartEntry("pmpwrk", command); !strings.Contains(entry, "Name=pmpwrk\n") {
		t.Errorf("no Name=pmpwrk in\n%s", entry)
	}
}

// A path with a space and an umlaut, one case per builder.
func TestEntriesQuotePathsWithSpaces(t *testing.T) {
	winExe := `C:\Users\Jürgen Müller\turbine.exe`
	macExe := "/Applications/turbine 2.app/Contents/MacOS/turbine"
	linuxExe := "/home/jürgen müller/turbine"

	if got, want := runValue([]string{winExe, "serve"}), `"`+winExe+`" "serve"`; got != want {
		t.Errorf("runValue: got %q, want %q", got, want)
	}
	if plist := launchAgent("us3.turbine", []string{macExe}); !strings.Contains(plist, "<string>"+macExe+"</string>") {
		t.Errorf("launchAgent: no argument for %q in\n%s", macExe, plist)
	}
	if entry := autostartEntry("turbine", []string{linuxExe}); !strings.Contains(entry, "Exec="+EntryExec([]string{linuxExe})+"\n") {
		t.Errorf("autostartEntry: got\n%s", entry)
	}
	if exec := EntryExec([]string{linuxExe}); !strings.Contains(exec, `"`+linuxExe+`"`) {
		t.Errorf("EntryExec did not quote the space: %s", exec)
	}
}

func TestLaunchAgentSwitchEnableOnDisable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "LaunchAgents", "us3.turbine.plist")
	s := launchAgentSwitch{path: path, label: "us3.turbine"}

	if on, err := s.On(); err != nil || on {
		t.Fatalf("On() = %v, %v before Enable", on, err)
	}
	command := []string{"/usr/bin/open", "-a", "/Applications/turbine.app", "--args", "-no-browser"}
	if err := s.Enable(command); err != nil {
		t.Fatal(err)
	}
	if on, err := s.On(); err != nil || !on {
		t.Fatalf("On() = %v, %v after Enable", on, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "us3.turbine") {
		t.Errorf("plist missing the label:\n%s", data)
	}
	if err := s.Disable(); err != nil {
		t.Fatal(err)
	}
	if on, err := s.On(); err != nil || on {
		t.Fatalf("On() = %v, %v after Disable", on, err)
	}
	if err := s.Disable(); err != nil {
		t.Errorf("Disable on a missing file: %v", err)
	}
}

func TestXDGAutostartSwitchEnableOnDisable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "autostart", "turbine.desktop")
	s := xdgAutostartSwitch{path: path, name: "turbine"}

	if on, err := s.On(); err != nil || on {
		t.Fatalf("On() = %v, %v before Enable", on, err)
	}
	command := []string{"/opt/turbine", "serve", "-no-browser"}
	if err := s.Enable(command); err != nil {
		t.Fatal(err)
	}
	if on, err := s.On(); err != nil || !on {
		t.Fatalf("On() = %v, %v after Enable", on, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Name=turbine\n") {
		t.Errorf("entry missing Name:\n%s", data)
	}
	if err := s.Disable(); err != nil {
		t.Fatal(err)
	}
	if on, err := s.On(); err != nil || on {
		t.Fatalf("On() = %v, %v after Disable", on, err)
	}
	if err := s.Disable(); err != nil {
		t.Errorf("Disable on a missing file: %v", err)
	}
}

func TestXDGAutostartPath(t *testing.T) {
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }
	if p := xdgAutostartPath(env(nil), "/home/x", "pmpwrk"); p != filepath.Join("/home/x", ".config", "autostart", "pmpwrk.desktop") {
		t.Errorf("without XDG_CONFIG_HOME: %q", p)
	}
	if p := xdgAutostartPath(env(map[string]string{"XDG_CONFIG_HOME": "/c"}), "/home/x", "turbine"); p != filepath.Join("/c", "autostart", "turbine.desktop") {
		t.Errorf("with XDG_CONFIG_HOME: %q", p)
	}
}

// fakeRun records command lines; reply, when set, answers them.
type fakeRun struct {
	calls [][]string
	reply func([]string) ([]byte, error)
}

func (f *fakeRun) run(name string, args ...string) ([]byte, error) {
	c := append([]string{name}, args...)
	f.calls = append(f.calls, c)
	if f.reply != nil {
		return f.reply(c)
	}
	return nil, nil
}

func TestRunKeySwitchEnableWritesTheCommandLine(t *testing.T) {
	f := &fakeRun{}
	s := runKeySwitch{run: f.run, name: "turbine"}
	cmd := []string{`C:\Program Files\turbine\turbine.exe`, "serve", "-no-browser"}
	if err := s.Enable(cmd); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if !slices.Equal(last[:5], []string{"reg", "add", runKeyPath, "/v", "turbine"}) {
		t.Errorf("call %q", last)
	}
	if d := last[slices.Index(last, "/d")+1]; d != runValue(cmd) {
		t.Errorf("command line %q, want %q", d, runValue(cmd))
	}
}

func TestRunKeySwitchOn(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{nil, true},
		{errors.New("exit status 1"), false},
	} {
		f := &fakeRun{reply: func(c []string) ([]byte, error) { return nil, tc.err }}
		s := runKeySwitch{run: f.run, name: "turbine"}
		if on, err := s.On(); err != nil || on != tc.want {
			t.Errorf("err=%v: On() = %v, %v, want %v, <nil>", tc.err, on, err, tc.want)
		}
	}
}

func TestRunKeySwitchDisableIgnoresAMissingValue(t *testing.T) {
	f := &fakeRun{reply: func(c []string) ([]byte, error) { return nil, errors.New("exit status 1") }}
	s := runKeySwitch{run: f.run, name: "turbine"}
	if err := s.Disable(); err != nil {
		t.Errorf("Disable on a missing value: %v", err)
	}
}

func TestRunKeySwitchDisableReportsARealFailure(t *testing.T) {
	f := &fakeRun{reply: func(c []string) ([]byte, error) {
		if c[1] == "delete" {
			return nil, errors.New("access denied")
		}
		return nil, nil // query still succeeds: the value is still there
	}}
	s := runKeySwitch{run: f.run, name: "turbine"}
	if err := s.Disable(); err == nil {
		t.Error("want an error when the value is still there")
	}
}

func TestStartCommand(t *testing.T) {
	if got, want := StartCommand("/opt/turbine", "/Applications/turbine.app"),
		[]string{"/usr/bin/open", "-a", "/Applications/turbine.app", "--args", "-no-browser"}; !slices.Equal(got, want) {
		t.Errorf("bundled: %q, want %q", got, want)
	}
	if got, want := StartCommand("/opt/pmpwrk", ""), []string{"/opt/pmpwrk", "serve", "-no-browser"}; !slices.Equal(got, want) {
		t.Errorf("unbundled: %q, want %q", got, want)
	}
}

func TestADesktopSessionNeedsADisplay(t *testing.T) {
	env := func(kv ...string) func(string) string {
		return func(k string) string {
			for i := 0; i+1 < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1]
				}
			}
			return ""
		}
	}
	if graphical(env()) {
		t.Error("a login without DISPLAY, WAYLAND_DISPLAY or XDG_CURRENT_DESKTOP counts as a desktop")
	}
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XDG_CURRENT_DESKTOP"} {
		if !graphical(env(k, "x")) {
			t.Errorf("%s set does not count as a desktop", k)
		}
	}
}
