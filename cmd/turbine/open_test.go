package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/turbine/handler"
	"github.com/us3tech/us3/internal/turbine/library"
)

type fakeDesktop struct {
	notes      []string
	forwarded  [][2]string
	notifyErr  error
	own        string
	forwardErr func(prev, link string) error
}

func (d *fakeDesktop) Current(string) (string, error) { return "", nil }
func (d *fakeDesktop) Claim(string, []string) error   { return nil }
func (d *fakeDesktop) Own(name string) bool           { return d.own != "" && name == d.own }
func (d *fakeDesktop) Notify(_, msg string) error {
	d.notes = append(d.notes, msg)
	return d.notifyErr
}
func (d *fakeDesktop) Forward(prev, link string) error {
	d.forwarded = append(d.forwarded, [2]string{prev, link})
	if d.forwardErr != nil {
		return d.forwardErr(prev, link)
	}
	return nil
}
func (d *fakeDesktop) Release(string, string) error { return nil }

func us3Link(t *testing.T, title string) (string, token.Token) {
	tok, err := token.New(1_000_000, 128, "mkv", 10)
	if err != nil {
		t.Fatal(err)
	}
	return library.Link{Title: title, Token: tok}.String(), tok
}

func paths(t *testing.T) (lib, prev string) {
	dir := t.TempDir()
	return filepath.Join(dir, "library"), filepath.Join(dir, "previous-handler")
}

func TestOpenAddsAndNotifies(t *testing.T) {
	lib, prev := paths(t)
	link, tok := us3Link(t, "Mountain Hike (2026)")
	d := &fakeDesktop{}
	var stderr bytes.Buffer
	if code := openLink(link, lib, prev, d, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	data, _ := os.ReadFile(lib)
	if strings.TrimSpace(string(data)) != link {
		t.Errorf("library %q", data)
	}
	if len(d.notes) != 1 || !strings.Contains(d.notes[0], "Mountain Hike (2026)") {
		t.Errorf("notes %q", d.notes)
	}
	// The token yields the password (Spec §9): only the title is shown.
	if strings.Contains(d.notes[0]+stderr.String(), tok.String()) {
		t.Error("token in a message")
	}
}

func TestOpenTwiceKeepsOneLine(t *testing.T) {
	lib, prev := paths(t)
	link, _ := us3Link(t, "Mountain Hike")
	d := &fakeDesktop{}
	openLink(link, lib, prev, d, &bytes.Buffer{})
	if code := openLink(link, lib, prev, d, &bytes.Buffer{}); code != 0 {
		t.Errorf("exit %d", code)
	}
	data, _ := os.ReadFile(lib)
	if n := strings.Count(string(data), "\n"); n != 1 {
		t.Errorf("%d lines", n)
	}
	if len(d.notes) != 2 {
		t.Errorf("notes %q", d.notes)
	}
}

// Spec §11.2: a classic link goes to the handler before turbine, unchanged.
func TestOpenForwardsAForeignLink(t *testing.T) {
	lib, prev := paths(t)
	if err := handler.SavePrevious(prev, "com.newslazer.client"); err != nil {
		t.Fatal(err)
	}
	classic := "nzblnk:?t=Mountain Hike&h=Mountain.Hike.2026&p=secret&g=a.b.test"
	d := &fakeDesktop{}
	if code := openLink(classic, lib, prev, d, &bytes.Buffer{}); code != 0 {
		t.Errorf("exit %d", code)
	}
	if len(d.forwarded) != 1 || d.forwarded[0] != [2]string{"com.newslazer.client", classic} {
		t.Errorf("forwarded %q", d.forwarded)
	}
	if _, err := os.Stat(lib); err == nil {
		t.Error("a foreign link touched the library")
	}
}

func TestOpenWithoutPredecessorFails(t *testing.T) {
	lib, prev := paths(t)
	d := &fakeDesktop{}
	if code := openLink("nzblnk:?t=A&h=abc", lib, prev, d, &bytes.Buffer{}); code == 0 {
		t.Error("exit 0 for a link nobody took")
	}
	if len(d.forwarded) != 0 || len(d.notes) != 1 {
		t.Errorf("forwarded %q, notes %q", d.forwarded, d.notes)
	}
}

func TestOpenRejectsOtherSchemes(t *testing.T) {
	lib, prev := paths(t)
	d := &fakeDesktop{}
	if code := openLink("https://example.invalid/", lib, prev, d, &bytes.Buffer{}); code == 0 {
		t.Error("exit 0")
	}
}

// Write first, then notify: a failed notice must not cost the entry.
func TestOpenKeepsTheEntryWhenTheNotificationFails(t *testing.T) {
	lib, prev := paths(t)
	link, _ := us3Link(t, "Mountain Hike")
	d := &fakeDesktop{notifyErr: errors.New("no desktop")}
	var stderr bytes.Buffer
	if code := openLink(link, lib, prev, d, &stderr); code != 0 {
		t.Errorf("exit %d", code)
	}
	if data, _ := os.ReadFile(lib); len(data) == 0 {
		t.Error("entry lost")
	}
	if !strings.Contains(stderr.String(), "Mountain Hike") {
		t.Errorf("stderr %q", stderr.String())
	}
}

// A remembered predecessor that is turbine itself would hand the link back
// to turbine, which hands it on again, each hop exiting 0 without a word.
func TestOpenDoesNotForwardToItself(t *testing.T) {
	lib, prev := paths(t)
	if err := handler.SavePrevious(prev, "us3.turbine"); err != nil {
		t.Fatal(err)
	}
	d := &fakeDesktop{own: "us3.turbine"}
	var stderr bytes.Buffer
	if code := openLink("nzblnk:?t=A&h=abc&g=a.b.test", lib, prev, d, &stderr); code == 0 {
		t.Error("exit 0 for a link turbine would send to itself")
	}
	if len(d.forwarded) != 0 {
		t.Errorf("forwarded %q", d.forwarded)
	}
	if len(d.notes) != 1 || stderr.Len() == 0 {
		t.Errorf("notes %q, stderr %q", d.notes, stderr.String())
	}
}

// A classic link can carry p=<password>, and a failing handler's program —
// macOS open among them — prints the link it was given.
func TestOpenDoesNotShowTheLinkWhenForwardingFails(t *testing.T) {
	lib, prev := paths(t)
	if err := handler.SavePrevious(prev, "com.newslazer.client"); err != nil {
		t.Fatal(err)
	}
	classic := "nzblnk:?t=Mountain Hike&h=Mountain.Hike.2026&p=secret&g=a.b.test"
	d := &fakeDesktop{forwardErr: func(_, link string) error {
		return errors.New("/usr/bin/open: exit status 1: no application for " + link)
	}}
	var stderr bytes.Buffer
	if code := openLink(classic, lib, prev, d, &stderr); code == 0 {
		t.Error("exit 0 although forwarding failed")
	}
	if len(d.notes) != 1 {
		t.Fatalf("notes %q", d.notes)
	}
	if strings.Contains(d.notes[0]+stderr.String(), "secret") {
		t.Errorf("password shown: notes %q, stderr %q", d.notes, stderr.String())
	}
}

// Spec §13.8: a version 2 link is a folder named by its title, with no
// extension appended.
func TestOpenAV2LinkAddsAFolderEntry(t *testing.T) {
	lib, prev := paths(t)
	tok, err := token.NewV2(1_000_000, 128, 10)
	if err != nil {
		t.Fatal(err)
	}
	link := library.Link{Title: "Mountain Hike (2026)", Token: tok}.String()
	d := &fakeDesktop{}
	var stderr bytes.Buffer
	if code := openLink(link, lib, prev, d, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	data, err := os.ReadFile(lib)
	if err != nil || strings.TrimSpace(string(data)) != link {
		t.Fatalf("library %q, %v", data, err)
	}
	root, problems := library.Build(bytes.NewReader(data))
	if len(problems) != 0 || len(root.Children) != 1 {
		t.Fatalf("library holds %d entries, problems %v", len(root.Children), problems)
	}
	if n := root.Children[0]; n.Name != "Mountain Hike (2026)" || n.Entry == nil || n.Entry.Link.Token.Version != 2 {
		t.Errorf("entry %q, want the folder under its title", n.Name)
	}
	if len(d.notes) != 1 || !strings.Contains(d.notes[0], "Mountain Hike (2026)") || strings.Contains(d.notes[0]+stderr.String(), tok.String()) {
		t.Errorf("notes %q", d.notes)
	}
}
