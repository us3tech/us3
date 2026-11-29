package appfile

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTheProbeKnowsItsAppFromAnythingElse(t *testing.T) {
	p := Probe{Path: "/_app", Header: "X-App"}
	mux := http.NewServeMux()
	mux.Handle("GET /_app", p)
	app := httptest.NewServer(mux)
	defer app.Close()
	if !p.Alive(app.URL + "/") {
		t.Error("the app's own probe is not recognised")
	}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer other.Close()
	if p.Alive(other.URL) {
		t.Error("a server without the header counts as the app")
	}
	if (Probe{Path: "/_app", Header: "X-Other"}).Alive(app.URL) {
		t.Error("another app's probe counts as this one")
	}
	if p.Alive("http://127.0.0.1:1/") {
		t.Error("nothing listening counts as the app")
	}
}
