package script

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPowerShellScriptsRunThroughPowerShell(t *testing.T) {
	got := argv("windows", `C:\Users\Max Muster\hooks\pre.ps1`)
	want := []string{"powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", `C:\Users\Max Muster\hooks\pre.ps1`}
	if !slices.Equal(got, want) {
		t.Fatalf("argv = %q, want %q", got, want)
	}
}

func TestOtherScriptsRunDirectly(t *testing.T) {
	for _, p := range []string{`C:\h\post hook.bat`, `C:\h\x.CMD`, `C:\h\x.exe`} {
		if got := argv("windows", p); !slices.Equal(got, []string{p}) {
			t.Errorf("%s: %q", p, got)
		}
	}
	// .ps1 means nothing outside Windows: run it as the file says.
	if got := argv("darwin", "/h/x.ps1"); !slices.Equal(got, []string{"/h/x.ps1"}) {
		t.Errorf("darwin: %q", got)
	}
}

func TestTheExtensionIsCaseInsensitive(t *testing.T) {
	got := argv("windows", `C:\h\X.PS1`)
	if len(got) == 0 || got[0] != "powershell" || got[len(got)-1] != `C:\h\X.PS1` {
		t.Errorf("argv = %q, want PowerShell running the file", got)
	}
}

// Windows scripts end their lines in CRLF; the log gets the line without it.
func TestCarriageReturnsDoNotReachTheLog(t *testing.T) {
	s := script(t, `printf 'one\r\ntwo\r\n'`+"\n")
	var logged bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logged, nil))
	if err := Run(context.Background(), s, Env{Event: "post"}, 10*time.Second, log); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"output=one\n", "output=two\n"} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("no %q in the log:\n%s", want, logged.String())
		}
	}
}

func TestWindowsHidesSecretsWhateverTheirCase(t *testing.T) {
	for _, name := range []string{"us3_access", "Nntp_Pass", "second_creds"} {
		if !hidden("windows", name, []string{"SECOND_CREDS"}) {
			t.Errorf("windows: %s reaches the script", name)
		}
	}
	if hidden("windows", "PATH", []string{"SECOND_CREDS"}) {
		t.Error("windows: PATH is hidden")
	}
	// Unix variables differ by case; us3_access is not US3_ACCESS there.
	if hidden("linux", "us3_access", nil) || !hidden("linux", "US3_ACCESS", nil) {
		t.Error("linux: the comparison is not exact")
	}
}
