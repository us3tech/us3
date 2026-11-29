// Package version holds the build's version. The Makefile sets Version from
// `git describe` with -ldflags -X; a plain `go build` leaves it at "dev"
// (docs/release-design.md §6).
package version

import "strings"

var Version = "dev"

// String is Version without a leading "v", so a tag v0.1.0 reads 0.1.0.
func String() string { return strings.TrimPrefix(Version, "v") }
