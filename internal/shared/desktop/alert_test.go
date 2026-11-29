package desktop

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func only(names ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		if slices.Contains(names, name) {
			return "/usr/bin/" + name, nil
		}
		return "", exec.ErrNotFound
	}
}

// docs/desktop-design.md §3.4: zenity, else kdialog, else a notification.
func TestLinuxDialogFallsBackInOrder(t *testing.T) {
	for _, c := range []struct {
		have []string
		want string
	}{
		{[]string{"zenity", "kdialog", "notify-send"}, "zenity"},
		{[]string{"kdialog", "notify-send"}, "kdialog"},
		{[]string{"notify-send"}, "notify-send"},
		{nil, ""},
	} {
		got := linuxDialog(only(c.have...), "turbine", "text")
		if (len(got) == 0 && c.want != "") || (len(got) > 0 && got[0] != c.want) {
			t.Errorf("with %v: %v, want %s", c.have, got, c.want)
		}
	}
}

// Messages carry paths and server answers: never markup, never code.
func TestDialogTextIsNeverCode(t *testing.T) {
	msg := `-e <b>do shell script "x"</b>`
	z := linuxDialog(only("zenity"), "turbine", msg)
	if !slices.Contains(z, "--no-markup") || z[len(z)-1] != msg {
		t.Errorf("zenity: %q, want --no-markup and the text as its own argument", z)
	}
	n := linuxDialog(only("notify-send"), "turbine", msg)
	if i := slices.Index(n, "--"); i < 0 || n[len(n)-1] != msg {
		t.Errorf("notify-send: %q, want the text after --", n)
	}
	o := osascriptAlert("turbine", msg)
	for _, a := range o {
		if strings.Contains(a, "do shell script") && a != msg {
			t.Errorf("osascript: the text ended up in the script: %q", o)
		}
	}
	if o[len(o)-1] != msg {
		t.Errorf("osascript: %q, want the text as the last argument", o)
	}
}

func TestNoDialogIsAKnownError(t *testing.T) {
	if !errors.Is(runDialog(nil), ErrNoDialog) {
		t.Error("no command, yet not ErrNoDialog")
	}
}

func TestNotifyTextIsNeverCode(t *testing.T) {
	title, msg := `a" & end run`, `-e do shell script "x"`
	o := osascriptNotify(title, msg)
	n := len(o)
	if o[n-2] != title || o[n-1] != msg {
		t.Fatalf("osascript: %q, want title and text as the last two arguments", o)
	}
	for i := 1; i < n-2; i++ {
		if o[i-1] == "-e" && (strings.Contains(o[i], `a"`) || strings.Contains(o[i], "shell script")) {
			t.Errorf("osascript: the text ended up in the script: %q", o)
		}
	}
}
