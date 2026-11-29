//go:build unix

package script

import (
	"os/exec"
	"syscall"
)

// start runs cmd in its own process group, and the cancel kills the whole
// group. Killing only the shell leaves its children (`sleep`, `ffmpeg`, a
// copy) running, and they keep the output pipe open — Wait would then wait
// for them no matter what the timeout says.
func start(cmd *exec.Cmd) (cleanup func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() {}, nil
}
