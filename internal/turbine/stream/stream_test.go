package stream

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/source/sourcetest"
	"github.com/us3tech/us3/internal/shared/token"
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

func get(t *testing.T, url, rng string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

type folderFixture struct {
	news  *nntptest.Server
	tok   token.Token
	files map[string][]byte
	h     http.Handler
	url   string
}

func newFolder(t *testing.T, files map[string][]byte, dirs []string) *folderFixture {
	t.Helper()
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	tok := sourcetest.UploadV2(t, news, files, dirs)
	p := pool.New(news.Dial, 4, time.Minute)
	t.Cleanup(func() { p.Close() })
	h, err := Handler(tok, source.NewPooled(tok, p), 0)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &folderFixture{news: news, tok: tok, files: files, h: h, url: srv.URL}
}

// Spec §13.8: a version 2 token is offered as a folder. Names are chosen by
// whoever uploaded, so the list escapes them, and a file named index.html is
// a file like any other, not a page that replaces the list.
func TestStreamV2ServesAListAndRanges(t *testing.T) {
	files := map[string][]byte{
		"Film.mkv":                  sourcetest.Data(400_000, 1),
		"Subs/de.srt":               []byte("1\n00:00:01,000 --> 00:00:02,000\nHallo\n"),
		"index.html":                []byte("<script>alert(1)</script>"),
		`Tom & "Jerry" <b>.txt`:     []byte("x"),
		"Grüße/Fünf Prozent #1.nfo": []byte("nfo"),
	}
	f := newFolder(t, files, []string{"Empty"})

	resp, body := get(t, f.url+"/", "")
	list := string(body)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("list: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	for _, want := range []string{
		`href="/Film.mkv"`, `href="/Subs/"`, `href="/Empty/"`, `href="/index.html"`,
		`href="/Gr%C3%BC%C3%9Fe/"`,
		`Tom &amp; &#34;Jerry&#34; &lt;b&gt;.txt`,
	} {
		if !strings.Contains(list, want) {
			t.Errorf("list lacks %s:\n%s", want, list)
		}
	}
	if strings.Contains(list, "<script>") || strings.Contains(list, "<b>") {
		t.Errorf("list carries unescaped markup:\n%s", list)
	}

	resp, body = get(t, f.url+"/Gr%C3%BC%C3%9Fe/", "")
	if resp.StatusCode != 200 || !strings.Contains(string(body), `href="/Gr%C3%BC%C3%9Fe/F%C3%BCnf%20Prozent%20%231.nfo"`) {
		t.Errorf("subfolder: %d\n%s", resp.StatusCode, body)
	}

	resp, body = get(t, f.url+"/Film.mkv", "bytes=1000-1999")
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, files["Film.mkv"][1000:2000]) {
		t.Errorf("range: %d, %d bytes, equal %v", resp.StatusCode, len(body), bytes.Equal(body, files["Film.mkv"][1000:2000]))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "video/x-matroska" {
		t.Errorf("Content-Type %q", ct)
	}
	if cr := resp.Header.Get("Content-Range"); cr != "bytes 1000-1999/400000" {
		t.Errorf("Content-Range %q", cr)
	}

	resp, body = get(t, f.url+"/index.html", "")
	if resp.StatusCode != 200 || !bytes.Equal(body, files["index.html"]) {
		t.Errorf("index.html: %d %q", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("index.html served as %q; only the media types are named", ct)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("no nosniff: a browser could render the file as a page")
	}

	resp, body = get(t, f.url+"/Subs/de.srt", "")
	if resp.StatusCode != 200 || !bytes.Equal(body, files["Subs/de.srt"]) {
		t.Errorf("de.srt: %d %q", resp.StatusCode, body)
	}

	for _, c := range []struct {
		method, path string
		status       int
		body         string // a substring the body must hold, "" for none
		length       string // the Content-Length, "" when not checked
	}{
		{"GET", "/Empty/", 200, "<ul>", ""},
		{"GET", "/Empty", 200, "<h1>/Empty/</h1>", ""},
		{"HEAD", "/Film.mkv", 200, "", "400000"},
		{"GET", "/Film.mkv/", 404, "", ""},
		{"GET", "/missing.mkv", 404, "", ""},
		{"GET", "/Subs/de.srt/x", 404, "", ""},
		{"GET", "/../Film.mkv", 404, "", ""},
		{"GET", "/%2F..%2FFilm.mkv", 404, "", ""},
		{"GET", "/Subs%2F..%2FFilm.mkv", 404, "", ""},
		{"POST", "/Film.mkv", 405, "", ""},
		{"POST", "/", 405, "", ""},
	} {
		req, _ := http.NewRequest(c.method, f.url+c.path, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != c.status || !strings.Contains(string(body), c.body) {
			t.Errorf("%s %s: %d, want %d with %q:\n%s", c.method, c.path, resp.StatusCode, c.status, c.body, body)
		}
		if c.length != "" && resp.Header.Get("Content-Length") != c.length {
			t.Errorf("%s %s: Content-Length %q, want %s", c.method, c.path, resp.Header.Get("Content-Length"), c.length)
		}
		if c.method == "HEAD" && len(body) != 0 {
			t.Errorf("HEAD %s sent %d bytes of body", c.path, len(body))
		}
	}
	if resp, body := get(t, f.url+"/Empty/", ""); strings.Count(string(body), "<li>") != 1 || resp.StatusCode != 200 {
		t.Errorf("the empty folder lists more than its way up:\n%s", body)
	}
}

// Spec §13.9: a lost data segment is filled as in version 1. Segment 0
// carries the start header, which is never filled; without it the folder
// does not open.
func TestStreamV2FillsDataButNotTheDirectory(t *testing.T) {
	files := map[string][]byte{"Film.mkv": sourcetest.Data(400_000, 2)}
	f := newFolder(t, files, nil)
	f.news.Remove(f.tok.SegmentID(1, 0))
	resp, body := get(t, f.url+"/Film.mkv", "")
	if resp.StatusCode != 200 || len(body) != len(files["Film.mkv"]) || bytes.Equal(body, files["Film.mkv"]) {
		t.Errorf("with segment 1 gone: %d, %d bytes; want the whole length with a filled gap", resp.StatusCode, len(body))
	}

	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer news.Close()
	tok := sourcetest.UploadV2(t, news, files, nil)
	news.Remove(tok.SegmentID(0, 0))
	p := pool.New(news.Dial, 2, time.Minute)
	defer p.Close()
	if _, err := Handler(tok, source.NewPooled(tok, p), 0); err == nil {
		t.Error("the folder opened without segment 0")
	}
}

// Version 1 serves the one file under every path, as before.
func TestStreamV1IsUnchanged(t *testing.T) {
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer news.Close()
	data := sourcetest.Data(300_000, 3)
	tok := sourcetest.Upload(t, news, data, "mp4")
	p := pool.New(news.Dial, 2, time.Minute)
	defer p.Close()
	h, err := Handler(tok, source.NewPooled(tok, p), 0)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	for _, p := range []string{"/", "/anything.mkv"} {
		resp, body := get(t, srv.URL+p, "bytes=100-199")
		if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, data[100:200]) {
			t.Errorf("%s: %d, equal %v", p, resp.StatusCode, bytes.Equal(body, data[100:200]))
		}
		if ct := resp.Header.Get("Content-Type"); ct != "video/mp4" {
			t.Errorf("%s: Content-Type %q", p, ct)
		}
	}
	if _, ok := h.(*Folder); ok {
		t.Error("a version 1 handler is a folder")
	}
}

func TestOnlyMediaFileIsFoundAnywhere(t *testing.T) {
	f := newFolder(t, map[string][]byte{
		"Season/Episode 1.MKV": sourcetest.Data(1000, 4),
		"Season/notes.txt":     []byte("n"),
		"cover.jpg":            []byte("j"),
	}, nil)
	folder := f.h.(*Folder)
	if p, ok := folder.Media(); !ok || p != "Season/Episode 1.MKV" {
		t.Errorf("Media = %q, %v", p, ok)
	}
	if got := URLPath("Season/Episode 1.MKV"); got != "/Season/Episode%201.MKV" {
		t.Errorf("URLPath = %q", got)
	}

	two := newFolder(t, map[string][]byte{"a.mkv": {1}, "b/c.mp4": {2}}, nil)
	if p, ok := two.h.(*Folder).Media(); ok {
		t.Errorf("two media files gave %q", p)
	}
}

func TestFileHeadersNameOnlyMediaTypes(t *testing.T) {
	for name, want := range map[string]string{
		"Film.mkv":        "video/x-matroska",
		"Season/Ep 1.MP4": "video/mp4",
		"stream.wmv":      "video/x-ms-wmv",
		"index.html":      "application/octet-stream",
		"x.shtml":         "application/octet-stream",
		"b.xhtml":         "application/octet-stream",
		"d.js":            "application/octet-stream",
		"a.svg":           "application/octet-stream",
		"page":            "application/octet-stream",
		"":                "application/octet-stream",
	} {
		h := http.Header{}
		FileHeaders(h, name)
		if got := h.Get("Content-Type"); got != want {
			t.Errorf("%q: Content-Type %q, want %q", name, got, want)
		}
		csp := ""
		if want == "application/octet-stream" {
			csp = "sandbox"
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != csp {
			t.Errorf("%q: headers %v", name, h)
		}
	}
}

// What an uploader puts in a folder is served as bytes, never as a page or
// a script a browser would run (docs/webdav-design.md §5); a HEAD needs no
// segment to say so.
func TestStreamServesNoPageFromAFolder(t *testing.T) {
	page := []byte("<!DOCTYPE html><html><body><script>alert(1)</script></body></html>")
	files := map[string][]byte{
		"index.html": page,
		"x.shtml":    page,
		"b.xhtml":    page,
		"d.js":       []byte("alert(1)"),
		"a.svg":      []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"page":       append(append([]byte{}, page...), bytes.Repeat([]byte(" "), 300_000)...),
		"filler.bin": sourcetest.Data(200_000, 9),
		"Clip.MKV":   sourcetest.Data(20_000, 8),
	}
	f := newFolder(t, files, nil)
	for name, data := range files {
		want, csp := "application/octet-stream", "sandbox"
		if name == "Clip.MKV" {
			want, csp = "video/x-matroska", ""
		}
		for _, method := range []string{"GET", "HEAD"} {
			before := len(f.news.Fetched())
			req, _ := http.NewRequest(method, f.url+URLPath(name), nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != 200 || method == "GET" && !bytes.Equal(body, data) {
				t.Errorf("%s %s: %d, %d bytes", method, name, resp.StatusCode, len(body))
			}
			h := resp.Header
			if h.Get("Content-Type") != want || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != csp {
				t.Errorf("%s %s: Content-Type %q, nosniff %q, CSP %q; want %q, nosniff, %q", method, name,
					h.Get("Content-Type"), h.Get("X-Content-Type-Options"), h.Get("Content-Security-Policy"), want, csp)
			}
			if method == "HEAD" && name == "page" {
				if n := len(f.news.Fetched()) - before; n != 0 {
					t.Errorf("HEAD page fetched %d articles, want none", n)
				}
			}
		}
	}
}

func TestStreamV1GainsNosniff(t *testing.T) {
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer news.Close()
	tok := sourcetest.Upload(t, news, sourcetest.Data(50_000, 3), "mkv")
	p := pool.New(news.Dial, 2, time.Minute)
	defer p.Close()
	h, err := Handler(tok, source.NewPooled(tok, p), 0)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, _ := get(t, srv.URL+"/index.html", "bytes=0-9")
	if ct := resp.Header.Get("Content-Type"); ct != "video/x-matroska" {
		t.Errorf("Content-Type %q", ct)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers %v", resp.Header)
	}
}
