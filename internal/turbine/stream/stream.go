// Package stream serves a US3 file over HTTP with range requests. That's the
// path for players that can open a URL (VLC, Infuse) — the alternative to
// mounting via FUSE, and the only one that needs no kernel module.
package stream

import (
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/zipaes"
)

// MIME maps the token's three-letter extension to a media type. If nothing
// matches, it falls back to the generic type — the player then decides for
// itself from the content.
func MIME(ext string) string {
	switch ext {
	case "mkv":
		return "video/x-matroska"
	case "mp4":
		return "video/mp4"
	case "avi":
		return "video/x-msvideo"
	case "mov":
		return "video/quicktime"
	case "m4v":
		return "video/x-m4v"
	case "mpg":
		return "video/mpeg"
	case "mts":
		return "video/mp2t"
	case "wmv":
		return "video/x-ms-wmv"
	}
	return "application/octet-stream"
}

// Handler serves the decrypted video as a range-capable HTTP handler.
// http.ServeContent handles Range, If-Range and 206 itself; the reader only
// fetches the segments the range actually touches (Spec §8). depth is how
// far it reads ahead, and belongs to the width of the pool behind src: on a
// single connection read-ahead buys nothing (docs/spike-readahead.md).
func Handler(tok token.Token, src *source.Source, depth int) (http.Handler, error) {
	l, err := zipaes.NewLayout(tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
	if err != nil {
		return nil, err
	}
	mime := MIME(tok.Extension)
	name := "stream." + tok.Extension

	// SegmentFunc is created once, not on every fetch — otherwise every
	// segment would allocate a new closure.
	r := zipaes.NewReader(l, tok.BlockLen(), src.SegmentFunc())
	// Spec §8.1: streaming fills a definitive loss; fetch and the export do
	// not, and they never call this.
	r.FillMissing(source.IsMissing, zipaes.DefaultMaxRun)
	// One gap, one line: a filled segment never enters the reader's cache,
	// so a player retrying the range asks for it dozens of times over
	// (docs/spike-fehlstellen.md). Concurrent reads share the set. Reported
	// from OnFill, not from the fetch: a prefetch that misses serves nobody.
	var (
		mu     sync.Mutex
		logged = map[int]bool{}
	)
	r.OnFill(func(i int) {
		mu.Lock()
		first := !logged[i]
		logged[i] = true
		mu.Unlock()
		if first {
			slog.Warn("segment_missing_filled", "entry", name, "segment", i)
		}
	})
	r.ReadAhead(depth)

	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", mime)
		http.ServeContent(w, req, name, time.Time{}, r.SectionReader())
	}), nil
}

// Serve attaches the handler to an address and blocks there.
func Serve(addr string, tok token.Token, src *source.Source, depth int) error {
	h, err := Handler(tok, src, depth)
	if err != nil {
		return err
	}
	return http.ListenAndServe(addr, h)
}
