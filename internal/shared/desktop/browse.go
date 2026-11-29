package desktop

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
)

// ErrNoBrowser: no desktop to open a browser on — DSM, a server, an SSH
// session. The caller prints the address instead.
var ErrNoBrowser = errors.New("no desktop to open a browser on")

// Browse opens url in the default browser. Every desktop has one command
// for it, so unlike the scheme handling it needs no System.
func Browse(url string) error { return browse(runtime.GOOS, os.Getenv, execStart, url) }

func browse(goos string, getenv func(string) string, start func(string, ...string) error, url string) error {
	switch goos {
	case "darwin":
		return start("/usr/bin/open", url)
	case "windows":
		// Not "cmd /c start": cmd reads & in a URL as a command separator.
		return start("rundll32", "url.dll,FileProtocolHandler", url)
	}
	if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
		return ErrNoBrowser
	}
	err := start("xdg-open", url)
	if errors.Is(err, exec.ErrNotFound) {
		return ErrNoBrowser
	}
	return err
}

// execStart leaves the window alone: what it starts is meant to be seen.
func execStart(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
