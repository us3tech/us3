package auth

import (
	"os/exec"
	"strings"
	"testing"
)

// The encoded form as the reference implementation writes it: a hash from
// here can be checked with the argon2 tool, and the other way round.
func TestHashMatchesTheArgon2Tool(t *testing.T) {
	if testing.Short() {
		t.Skip("runs argon2")
	}
	tool, err := exec.LookPath("argon2")
	if err != nil {
		t.Skip("argon2 not found (brew install argon2)")
	}
	const salt = "somesaltsomesalt" // 16 bytes, as saltLen
	cmd := exec.Command(tool, salt, "-id", "-t", "3", "-m", "16", "-p", "4", "-l", "32", "-e")
	cmd.Stdin = strings.NewReader("correct horse")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSpace(string(out))
	if got := encode("correct horse", []byte(salt)); got != want {
		t.Errorf("ours   %s\nargon2 %s", got, want)
	}
	if !Matches(want, "correct horse") {
		t.Error("a hash from the tool does not verify here")
	}
}
