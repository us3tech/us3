package main

import (
	"bufio"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/turbine/library"
)

func typed(pass string) func(*bufio.Reader, io.Writer) (string, error) {
	return func(*bufio.Reader, io.Writer) (string, error) { return pass, nil }
}

func TestLoginWritesTheAccessFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "us3", "access")
	in := strings.NewReader("news.example.invalid\n\nme\n")
	if err := login(in, io.Discard, typed("s3cret"), path); err != nil {
		t.Fatal(err)
	}
	got, _ := library.LoadAccess(path)
	want := library.Access{Host: "news.example.invalid", Port: 563, User: "me", Pass: "s3cret", Connections: 8}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// Running login again and pressing Enter everywhere changes nothing —
// least of all the password, and not the Auth line it never asks about.
func TestLoginKeepsWhatIsLeftEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access")
	before := library.Access{Host: "h.invalid", Port: 119, User: "me", Pass: "old", Connections: 3, Auth: "u:p"}
	if err := library.SaveAccess(path, before); err != nil {
		t.Fatal(err)
	}
	if err := login(strings.NewReader("\n\n\n"), io.Discard, typed(""), path); err != nil {
		t.Fatal(err)
	}
	if got, _ := library.LoadAccess(path); got != before {
		t.Errorf("got %+v, want %+v", got, before)
	}
}

func TestLoginRejectsABadPort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access")
	if err := login(strings.NewReader("h\nport\nme\n"), io.Discard, typed("x"), path); err == nil {
		t.Error("accepted a port that is not a number")
	}
}
