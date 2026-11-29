package auth

import (
	"strings"
	"testing"
)

func TestHashMatchesOnlyItsPassword(t *testing.T) {
	h, err := Hash("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Errorf("hash %q lacks the encoded parameters of docs/web-design.md §6.1", h)
	}
	if !Matches(h, "correct horse") {
		t.Error("the right password does not match")
	}
	if Matches(h, "correct horse ") || Matches(h, "") {
		t.Error("a wrong password matches")
	}
}

func TestTwoHashesOfOnePasswordDiffer(t *testing.T) {
	a, _ := Hash("same")
	b, _ := Hash("same")
	if a == b {
		t.Error("two hashes are equal: the salt is not random")
	}
}

func TestDamagedHashesMatchNothing(t *testing.T) {
	for _, h := range []string{
		"", "plain", "$argon2i$v=19$m=65536,t=3,p=4$c2FsdA$a2V5",
		"$argon2id$v=18$m=65536,t=3,p=4$c2FsdA$a2V5",
		"$argon2id$v=19$m=65536,t=3$c2FsdA$a2V5",
		"$argon2id$v=19$m=65536,t=3,p=4$!!$a2V5",
		// A hand-edited file must not make the service allocate gigabytes.
		"$argon2id$v=19$m=4194304,t=3,p=4$c2FsdA$a2V5",
		"$argon2id$v=19$m=65536,t=1000,p=4$c2FsdA$a2V5",
	} {
		if Matches(h, "x") {
			t.Errorf("%q matched", h)
		}
	}
}
