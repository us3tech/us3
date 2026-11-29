package desktop

import "testing"

func TestSessionNeedsADisplayOnLinux(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for _, tc := range []struct {
		goos     string
		env      map[string]string
		detached bool
		want     bool
	}{
		{"darwin", nil, true, true},
		{"darwin", nil, false, false},
		{"linux", nil, true, false}, // systemd, DSM
		{"linux", map[string]string{"DISPLAY": ":0"}, true, true},
		{"linux", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, true, true},
		{"linux", map[string]string{"DISPLAY": ":0"}, false, false}, // a terminal
		{"freebsd", map[string]string{"DISPLAY": ":0"}, true, true},
	} {
		if got := session(tc.goos, env(tc.env), tc.detached, true); got != tc.want {
			t.Errorf("%s %v detached=%v: %v, want %v", tc.goos, tc.env, tc.detached, got, tc.want)
		}
	}
}

func TestWindowsDesktopNeedsNoConsoleAndNotSessionZero(t *testing.T) {
	none := func(string) string { return "" }
	cases := []struct{ detached, interactive, want bool }{
		{true, true, true},   // Explorer, start at login
		{true, false, false}, // a service, or a start over SSH
		{false, true, false}, // a terminal
	}
	for _, c := range cases {
		if got := session("windows", none, c.detached, c.interactive); got != c.want {
			t.Errorf("detached=%v interactive=%v: %v", c.detached, c.interactive, got)
		}
	}
}
