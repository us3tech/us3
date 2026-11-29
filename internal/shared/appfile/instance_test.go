package appfile

import (
	"path/filepath"
	"testing"
)

func TestInstanceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instance")
	if url, err := ReadInstance(path); err != nil || url != "" {
		t.Fatalf("missing file: %q, %v; want empty and no error", url, err)
	}
	if err := WriteInstance(path, "http://127.0.0.1:8765/"); err != nil {
		t.Fatal(err)
	}
	if url, _ := ReadInstance(path); url != "http://127.0.0.1:8765/" {
		t.Errorf("read %q", url)
	}
	if err := RemoveInstance(path); err != nil {
		t.Fatal(err)
	}
	if err := RemoveInstance(path); err != nil {
		t.Errorf("removing twice: %v, want nil", err)
	}
}
