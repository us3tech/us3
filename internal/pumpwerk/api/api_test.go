package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
)

const testToken = "secret-api-token"

var currentToken atomic.Value // string

func setup(t *testing.T) (http.Handler, *state.Store, string) {
	t.Helper()
	h, _, store, dir := setupWithService(t)
	return h, store, dir
}

func setupWithService(t *testing.T) (http.Handler, *daemon.Service, *state.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Upload.Recovery = 0
	empty := func(config.ServerConfig) (upload.Articles, error) { return nil, io.EOF } // never used
	d := daemon.New(*cfg, store, empty, slog.New(slog.NewTextHandler(io.Discard, nil)))
	currentToken.Store(testToken)
	token := func() string { return currentToken.Load().(string) }
	return New(d, store, token, slog.New(slog.NewTextHandler(io.Discard, nil))), d, store, dir
}

func call(t *testing.T, h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestRejectedWithoutToken(t *testing.T) {
	h, _, _ := setup(t)
	for _, tc := range []struct{ name, token string }{
		{"none at all", ""},
		{"wrong", "guess-guess-guess"},
		{"empty bearer", " "},
	} {
		w := call(t, h, "GET", "/api/status", "", tc.token)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: code %d, expected 401", tc.name, w.Code)
		}
	}
}

func TestStatusWithToken(t *testing.T) {
	h, _, _ := setup(t)
	w := call(t, h, "GET", "/api/status", "", testToken)
	if w.Code != http.StatusOK {
		t.Fatalf("code %d: %s", w.Code, w.Body.String())
	}
	var s daemon.Status
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatalf("response isn't a Status: %v — %s", err, w.Body.String())
	}
	if s.Current != nil {
		t.Errorf("nothing should be running without a job: %+v", s.Current)
	}
}

func TestCreateAndFetchJob(t *testing.T) {
	h, _, dir := setup(t)
	source := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(source, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}

	w := call(t, h, "POST", "/api/jobs", `{"source":`+jsonStr(source)+`}`, testToken)
	if w.Code != http.StatusCreated {
		t.Fatalf("code %d, expected 201: %s", w.Code, w.Body.String())
	}
	var a state.Job
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	if a.ID == "" || a.Source != source {
		t.Fatalf("job = %+v", a)
	}

	w = call(t, h, "GET", "/api/jobs/"+a.ID, "", testToken)
	if w.Code != http.StatusOK {
		t.Fatalf("code %d: %s", w.Code, w.Body.String())
	}
	var b state.Job
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if b.ID != a.ID {
		t.Errorf("ID = %q, expected %q", b.ID, a.ID)
	}

	w = call(t, h, "GET", "/api/jobs", "", testToken)
	if w.Code != http.StatusOK {
		t.Fatalf("code %d", w.Code)
	}
	var all []state.Job
	if err := json.Unmarshal(w.Body.Bytes(), &all); err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Errorf("%d jobs, expected 1", len(all))
	}
}

func TestMissingSourceGives400(t *testing.T) {
	h, _, dir := setup(t)
	w := call(t, h, "POST", "/api/jobs",
		`{"source":`+jsonStr(filepath.Join(dir, "missing.mkv"))+`}`, testToken)
	if w.Code != http.StatusBadRequest {
		t.Errorf("code %d, expected 400: %s", w.Code, w.Body.String())
	}
	var e struct{ Error string }
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Error == "" {
		t.Errorf("error response without a reason: %s", w.Body.String())
	}
}

func TestUnknownJobGives404(t *testing.T) {
	h, _, _ := setup(t)
	w := call(t, h, "GET", "/api/jobs/does-not-exist", "", testToken)
	if w.Code != http.StatusNotFound {
		t.Errorf("code %d, expected 404", w.Code)
	}
}

// The API must not become a tool for escaping the state directory.
func TestPathEscapeInTheIDGivesNo500(t *testing.T) {
	h, _, _ := setup(t)
	for _, id := range []string{"..%2F..%2Fetc%2Fpasswd", "a..b"} {
		w := call(t, h, "GET", "/api/jobs/"+id, "", testToken)
		if w.Code == http.StatusInternalServerError {
			t.Errorf("%q gives 500 instead of 400/404: %s", id, w.Body.String())
		}
	}
}

func jsonStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// A failed job needs a way back into the queue — the progress in the bitmap
// would be worthless otherwise.
func TestRetryPutsAFailedJobBackInTheQueue(t *testing.T) {
	h, store, dir := setup(t)
	source := filepath.Join(dir, "film.mkv")
	if err := os.WriteFile(source, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	w := call(t, h, "POST", "/api/jobs", `{"source":`+jsonStr(source)+`}`, testToken)
	if w.Code != http.StatusCreated {
		t.Fatalf("code %d: %s", w.Code, w.Body.String())
	}
	var a state.Job
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	// Out of the queue first: nothing runs here, and a queued job is
	// refused a retry.
	if w := call(t, h, "DELETE", "/api/jobs/"+a.ID, "", testToken); w.Code >= 300 {
		t.Fatalf("cancel: code %d: %s", w.Code, w.Body.String())
	}
	failed, err := store.Read(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	failed.Status, failed.Error = state.Failed, "line dropped"
	if err := store.Write(failed); err != nil {
		t.Fatal(err)
	}

	w = call(t, h, "POST", "/api/jobs/"+a.ID+"/retry", "", testToken)
	if w.Code != http.StatusOK {
		t.Fatalf("code %d, expected 200: %s", w.Code, w.Body.String())
	}
	again, err := store.Read(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.Status != state.Pending {
		t.Errorf("status = %q, expected %q", again.Status, state.Pending)
	}
	if again.Error != "" {
		t.Errorf("the old error is still there: %q", again.Error)
	}
}

func TestRetryOnAnUnknownJobGives404(t *testing.T) {
	h, _, _ := setup(t)
	w := call(t, h, "POST", "/api/jobs/does-not-exist/retry", "", testToken)
	if w.Code != http.StatusNotFound {
		t.Errorf("code %d, expected 404", w.Code)
	}
}

// A token generated on the settings page applies at once
// (docs/pumpwerk-ui-design.md §3).
func TestANewTokenAppliesAtOnce(t *testing.T) {
	h, _, _ := setup(t)
	currentToken.Store("fresh-token")
	if w := call(t, h, "GET", "/api/status", "", testToken); w.Code != http.StatusUnauthorized {
		t.Errorf("the old token: %d", w.Code)
	}
	if w := call(t, h, "GET", "/api/status", "", "fresh-token"); w.Code != http.StatusOK {
		t.Errorf("the new token: %d", w.Code)
	}
}

func TestThereIsNoPageAnyMore(t *testing.T) {
	h, _, _ := setup(t)
	for _, p := range []string{"/", "/static/js/app.js"} {
		if w := call(t, h, "GET", p, "", testToken); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, w.Code)
		}
	}
}

func TestPauseAndResumeOverREST(t *testing.T) {
	h, d, _, _ := setupWithService(t)
	for _, c := range []struct {
		path   string
		paused bool
	}{{"/api/pause", true}, {"/api/resume", false}} {
		w := call(t, h, "POST", c.path, "", testToken)
		if w.Code != http.StatusNoContent {
			t.Fatalf("%s: %d %s", c.path, w.Code, w.Body)
		}
		if p, _ := d.Paused(); p != c.paused {
			t.Errorf("after %s paused = %v", c.path, p)
		}
		var st struct {
			Paused bool `json:"paused"`
		}
		json.Unmarshal(call(t, h, "GET", "/api/status", "", testToken).Body.Bytes(), &st)
		if st.Paused != c.paused {
			t.Errorf("status says paused %v after %s", st.Paused, c.path)
		}
	}
}

func TestPauseNeedsTheToken(t *testing.T) {
	h, _, _ := setup(t)
	for _, p := range []string{"/api/pause", "/api/resume"} {
		if w := call(t, h, "POST", p, "", ""); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d without a token", p, w.Code)
		}
	}
}
