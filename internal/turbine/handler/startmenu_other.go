//go:build !windows

package handler

// NativeStartMenu: only Windows has one to fill. macOS lists the app in
// /Applications already (docs/desktop-design.md §4 table), and on Linux
// the distro packages bring the launcher (docs/desktop-design.md §4.2).
func NativeStartMenu() (Switch, error) { return nil, ErrUnsupported }
