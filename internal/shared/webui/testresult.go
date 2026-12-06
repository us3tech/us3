package webui

import (
	"encoding/json"
	"net/http"
	"strings"
)

// TestResult is a connection test's outcome sent alone, for the script
// that shows it in place: a page loaded again would empty the password
// field, and a password typed but not yet saved would be lost. Answer is
// set when the test dialled (a Classify name), Error when the form was
// refused before that (the card's error kind). Text never holds a
// password: it is the same sentence the full page would show.
type TestResult struct {
	Answer string `json:"answer,omitempty"`
	Error  string `json:"error,omitempty"`
	Text   string `json:"text"`
}

// WantsResult says whether the request asks for the result alone. Without
// script the browser asks for a page, and the page comes as before.
func WantsResult(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

// WriteResult answers 200 for a test that dialled and 422 for a refused
// form, as the full page does.
func WriteResult(w http.ResponseWriter, res TestResult) {
	code := http.StatusOK
	if res.Error != "" {
		code = http.StatusUnprocessableEntity
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(res)
}
