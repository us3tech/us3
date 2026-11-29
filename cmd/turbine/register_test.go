package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/turbine/handler"
)

func TestHandlerCommand(t *testing.T) {
	lib := filepath.Join(t.TempDir(), "lib")
	for _, c := range []struct {
		goos, libPath string
		want          []string
	}{
		{"linux", "", []string{"/opt/turbine", "open"}},
		{"linux", lib, []string{"/opt/turbine", "open", "-library", lib}},
		// do shell script starts without locale variables.
		{"darwin", "", []string{"/usr/bin/env", "US3_LANG=de", "/opt/turbine", "open"}},
	} {
		got, err := handlerCommand("/opt/turbine", "de", c.goos, c.libPath)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s %q: got %q, %v", c.goos, c.libPath, got, err)
		}
	}
}

// go run builds into a directory that is gone after the run; a handler
// pointing there would open nothing.
func TestHandlerCommandRefusesGoRun(t *testing.T) {
	if _, err := handlerCommand("/tmp/go-build123/b001/exe/turbine", "en", "linux", ""); err == nil {
		t.Error("accepted a go run binary")
	}
}

type fakeRegistrar struct {
	fakeDesktop
	current, own string
	claimed      []string
	err          error
}

func (r *fakeRegistrar) Current(string) (string, error) { return r.current, r.err }
func (r *fakeRegistrar) Own(n string) bool              { return n == r.own }
func (r *fakeRegistrar) Claim(_ string, cmd []string) error {
	r.claimed, r.current = cmd, r.own
	return nil
}

func TestRegisterReportsThePredecessor(t *testing.T) {
	prev := filepath.Join(t.TempDir(), "previous-handler")
	r := &fakeRegistrar{current: "com.newslazer.client", own: "us3.turbine"}
	var out bytes.Buffer
	if err := register(r, "/opt/turbine", "en", "linux", "", prev, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "com.newslazer.client") {
		t.Errorf("output %q", out.String())
	}
	if got, _ := handler.LoadPrevious(prev); got != "com.newslazer.client" {
		t.Errorf("remembered %q", got)
	}
}

func TestRegisterWithoutDesktopNamesTheLibrary(t *testing.T) {
	prev := filepath.Join(t.TempDir(), "previous-handler")
	r := &fakeRegistrar{err: handler.ErrUnsupported}
	err := register(r, "/opt/turbine", "en", "linux", "", prev, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "library") {
		t.Errorf("got %v", err)
	}
}
