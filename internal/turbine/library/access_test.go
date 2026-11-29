package library

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAccessRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "us3", "access")
	want := Access{Host: "news.example.invalid", Port: 563, User: "me",
		Pass: "a=b # not a comment", Connections: 6, Auth: "u:p"}
	if err := SaveAccess(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadAccess(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(path)
		dir, _ := os.Stat(filepath.Dir(path))
		if fi.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 {
			t.Errorf("modes %v and %v, want 0600 and 0700", fi.Mode().Perm(), dir.Mode().Perm())
		}
	}
}

func TestMissingAccessFileIsEmpty(t *testing.T) {
	a, err := LoadAccess(filepath.Join(t.TempDir(), "access"))
	if err != nil || a != (Access{}) {
		t.Errorf("got %+v, %v", a, err)
	}
}

// A typo in a key would otherwise fall back to a default without a word.
func TestAccessFileRejectsWhatItCannotRead(t *testing.T) {
	for name, text := range map[string]string{
		"unknown key": "Host = x\nPasword = y\n",
		"bad number":  "Host = x\nPort = many\n",
		"no equals":   "Host = x\njust text\n",
	} {
		path := filepath.Join(t.TempDir(), "access")
		os.WriteFile(path, []byte(text), 0o600)
		_, err := LoadAccess(path)
		var p Problem
		if !errors.As(err, &p) || p.Line != 2 {
			t.Errorf("%s: got %v, want a problem on line 2", name, err)
		}
	}
}

func TestPlainConnectionRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access")
	want := Access{Host: "nas.local", Port: 119, User: "u", Pass: "p", Connections: 4, Plain: true}
	if err := SaveAccess(path, want); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "TLS         = no\n") {
		t.Errorf("file lacks the TLS line:\n%s", data)
	}
	got, err := LoadAccess(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestTLSWantsYesOrNo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access")
	os.WriteFile(path, []byte("TLS = maybe\n"), 0o600)
	if _, err := LoadAccess(path); err == nil {
		t.Error("TLS = maybe was accepted")
	}
}
