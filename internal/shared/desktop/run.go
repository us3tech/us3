package desktop

import (
	"bytes"
	"fmt"
	"os/exec"
)

// runner is Run's shape; tests replace it to see the command lines without
// running them.
type runner func(name string, args ...string) ([]byte, error)

// Run runs a program to its end without a window of its own and returns
// what it printed.
func Run(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	noConsole(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s: %w: %s", name, err, bytes.TrimSpace(out))
	}
	return out, nil
}
