package main

import (
	"flag"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/us3tech/us3/internal/shared/appfile"
)

func flagSet() *flag.FlagSet { return flag.NewFlagSet("test", flag.ContinueOnError) }

func TestHelpSpellings(t *testing.T) {
	for _, a := range []string{"help", "-h", "--help", "-help", "-?"} {
		if !isHelp(a) {
			t.Errorf("%q is not help", a)
		}
	}
	for _, a := range []string{"serve", "", "?"} {
		if isHelp(a) {
			t.Errorf("%q taken for help", a)
		}
	}
}

// docs/web-design.md §2.4: the instance file points at a running turbine —
// or at nothing any more after a crash, or at something else.
func TestRunningFindsOnlyALiveTurbine(t *testing.T) {
	dir := t.TempDir()
	instance := filepath.Join(dir, "instance")
	if running(instance) != "" {
		t.Error("no file, yet something is running")
	}

	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_turbine" {
			w.Header().Set("X-Turbine", "1")
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer live.Close()
	appfile.WriteInstance(instance, live.URL+"/")
	if got := running(instance); got != live.URL+"/" {
		t.Errorf("running = %q, want %q", got, live.URL+"/")
	}

	appfile.WriteInstance(instance, "http://127.0.0.1:1/")
	if running(instance) != "" {
		t.Error("a stale file counted as a running turbine")
	}
}

// A double click has no environment; without a news server login the
// service must still start and let the viewer enter one.
func TestServeStartsWithoutCredentials(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("US3_ACCESS", "")
	t.Setenv("NNTP_USER", "")
	t.Setenv("NNTP_PASS", "")
	fs := flagSet()
	c := addCommon(fs)
	fs.Parse([]string{"-access", filepath.Join(dir, "access"), "-library", filepath.Join(dir, "library")})
	file, eff := c.access()
	if eff.User != "" || file.User != "" || eff.Connections != 8 {
		t.Errorf("file %+v, effective %+v", file, eff)
	}
}
