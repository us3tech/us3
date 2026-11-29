//go:build !darwin && !linux && !windows

package desktop

// Detach: no desktop this build knows of; behave as from a terminal.
func Detach() bool { return false }
