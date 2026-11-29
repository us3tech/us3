package desktop

import (
	"errors"
	"os/exec"
	"reflect"
	"testing"
)

func TestBrowseCommandPerSystem(t *testing.T) {
	const url = "http://127.0.0.1:8765/"
	display := func(k string) string {
		if k == "DISPLAY" {
			return ":0"
		}
		return ""
	}
	for _, tc := range []struct {
		goos string
		want []string
	}{
		{"darwin", []string{"/usr/bin/open", url}},
		{"windows", []string{"rundll32", "url.dll,FileProtocolHandler", url}},
		{"linux", []string{"xdg-open", url}},
		{"freebsd", []string{"xdg-open", url}},
	} {
		var got []string
		start := func(name string, args ...string) error {
			got = append([]string{name}, args...)
			return nil
		}
		if err := browse(tc.goos, display, start, url); err != nil {
			t.Errorf("%s: %v", tc.goos, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: ran %q, want %q", tc.goos, got, tc.want)
		}
	}
}

// DSM, a server, an SSH session: no desktop, nothing is started, and the
// caller prints the address instead.
func TestBrowseWithoutADesktopIsErrNoBrowser(t *testing.T) {
	started := false
	start := func(string, ...string) error { started = true; return nil }
	err := browse("linux", func(string) string { return "" }, start, "http://x/")
	if !errors.Is(err, ErrNoBrowser) || started {
		t.Errorf("err = %v, started = %v; want ErrNoBrowser and nothing started", err, started)
	}
	err = browse("linux", func(string) string { return "wayland-0" },
		func(string, ...string) error { return exec.ErrNotFound }, "http://x/")
	if !errors.Is(err, ErrNoBrowser) {
		t.Errorf("without xdg-open: %v, want ErrNoBrowser", err)
	}
}
