package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/turbine/handler"
)

func TestCleanupReleasesHandlerStartMenuAndLogin(t *testing.T) {
	links := &fakeLinks{current: "us3.turbine", own: "us3.turbine"}
	login, menu := &fakeSwitch{on: true}, &fakeSwitch{on: true}
	s := &system{links: links, autostart: login, startMenu: menu, lang: "en", prevPath: t.TempDir() + "/previous-handler"}
	var out bytes.Buffer
	if err := cleanup(s, &out); err != nil {
		t.Fatal(err)
	}
	if len(links.released) != 1 || links.current == "us3.turbine" {
		t.Errorf("handler not released: %q, current %q", links.released, links.current)
	}
	if login.on || menu.on {
		t.Errorf("login on=%v, start menu on=%v, want both off", login.on, menu.on)
	}
	if out.Len() != 0 {
		t.Errorf("stdout %q, want none", out.String())
	}
}

func TestCleanupWithNothingRegisteredSucceeds(t *testing.T) {
	links := &fakeLinks{current: "com.other.client", own: "us3.turbine"}
	s := &system{links: links, autostart: &fakeSwitch{}, startMenu: &fakeSwitch{}, lang: "en", prevPath: t.TempDir() + "/previous-handler"}
	var out bytes.Buffer
	if err := cleanup(s, &out); err != nil {
		t.Fatal(err)
	}
	if len(links.released) != 0 || out.Len() != 0 {
		t.Errorf("released %q, stdout %q", links.released, out.String())
	}
	// No desktop at all: nothing to ask, nothing to fail.
	if err := cleanup(&system{lang: "en"}, &out); err != nil || out.Len() != 0 {
		t.Errorf("no desktop: %v, stdout %q", err, out.String())
	}
}

func TestCleanupTreatsUnsupportedAsNothingToDo(t *testing.T) {
	links := &fakeLinks{currentErr: handler.ErrUnsupported}
	s := &system{links: links, lang: "en", prevPath: t.TempDir() + "/p"}
	if err := cleanup(s, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupSaysWhenNoPredecessorIsLeft(t *testing.T) {
	links := &fakeLinks{current: "us3.turbine", own: "us3.turbine", releaseErr: handler.ErrNoPredecessor}
	login := &fakeSwitch{on: true}
	s := &system{links: links, autostart: login, lang: "en", prevPath: t.TempDir() + "/p"}
	var out bytes.Buffer
	if err := cleanup(s, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "no earlier handler") || login.on {
		t.Errorf("stdout %q, login on=%v", out.String(), login.on)
	}
}

func TestCleanupGoesOnAfterAFailureAndReportsIt(t *testing.T) {
	login, menu := &fakeSwitch{on: true, disableErr: errors.New("reg.exe failed")}, &fakeSwitch{on: true}
	s := &system{autostart: login, startMenu: menu, lang: "en"}
	err := cleanup(s, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "reg.exe failed") {
		t.Fatalf("err %v", err)
	}
	if menu.on {
		t.Error("start menu entry left after the login entry failed")
	}
}
