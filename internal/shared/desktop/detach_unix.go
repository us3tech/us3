//go:build darwin || linux

package desktop

import (
	"os"

	"golang.org/x/sys/unix"
)

// Detach reports a start without a terminal. It changes nothing on Unix;
// the name is for Windows, where it may give up a console.
func Detach() bool { return !terminal(os.Stdin.Fd()) }

// terminal asks the terminal driver: /dev/null is a character device too,
// but has no termios (see TestDevNullIsNoTerminal).
func terminal(fd uintptr) bool {
	_, err := unix.IoctlGetTermios(int(fd), ioctlReadTermios)
	return err == nil
}
