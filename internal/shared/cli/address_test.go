package cli

import "testing"

func TestPageAddress(t *testing.T) {
	for bind, want := range map[string]string{
		"127.0.0.1:8666":   "http://127.0.0.1:8666/",
		"0.0.0.0:8666":     "http://127.0.0.1:8666/",
		":8666":            "http://127.0.0.1:8666/",
		"[::]:8666":        "http://127.0.0.1:8666/",
		"192.168.1.5:9000": "http://192.168.1.5:9000/",
		"[::1]:8666":       "http://[::1]:8666/",
		"127.0.0.1:9000":   "http://127.0.0.1:9000/",
		"localhost:9000":   "http://localhost:9000/",
		"[::1]:80":         "http://[::1]:80/",
	} {
		if got := PageAddress(bind); got != want {
			t.Errorf("PageAddress(%q) = %q, want %q", bind, got, want)
		}
	}
}
