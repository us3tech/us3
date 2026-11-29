//go:build !linux

package main

import "github.com/us3tech/us3/internal/turbine/shelf"

// No FUSE here (docs/fuse-design.md §2.2): the settings page hides the
// mount folder.
var mountFunc func(dir string, sh *shelf.Shelf, stop <-chan struct{}) error
