package library

import (
	"testing"

	"github.com/us3tech/us3/internal/shared/token"
)

func newToken(t *testing.T) token.Token {
	t.Helper()
	tok, err := token.New(1_000_000, 128, "mkv", 10)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}
