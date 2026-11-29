package main

import (
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/turbine/library"
)

// Flags before the environment before the file (docs/webdav-design.md §4).
func TestAccessPrecedence(t *testing.T) {
	file := library.Access{Host: "file.invalid", Port: 119, User: "fileuser", Pass: "filepass", Connections: 4}
	env := envAccess(func(k string) string {
		return map[string]string{"NNTP_READ_HOST": "env.invalid", "US3_ACCESS": "envuser:envpass"}[k]
	})
	flags := library.Access{Connections: 2}

	got := resolveAccess(file, env, flags)
	want := library.Access{Host: "env.invalid", Port: 119, User: "envuser", Pass: "envpass", Connections: 2}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestDefaultsWithoutAnything(t *testing.T) {
	got := resolveAccess(library.Access{}, envAccess(func(string) string { return "" }), library.Access{})
	// No provider is the default (no host); port and pool are generic.
	if got.Host != "" || got.Port != 563 || got.Connections != 8 {
		t.Errorf("defaults %+v", got)
	}
}

// User and password travel together: a user from one source with a password
// from another would log in as nobody.
func TestUserAndPasswordComeFromTheSameSource(t *testing.T) {
	file := library.Access{User: "fileuser", Pass: "filepass"}
	env := envAccess(func(k string) string {
		return map[string]string{"NNTP_USER": "envuser"}[k]
	})
	got := resolveAccess(file, env, library.Access{})
	if got.User != "envuser" || got.Pass != "" {
		t.Errorf("got %s/%s, want envuser without the file's password", got.User, got.Pass)
	}
}

func TestNeedsAuth(t *testing.T) {
	for addr, want := range map[string]bool{
		"localhost:8080":   false,
		"127.0.0.1:8080":   false,
		"[::1]:8080":       false,
		":8080":            true,
		"0.0.0.0:8080":     true,
		"192.168.1.5:8080": true,
		"nas.local:8080":   true,
		"garbage":          true,
	} {
		if got := needsAuth(addr); got != want {
			t.Errorf("needsAuth(%q) = %v, want %v", addr, got, want)
		}
	}
}

// A malformed Auth would lock every client out — or, with an empty password,
// let anyone in who knows the user. Neither error may quote the value.
func TestCheckAccessRejectsMalformedAuth(t *testing.T) {
	for _, auth := range []string{"secret", ":secret", "me:", ":"} {
		err := checkAccess(library.Access{Connections: 8, Auth: auth})
		if err == nil {
			t.Errorf("auth %q was accepted", auth)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("error quotes the auth: %v", err)
		}
	}
	for _, auth := range []string{"", "me:secret", "me:se:cret"} {
		if err := checkAccess(library.Access{Connections: 8, Auth: auth}); err != nil {
			t.Errorf("auth %q: %v", auth, err)
		}
	}
}

// -connections -1 used to reach make(chan, -1) and panic.
func TestCheckAccessRejectsNoConnections(t *testing.T) {
	for _, n := range []int{0, -1} {
		if err := checkAccess(library.Access{Connections: n}); err == nil {
			t.Errorf("%d connections were accepted", n)
		}
	}
	if err := checkAccess(library.Access{Connections: 1}); err != nil {
		t.Error(err)
	}
}
