package desktop

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAUMIDEntriesAreUserScoped(t *testing.T) {
	icon := `C:\Users\Max Muster\AppData\Roaming\us3\pmpwrk-notify.png`
	cmds := aumidCommands(AppID{ID: "us3.pmpwrk", Name: "pmpwrk"}, icon)
	if len(cmds) == 0 {
		t.Fatal("no commands")
	}
	values := map[string]string{}
	for _, c := range cmds {
		if len(c) < 3 || c[0] != "reg" || c[1] != "add" {
			t.Fatalf("not a reg add: %q", c)
		}
		if !strings.HasPrefix(c[2], `HKCU\Software\Classes\AppUserModelId\us3.pmpwrk`) {
			t.Errorf("key %q outside HKCU\\Software\\Classes\\AppUserModelId\\us3.pmpwrk", c[2])
		}
		v, d := slices.Index(c, "/v"), slices.Index(c, "/d")
		if v < 0 || d < 0 || d+1 >= len(c) {
			t.Fatalf("no /v or /d in %q", c)
		}
		values[c[v+1]] = c[d+1]
	}
	if got := values["DisplayName"]; got != "pmpwrk" {
		t.Errorf("DisplayName %q, want pmpwrk", got)
	}
	if got := values["IconUri"]; got != icon {
		t.Errorf("IconUri %q, want %q as one argument", got, icon)
	}
}

func TestNoHKLM(t *testing.T) {
	for _, id := range []AppID{{ID: "us3.pmpwrk", Name: "pmpwrk"}, {ID: "us3.turbine", Name: "turbine"}} {
		for _, c := range aumidCommands(id, `C:\x\`+id.Name+"-notify.png") {
			for _, a := range c {
				if strings.Contains(strings.ToUpper(a), "HKLM") || strings.Contains(strings.ToUpper(a), "HKEY_LOCAL_MACHINE") {
					t.Errorf("machine-wide argument %q in %q", a, c)
				}
			}
		}
	}
}

func TestTheNotifyIconLivesInTheConfigDirectory(t *testing.T) {
	dir := filepath.Join("C:", "conf dir", "us3")
	if got, want := NotifyIconPath(AppID{ID: "us3.turbine", Name: "turbine"}, dir), filepath.Join(dir, "turbine-notify.png"); got != want {
		t.Errorf("icon path %q, want %q", got, want)
	}
}

func TestTheToastGoesOutUnderTheGivenAppID(t *testing.T) {
	script := ToastScript("us3.pmpwrk", "pmpwrk", "it's done")
	if !strings.Contains(script, "CreateToastNotifier('us3.pmpwrk')") {
		t.Errorf("not under us3.pmpwrk:\n%s", script)
	}
	if !strings.Contains(script, "'it''s done'") {
		t.Errorf("message not quoted:\n%s", script)
	}
	if strings.Contains(script, "powershell.exe") {
		t.Errorf("still PowerShell's own AppUserModelID:\n%s", script)
	}
}

func TestPSQuoteDoublesEveryQuote(t *testing.T) {
	if got, want := PSQuote("x'; Remove-Item; 'y ‘z’"), `'x''; Remove-Item; ''y `+"‘‘z’’'"; got != want {
		t.Errorf("PSQuote %q, want %q", got, want)
	}
}

// docs/release-design.md §3.5: on Windows the tray's balloon carries the
// process' AppUserModelID; a hidden icon cannot show one, so a registered
// tool falls back to a toast under its ID.
func TestWindowsNotificationPath(t *testing.T) {
	for _, c := range []struct {
		goos    string
		visible bool
		appID   string
		native  bool
		want    notifyPath
	}{
		{"darwin", true, "", true, viaNative},
		{"darwin", true, "", false, viaOsascript},
		{"darwin", false, "us3.pmpwrk", false, viaOsascript},
		{"darwin", true, "us3.pmpwrk", false, viaOsascript},
		{"darwin", false, "", false, viaOsascript},
		{"linux", true, "", false, viaSystray},
		{"linux", false, "us3.pmpwrk", false, viaSystray},
		{"windows", true, "us3.pmpwrk", true, viaSystray},
		{"windows", true, "us3.pmpwrk", false, viaSystray},
		{"windows", true, "", false, viaSystray},
		{"windows", false, "us3.pmpwrk", false, viaToast},
		{"windows", false, "", false, viaSystray},
	} {
		if got := pathFor(c.goos, c.visible, c.appID, c.native); got != c.want {
			t.Errorf("%s visible=%v appID=%q native=%v: %v, want %v", c.goos, c.visible, c.appID, c.native, got, c.want)
		}
	}
}
