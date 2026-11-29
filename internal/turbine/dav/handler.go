package dav

import (
	"crypto/subtle"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"

	"golang.org/x/net/webdav"

	"github.com/us3tech/us3/internal/turbine/stream"
)

// Handler serves fs as WebDAV. A non-empty auth ("user:password") is
// required from every request as Basic Auth (docs/webdav-design.md §5.1).
func Handler(fs *FS, auth string) http.Handler {
	h := handler(fs, "")
	if auth != "" {
		h = basicAuth(h, auth)
	}
	return h
}

// Prefixed serves fs under prefix without protection of its own: turbine
// serve puts its own in front, one password for interface and share
// (docs/web-design.md §2.5).
func Prefixed(fs *FS, prefix string) http.Handler { return handler(fs, prefix) }

func handler(fs *FS, prefix string) http.Handler {
	dav := &webdav.Handler{Prefix: prefix, FileSystem: fs, LockSystem: webdav.NewMemLS(), Logger: logFailures}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PROPFIND" && infiniteDepth(r.Header.Get("Depth")) {
			refuseInfiniteDepth(w)
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			// ServeContent would otherwise sniff the first bytes, since .mkv
			// is not in Go's table — a wrong type and a fetch for nothing.
			if ext := path.Ext(r.URL.Path); len(ext) == 4 {
				w.Header().Set("Content-Type", stream.MIME(strings.ToLower(ext[1:])))
			}
		}
		dav.ServeHTTP(w, r)
	})
}

// infiniteDepth reports a PROPFIND that would walk the whole tree: a missing
// Depth header means infinity (RFC 4918 §9.1).
func infiniteDepth(depth string) bool {
	return depth == "" || strings.EqualFold(depth, "infinity")
}

// refuseInfiniteDepth answers as RFC 4918 §9.1 allows. The tree is only as
// deep as the titles make it, and a walk through all of it is a scan no
// client needs — nor one to hand x/net unbounded.
func refuseInfiniteDepth(w http.ResponseWriter) {
	w.Header().Set("Content-Type", `application/xml; charset="utf-8"`)
	w.WriteHeader(http.StatusForbidden)
	io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>`+
		`<D:error xmlns:D="DAV:"><D:propfind-finite-depth/></D:error>`)
}

func basicAuth(next http.Handler, auth string) http.Handler {
	wantUser, wantPass, _ := strings.Cut(auth, ":")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		// Both halves are always compared, so the time taken does not say
		// which one was wrong.
		userOK := subtle.ConstantTimeCompare([]byte(user), []byte(wantUser)) == 1
		passOK := subtle.ConstantTimeCompare([]byte(pass), []byte(wantPass)) == 1
		if !ok || !userOK || !passOK {
			w.Header().Set("WWW-Authenticate", `Basic realm="turbine"`)
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func logFailures(r *http.Request, err error) {
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist):
		// Finder asks for ._* and .DS_Store in every folder it opens.
		slog.Debug("dav_request_failed", "method", r.Method, "path", r.URL.Path, "err", err)
	default:
		slog.Warn("dav_request_failed", "method", r.Method, "path", r.URL.Path, "err", err)
	}
}

// ServeEntry answers GET and HEAD for one entry as the share does — the same
// shelf, the type from the token, ranges — and nothing else of WebDAV
// (docs/playback-design.md §1.3). On an error it has written nothing, so
// the caller still chooses the answer.
func ServeEntry(w http.ResponseWriter, r *http.Request, fs *FS, name string) error {
	f, err := fs.OpenFile(r.Context(), name, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	fi, ok := info.(fileInfo)
	if !ok || fi.dir {
		return &os.PathError{Op: "open", Path: name, Err: os.ErrNotExist}
	}
	// Set before ServeContent, which would otherwise read the first bytes
	// to sniff a type — a network fetch for a HEAD.
	w.Header().Set("Content-Type", stream.MIME(fi.ext))
	http.ServeContent(w, r, fi.name, fi.mod, f)
	return nil
}
