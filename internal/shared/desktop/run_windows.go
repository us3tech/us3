package desktop

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// noConsole: under the detached manifest a tool runs without a console —
// turbine open, a desktop start — so a console program it runs, reg or
// powershell, would get a window of its own (docs/desktop-design.md §3.2).
func noConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}
