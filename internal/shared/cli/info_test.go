package cli

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/token"
)

func TestInfoV1(t *testing.T) {
	tok, err := token.New(1_000_000, 128, "mkv", 10)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	writeInfo(&buf, tok)
	out := buf.String()
	for _, want := range []string{
		"version      1\n",
		"file size    1000000 bytes\n",
		"extension    mkv\n",
		fmt.Sprintf("ZIP size     %d bytes\n", tok.StreamSize()),
		fmt.Sprintf("article name %s.zip\n", tok.DerivedName()),
		"password     " + tok.Password() + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("info lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "folder") {
		t.Errorf("version 1 info speaks of a folder:\n%s", out)
	}
}

func TestInfoV2(t *testing.T) {
	tok, err := token.NewV2(5_000_000, 128, 10)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	writeInfo(&buf, tok)
	out := buf.String()
	for _, want := range []string{
		"version      2\n",
		"stream size  5000000 bytes\n",
		fmt.Sprintf("segments     %d\n", tok.NSeg()),
		"block size   128 KiB",
		"PAR2         10 %\n",
		"created      ",
		fmt.Sprintf("article name %s.7z\n", tok.DerivedName()),
		"only known from the archive",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("info lacks %q:\n%s", want, out)
		}
	}
	for _, not := range []string{"file size", "extension", "ZIP size"} {
		if strings.Contains(out, not) {
			t.Errorf("version 2 info shows %q:\n%s", not, out)
		}
	}
}
