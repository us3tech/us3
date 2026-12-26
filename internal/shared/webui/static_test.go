package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(t *testing.T, h http.Handler, path string) (int, string, string) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	b, _ := io.ReadAll(w.Body)
	return w.Code, w.Header().Get("Content-Type"), string(b)
}

// docs/shared-webui-design.md §3: the shared files and the app's side by
// side under /static/, listings included.
func TestTheStaticFilesComeFromBothSides(t *testing.T) {
	h := testUI(t, state{}).Static()
	// Parts of the type only: on Unix the system's MIME table may name
	// JavaScript or WOFF2 differently.
	for path, part := range map[string]string{
		"/static/app.css":                      "text/css",
		"/static/ui.css":                       "text/css",
		"/static/ui.js":                        "javascript",
		"/static/fonts/Manrope-Variable.woff2": "woff2",
		"/static/icons-LICENSE.txt":            "text/plain",
	} {
		if code, got, _ := get(t, h, path); code != http.StatusOK || !strings.Contains(got, part) {
			t.Errorf("GET %s: %d %q, want 200 and a type with %q", path, code, got, part)
		}
	}
	_, _, list := get(t, h, "/static/")
	for _, name := range []string{"app.css", "app.js", "fonts/", "icons-LICENSE.txt", "ui.css", "ui.js"} {
		if !strings.Contains(list, `>`+name+`</a>`) {
			t.Errorf("the listing of /static/ lacks %s:\n%s", name, list)
		}
	}
	if code, _, _ := get(t, h, "/static/nothing.css"); code != http.StatusNotFound {
		t.Errorf("a missing file: %d", code)
	}
}

func TestAnAppFileMayNotShadowASharedOne(t *testing.T) {
	_, err := New(Config{Frame: testFrame, State: state{}, Templates: testApp, Patterns: []string{"t/*.tmpl"},
		Static: fstest.MapFS{"fonts/Manrope-Variable.woff2": {Data: []byte("x")}}})
	if err == nil || !strings.Contains(err.Error(), "fonts/Manrope-Variable.woff2") {
		t.Errorf("err %v, want one naming the shadowed file", err)
	}
}
