package version

import "testing"

func TestDevWithoutLdflags(t *testing.T) {
	if got := String(); got != "dev" {
		t.Errorf("String() = %q, want dev", got)
	}
}

func TestTheTagLosesItsV(t *testing.T) {
	old := Version
	t.Cleanup(func() { Version = old })
	for in, want := range map[string]string{
		"v0.1.0":                 "0.1.0",
		"v0.1.0-3-gabc123-dirty": "0.1.0-3-gabc123-dirty",
		"abc1234":                "abc1234",
	} {
		Version = in
		if got := String(); got != want {
			t.Errorf("Version %q: String() = %q, want %q", in, got, want)
		}
	}
}
