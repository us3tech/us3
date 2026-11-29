package appfile

import (
	"net/http"
	"strings"
	"time"
)

// Probe answers a second start, which asks it before opening the browser
// (docs/web-design.md §2.4): the header tells the app from anything else
// listening on the port.
type Probe struct{ Path, Header string }

func (p Probe) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set(p.Header, "1")
	w.WriteHeader(http.StatusNoContent)
}

// Alive reports whether the app answers at url.
func (p Probe) Alive(url string) bool {
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(strings.TrimSuffix(url, "/") + p.Path)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent && resp.Header.Get(p.Header) == "1"
}
