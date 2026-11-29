package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/pumpwerk/web"
	"github.com/us3tech/us3/internal/shared/token"
)

func TestThePagesNZBIsPmpwrkNzbs(t *testing.T) {
	store, err := state.NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := token.New(3_100_000_000, 375, "mkv", 10)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	a := &state.Job{ID: "20261008-120000-abcdef", Source: "/done/Big Buck Bunny (2008).mkv", Size: 3_100_000_000,
		Status: state.Done, Token: tok.String(), Group: cfg.Upload.Group, From: cfg.Upload.From, Created: time.Now()}
	if err := store.Write(a); err != nil {
		t.Fatal(err)
	}
	none := func(config.ServerConfig) (upload.Articles, error) { return nil, io.EOF }
	d := daemon.New(*cfg, store, none, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s, err := web.New(web.Options{Daemon: d, Store: store, API: http.NotFoundHandler()})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1:8666/jobs/"+a.ID+"/nzb", nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)

	var want bytes.Buffer
	// pmpwrk nzb's defaults: -group alt.binaries.test, -poster "us3 <us3@example.invalid>", the password in.
	if err := writeNZB(&want, tok, "alt.binaries.test", "us3 <us3@example.invalid>", true); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(w.Body.Bytes(), want.Bytes()) {
		t.Errorf("the page's NZB differs from pmpwrk nzb's:\n%s", w.Body.String())
	}
}
