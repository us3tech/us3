package desktop

import "testing"

func TestBundled(t *testing.T) {
	for exe, want := range map[string]bool{
		"/Applications/turbine.app/Contents/MacOS/turbine":         true,
		"/Users/v/Applications/turbine.app/Contents/MacOS/turbine": true,
		"/usr/local/bin/turbine":                                   false,
		"/Users/v/turbine.app.backup/turbine":                      false,
	} {
		if got := Bundled(exe); got != want {
			t.Errorf("Bundled(%q) = %v", exe, got)
		}
	}
}

// docs/desktop-design.md §3.2: a bundled app with its loop waits for the
// delegate to say what kind of launch this was; everything else opens the
// browser at once, as before.
func TestBrowserAtStart(t *testing.T) {
	for _, c := range []struct {
		name                     string
		goos                     string
		bundled, loop, noBrowser bool
		want                     bool
	}{
		{"terminal", "darwin", false, false, false, true},
		{"bundle, double click", "darwin", true, true, false, false},
		{"bundle binary run from a terminal", "darwin", true, false, false, true},
		{"windows double click", "windows", false, true, false, true},
		{"-no-browser", "linux", false, true, true, false},
	} {
		if got := BrowserAtStart(c.goos, c.bundled, c.loop, c.noBrowser); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBundleOf(t *testing.T) {
	for exe, want := range map[string]string{
		"/Applications/pmpwrk.app/Contents/MacOS/pmpwrk": "/Applications/pmpwrk.app",
		"/usr/local/bin/pmpwrk":                          "",
	} {
		if got := BundleOf(exe); got != want {
			t.Errorf("BundleOf(%q) = %q, want %q", exe, got, want)
		}
	}
}
