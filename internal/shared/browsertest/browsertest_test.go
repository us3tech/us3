package browsertest

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTheBrowserDrivesAPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html data-lang="%s"><body><input id="f">`+
			`<button id="b" onclick="document.title = document.getElementById('f').value">go</button>`,
			html.EscapeString(r.Header.Get("Accept-Language")))
	}))
	defer srv.Close()

	b := Start(t)
	b.Language("de-DE")
	b.Open(srv.URL)
	if got := b.Text(`document.documentElement.dataset.lang`); !strings.HasPrefix(got, "de") {
		t.Errorf("Accept-Language %q, want German first", got)
	}
	b.Fill("#f", "hello")
	b.Click("#b")
	b.WaitFor(`document.title === "hello"`)
	if !b.Truth(`document.getElementById("f").value === "hello"`) {
		t.Error("Fill did not set the field")
	}
}
