//go:build !darwin && !windows

package desktop

import "os/exec"

func Alert(title, msg string) error { return runDialog(linuxDialog(exec.LookPath, title, msg)) }
