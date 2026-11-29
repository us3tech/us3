//go:build linux

package main

import "github.com/us3tech/us3/internal/turbine/mount"

// mountFunc lets turbine serve mount the library (docs/web-design.md §2.1).
var mountFunc = mount.Serve
