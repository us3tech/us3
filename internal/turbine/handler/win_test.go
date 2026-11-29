package handler

import (
	"encoding/base64"
	"encoding/binary"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestRegDefaultIgnoresTheLocalisedName(t *testing.T) {
	for _, out := range []string{
		"\r\nHKEY_CLASSES_ROOT\\nzblnk\\shell\\open\\command\r\n    (Default)    REG_SZ    \"C:\\NZB Monkey\\nzbmonkey.exe\" \"%1\"\r\n\r\n",
		"\r\nHKEY_CLASSES_ROOT\\nzblnk\\shell\\open\\command\r\n    (Standard)    REG_EXPAND_SZ    \"C:\\NZB Monkey\\nzbmonkey.exe\" \"%1\"\r\n",
	} {
		if got := regDefault([]byte(out)); got != `"C:\NZB Monkey\nzbmonkey.exe" "%1"` {
			t.Errorf("got %q", got)
		}
	}
}

func TestWinCommandLineRoundTrips(t *testing.T) {
	args := []string{`C:\Program Files\turbine\turbine.exe`, "open", `a "quoted" word`, `trailing\`, `\\server\share\`, ""}
	if got := splitWinCommandLine(winCommandLine(args)); !slices.Equal(got, args) {
		t.Errorf("got %q, want %q", got, args)
	}
}

func TestWinClaimWritesTheUserClasses(t *testing.T) {
	f := &fakeRun{}
	w := win{run: f.run, start: f.start}
	if err := w.Claim("us3test", []string{`C:\t\turbine.exe`, "open"}); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if last[2] != `HKCU\Software\Classes\us3test\shell\open\command` {
		t.Errorf("key %q", last[2])
	}
	if cmd := last[slices.Index(last, "/d")+1]; cmd != `"C:\t\turbine.exe" "open" "%1"` {
		t.Errorf("command %q", cmd)
	}
	if !w.Own(`"c:\T\turbine.exe" "open" "%1"`) {
		t.Error("does not recognise itself")
	}
}

func TestWinReleaseDeletesAndRestoresThePredecessor(t *testing.T) {
	prev := `"C:\NZB Monkey\nzbmonkey.exe" "%1"`
	f := &fakeRun{reply: func(c []string) ([]byte, error) {
		if c[1] == "query" {
			return []byte("    (Default)    REG_SZ    somethingelse\r\n"), nil
		}
		return nil, nil
	}}
	w := win{run: f.run, start: f.start}
	if err := w.Release("us3test", prev); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[0]; !slices.Equal(got, []string{"reg", "delete", `HKCU\Software\Classes\us3test`, "/f"}) {
		t.Errorf("first call %q", got)
	}
	last := f.calls[len(f.calls)-1]
	if last[2] != `HKCU\Software\Classes\us3test\shell\open\command` {
		t.Errorf("key %q", last[2])
	}
	if cmd := last[slices.Index(last, "/d")+1]; cmd != prev {
		t.Errorf("command %q", cmd)
	}
}

func TestWinReleaseWithoutPredecessorOnlyDeletes(t *testing.T) {
	f := &fakeRun{}
	w := win{run: f.run, start: f.start}
	if err := w.Release("us3test", ""); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"reg", "delete", `HKCU\Software\Classes\us3test`, "/f"}}
	if !slices.EqualFunc(f.calls, want, slices.Equal) {
		t.Errorf("calls %q", f.calls)
	}
}

// The predecessor may live in HKLM, which HKCR shows again on its own once
// turbine's HKCU key is gone; writing it a second time would be harmless
// but pointless.
func TestWinReleaseSkipsRestoreWhenTheKeyAlreadyShowsThePredecessor(t *testing.T) {
	prev := `"C:\NZB Monkey\nzbmonkey.exe" "%1"`
	f := &fakeRun{reply: func(c []string) ([]byte, error) {
		if c[1] == "query" {
			return []byte("    (Default)    REG_SZ    " + prev + "\r\n"), nil
		}
		return nil, nil
	}}
	w := win{run: f.run, start: f.start}
	if err := w.Release("us3test", prev); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 {
		t.Errorf("calls %q, want delete and query only", f.calls)
	}
}

func TestWinForwardFillsInTheLink(t *testing.T) {
	link := "nzblnk:?t=A&h=abc&g=a.b"
	for prev, want := range map[string][]string{
		`"C:\NZB Monkey\nzbmonkey.exe" "%1"`: {`C:\NZB Monkey\nzbmonkey.exe`, link},
		`"C:\x.exe" --url=%1 --quiet`:        {`C:\x.exe`, "--url=" + link, "--quiet"},
		`C:\x.exe`:                           {`C:\x.exe`, link},
		`"C:\x.exe" %*`:                      {`C:\x.exe`, link},
	} {
		f := &fakeRun{}
		w := win{run: f.run, start: f.start}
		if err := w.Forward(prev, link); err != nil {
			t.Fatal(err)
		}
		if got := f.calls[0]; !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", prev, got, want)
		}
	}
}

func decodePS(t *testing.T, s string) string {
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	u := make([]uint16, len(raw)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	return string(utf16.Decode(u))
}

func TestWinNotifyCannotBreakOutOfTheString(t *testing.T) {
	f := &fakeRun{}
	w := win{run: f.run}
	w.Notify("turbine", "x'; Remove-Item C:\\ -Recurse; 'y \u2018z\u2019")
	call := f.calls[0]
	script := decodePS(t, call[len(call)-1])
	if !strings.Contains(script, `'x''; Remove-Item C:\ -Recurse; ''y `+"\u2018\u2018z\u2019\u2019'") {
		t.Errorf("script:\n%s", script)
	}
}

// turbine is recognised by its executable and verb, not by its path: after
// the binary moved, the old registration is still turbine's own.
func TestWinOwnRecognisesTurbineFromAnotherPath(t *testing.T) {
	w := win{}
	for name, want := range map[string]bool{
		`"C:\old\turbine.exe" "open" "%1"`:    true,
		`"D:\new\TURBINE.EXE" "open" "%1"`:    true,
		`C:/old/turbine.exe open %1`:          true,
		`"C:\NZB Monkey\nzbmonkey.exe" "%1"`:  false,
		`"C:\turbine.exe\nzbmonkey.exe" "%1"`: false,
		`"C:\x\turbine.exe" "%1"`:             false,
		`"C:\x\not-turbine.exe" "open" "%1"`:  false,
		``:                                    false,
	} {
		if got := w.Own(name); got != want {
			t.Errorf("Own(%s) = %v, want %v", name, got, want)
		}
	}
}

// A re-register after the binary moved must keep the real predecessor, not
// replace it with the old turbine — that would forward turbine to itself.
func TestWinRegisterFromAnotherPathKeepsThePredecessor(t *testing.T) {
	prev := filepath.Join(t.TempDir(), "previous-handler")
	if err := SavePrevious(prev, `"C:\NZB Monkey\nzbmonkey.exe" "%1"`); err != nil {
		t.Fatal(err)
	}
	current := `"C:\old\turbine.exe" "open" "%1"`
	f := &fakeRun{}
	f.reply = func(c []string) ([]byte, error) {
		switch c[1] {
		case "query":
			return []byte("    (Default)    REG_SZ    " + current + "\r\n"), nil
		case "add":
			if i := slices.Index(c, "/d"); i > 0 && strings.HasSuffix(c[2], `\command`) {
				current = c[i+1]
			}
		}
		return nil, nil
	}
	w := win{run: f.run, start: f.start}
	got, err := Register(w, "us3test", []string{`D:\new\turbine.exe`, "open"}, prev, "en")
	if err != nil {
		t.Fatal(err)
	}
	if got != `"C:\NZB Monkey\nzbmonkey.exe" "%1"` {
		t.Errorf("previous %q", got)
	}
}

// docs/release-design.md §3.5: turbine's toasts carry its own name and
// icon, not PowerShell's.
func TestWinNotifyGoesOutUnderTurbinesAppID(t *testing.T) {
	f := &fakeRun{}
	w := win{run: f.run}
	w.Notify("turbine", "x")
	call := f.calls[0]
	script := decodePS(t, call[len(call)-1])
	if !strings.Contains(script, "CreateToastNotifier('us3.turbine')") || strings.Contains(script, "powershell.exe") {
		t.Errorf("script:\n%s", script)
	}
}
