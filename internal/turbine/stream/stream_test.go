package stream

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/source/sourcetest"
	"github.com/us3tech/us3/internal/turbine/pool"
)

// Every extension the writer maps to (token.ExtensionOf) needs its media type,
// or a mapped upload reaches the player as application/octet-stream.
func TestMIMEKnowsTheMappedExtensions(t *testing.T) {
	for ext, want := range map[string]string{
		"mkv": "video/x-matroska",
		"mp4": "video/mp4",
		"m4v": "video/x-m4v",
		"mov": "video/quicktime",
		"avi": "video/x-msvideo",
		"mpg": "video/mpeg",
		"mts": "video/mp2t",
		"wmv": "video/x-ms-wmv",
		"xyz": "application/octet-stream",
	} {
		if got := MIME(ext); got != want {
			t.Errorf("MIME(%q) = %q, want %q", ext, got, want)
		}
	}
}

// Spec §8.6: the HTTP path reads ahead too — but only once it has a pool to
// read ahead into (docs/spike-readahead.md).
func TestHandlerPullsTheFollowingSegmentsIn(t *testing.T) {
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer news.Close()

	data := sourcetest.Data(700_000, 1)
	tok := sourcetest.Upload(t, news, data, "mkv")

	p := pool.New(news.Dial, 4, time.Minute)
	defer p.Close()

	h, err := Handler(tok, source.NewPooled(tok, p), 4)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	req, _ := http.NewRequest("GET", srv.URL+"/", nil)
	req.Header.Set("Range", "bytes=0-99")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.ReadAll(resp.Body)
	resp.Body.Close()

	deadline := time.Now().Add(3 * time.Second)
	for distinct(news.Fetched()) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := distinct(news.Fetched()); n < 2 {
		t.Errorf("a 100-byte read asked for %d segment(s); read-ahead should pull in more", n)
	}
}

func distinct(ids []string) int {
	seen := map[string]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	return len(seen)
}
