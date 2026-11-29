package api

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClientEnqueuesAndQueries(t *testing.T) {
	h, _, dir := setup(t)
	srv := httptest.NewServer(h)
	defer srv.Close()

	source := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(source, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}

	c := NewClient(srv.URL, testToken)
	a, err := c.Enqueue(source)
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if a.ID == "" {
		t.Fatal("job without ID")
	}

	got, err := c.Job(a.ID)
	if err != nil {
		t.Fatalf("Job: %v", err)
	}
	if got.ID != a.ID {
		t.Errorf("ID = %q, expected %q", got.ID, a.ID)
	}

	if _, err := c.Status(); err != nil {
		t.Errorf("Status: %v", err)
	}
}

// A wrong token must give an understandable message, not a JSON error.
func TestClientWithWrongToken(t *testing.T) {
	h, _, _ := setup(t)
	srv := httptest.NewServer(h)
	defer srv.Close()

	c := NewClient(srv.URL, "wrong")
	_, err := c.Status()
	if err == nil {
		t.Fatal("a wrong token should have failed")
	}
	if !strings.Contains(err.Error(), "authorized") && !strings.Contains(err.Error(), "401") {
		t.Errorf("message doesn't help: %v", err)
	}
}

// With no service running, the message should say what to do.
func TestClientWithoutService(t *testing.T) {
	c := NewClient("http://127.0.0.1:1", "whatever")
	_, err := c.Status()
	if err == nil {
		t.Fatal("without a service it should have failed")
	}
}

func TestClientPausesAndResumes(t *testing.T) {
	h, _, _ := setup(t)
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := NewClient(srv.URL, testToken)
	if err := c.Pause(); err != nil {
		t.Fatal(err)
	}
	if st, _ := c.Status(); !st.Paused {
		t.Error("not paused")
	}
	if err := c.Resume(); err != nil {
		t.Fatal(err)
	}
	if st, _ := c.Status(); st.Paused {
		t.Error("still paused")
	}
}
