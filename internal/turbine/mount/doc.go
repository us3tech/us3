// Package mount serves the library as a read-only FUSE file system, so a
// media server can scan it as a folder (docs/fuse-design.md). Linux only:
// macFUSE needs a kernel extension and WinFsp needs cgo.
package mount
