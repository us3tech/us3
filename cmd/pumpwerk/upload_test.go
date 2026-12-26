package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/pumpwerk/api"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/nzblnk"
	"github.com/us3tech/us3/internal/shared/token"
)

// fakeQueue is the service as pmpwrk upload sees it: it takes the
// path and answers with the job, done at once.
type fakeQueue struct {
	got string
	job state.Job
}

func (f *fakeQueue) Enqueue(source string) (*state.Job, error) {
	f.got = source
	j := f.job
	j.Source = source
	return &j, nil
}

func (f *fakeQueue) Job(string) (*api.JobWithProgress, error) {
	return &api.JobWithProgress{Job: f.job}, nil
}

func (f *fakeQueue) Status() (*daemon.Status, error) { return &daemon.Status{}, nil }

func TestUploadCommandAcceptsADirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Holiday.2026")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "film.mkv"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	tok, err := token.NewV2(4096, 375, 10)
	if err != nil {
		t.Fatal(err)
	}
	svc := &fakeQueue{job: state.Job{ID: "j1", Source: dir, Status: state.Done, Format: 2, Files: 1, Dir: true, Token: tok.String()}}
	var out, msgs bytes.Buffer
	if err := uploadVia(svc, dir, true, &out, &msgs); err != nil {
		t.Fatal(err)
	}
	if svc.got != dir {
		t.Errorf("the service got %q, want the folder %q", svc.got, dir)
	}
	if got := strings.TrimSpace(out.String()); got != tok.String() {
		t.Errorf("stdout %q, want the token alone", got)
	}
	var link string
	for _, f := range strings.Fields(msgs.String()) {
		if strings.HasPrefix(f, "nzblnk:") {
			link = f
		}
	}
	l, err := nzblnk.ParseLink(link)
	if err != nil {
		t.Fatalf("no link in %q: %v", msgs.String(), err)
	}
	if l.Title != "Holiday.2026" || l.Path() != "Holiday.2026" {
		t.Errorf("title %q, path %q, want the folder's name and no extension", l.Title, l.Path())
	}
}
