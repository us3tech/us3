package cli

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// docs/desktop-design.md §3.4: a start without a terminal shows Die's
// message in a dialog as well.
func TestDieShowsItsMessageThroughAlert(t *testing.T) {
	if os.Getenv("US3_DIE_CHILD") == "1" {
		Alert = func(msg string) { os.Stdout.WriteString("alert:" + msg) }
		Die("port %d taken", 8765)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestDieShowsItsMessageThroughAlert$")
	cmd.Env = append(os.Environ(), "US3_DIE_CHILD=1")
	out, err := cmd.Output()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 1 {
		t.Fatalf("exit: %v, want status 1", err)
	}
	if !strings.Contains(string(out), "alert:port 8765 taken") {
		t.Errorf("stdout %q, want the formatted message through Alert", out)
	}
}
