package desktop

import (
	"os"
	"runtime"
)

// Session reports a start in a desktop session: no terminal, and outside
// macOS and Windows also a display. A service under systemd or DSM has no
// terminal either but no display, so it is not one; on Windows the same
// holds for a service or an SSH start in session 0 (docs/release-design.md
// §3.2). turbine deliberately does not use it
// (docs/pumpwerk-tray-design.md §2).
func Session() bool {
	return session(runtime.GOOS, os.Getenv, Detach(), interactiveSession())
}

func session(goos string, getenv func(string) string, detached bool, interactive bool) bool {
	if !detached {
		return false
	}
	switch goos {
	case "darwin":
		return true
	case "windows":
		return interactive
	}
	return getenv("DISPLAY") != "" || getenv("WAYLAND_DISPLAY") != ""
}
