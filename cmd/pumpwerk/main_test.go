package main

import (
	"slices"
	"testing"
)

func TestRouteSendsArgumentsToTheirCommand(t *testing.T) {
	for _, c := range []struct {
		args    []string
		session bool
		cmd     string
		cmdArgs []string
	}{
		{nil, true, "serve", nil},
		{nil, false, "usage", nil},
		{[]string{"-no-browser"}, true, "serve", []string{"-no-browser"}},
		{[]string{"-no-browser"}, false, "-no-browser", nil},
		{[]string{"serve", "-no-browser"}, true, "serve", []string{"-no-browser"}},
		{[]string{"serve", "-no-browser"}, false, "serve", []string{"-no-browser"}},
		{[]string{"upload", "a.mkv"}, true, "upload", []string{"a.mkv"}},
		{[]string{"version"}, false, "version", []string{}},
	} {
		cmd, args := route(c.args, c.session)
		if cmd != c.cmd || !slices.Equal(args, c.cmdArgs) {
			t.Errorf("route(%q, %v) = %q %q, want %q %q", c.args, c.session, cmd, args, c.cmd, c.cmdArgs)
		}
	}
}
