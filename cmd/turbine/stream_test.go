package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/source/sourcetest"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/turbine/pool"
	"github.com/us3tech/us3/internal/turbine/stream"
)

func banner(t *testing.T, files map[string][]byte) string {
	t.Helper()
	i18n.SetLang("en")
	t.Cleanup(func() { i18n.SetLang("") })
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	var tok token.Token
	if files == nil {
		tok = sourcetest.Upload(t, news, sourcetest.Data(1000, 1), "mkv")
	} else {
		tok = sourcetest.UploadV2(t, news, files, nil)
	}
	p := pool.New(news.Dial, 2, time.Minute)
	t.Cleanup(func() { p.Close() })
	h, err := stream.Handler(tok, source.NewPooled(tok, p), 0)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	streamBanner(&out, ":8080", tok, h)
	return out.String()
}

// Replaces the refusal of a folder token: turbine stream now serves one and
// prints addresses a player can open, escaped.
func TestStreamNamesTheFolderAndItsOnlyMediaFile(t *testing.T) {
	out := banner(t, map[string][]byte{
		"Film #1/Der Film.mkv": sourcetest.Data(2000, 2),
		"Film #1/de.srt":       []byte("s"),
	})
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 ||
		!strings.HasPrefix(lines[0], "http://127.0.0.1:8080/ lists the folder") ||
		lines[1] != "http://127.0.0.1:8080/Film%20%231/Der%20Film.mkv plays its media file." {
		t.Errorf("banner:\n%s", out)
	}

	out = banner(t, map[string][]byte{"a.mkv": {1}, "b.mp4": {2}})
	if strings.Count(out, "\n") != 1 || strings.Contains(out, "plays") {
		t.Errorf("two media files, banner:\n%s", out)
	}
}

func TestStreamBannerOfAV1TokenIsUnchanged(t *testing.T) {
	out := banner(t, nil)
	if !strings.HasPrefix(out, "http://127.0.0.1:8080/ — video/x-matroska, 1000 bytes, ") {
		t.Errorf("banner %q", out)
	}
}

// What reaches the user when a folder does not open is a whole sentence,
// not the chain of fragments from sevenz and source.
func TestStreamSaysWhyAFolderDoesNotOpen(t *testing.T) {
	i18n.SetLang("en")
	t.Cleanup(func() { i18n.SetLang("") })
	for _, c := range []struct {
		name  string
		spoil func(news *nntptest.Server, tok token.Token)
		want  string
	}{
		{"directory article missing", func(news *nntptest.Server, tok token.Token) {
			news.Remove(tok.SegmentID(uint64(tok.NSeg()-1), 0))
		}, "The folder cannot be opened: an article of its directory is missing in every generation. It opens again once the upload is repaired."},
		{"server fault", func(news *nntptest.Server, tok token.Token) {
			news.FailAll(true)
		}, "The folder cannot be opened, because its directory could not be fetched: "},
	} {
		news, err := nntptest.Start()
		if err != nil {
			t.Fatal(err)
		}
		tok := sourcetest.UploadV2(t, news, map[string][]byte{"Film.mkv": sourcetest.Data(2000, 3)}, nil)
		c.spoil(news, tok)
		p := pool.New(news.Dial, 2, time.Minute)
		_, err = stream.Handler(tok, source.NewPooled(tok, p), 0)
		p.Close()
		news.Close()
		if err == nil {
			t.Fatalf("%s: the folder opened", c.name)
		}
		if got := openFailure(tok, err); !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
