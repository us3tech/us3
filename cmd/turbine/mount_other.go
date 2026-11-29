//go:build !linux

package main

import (
	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// macFUSE needs a kernel extension and WinFsp needs cgo
// (docs/fuse-design.md §2.2).
func cmdMount([]string) {
	cli.Die("%s", i18n.T("turbine mount needs FUSE, which only Linux offers here. Serve the library with turbine dav and mount it with rclone mount."))
}
