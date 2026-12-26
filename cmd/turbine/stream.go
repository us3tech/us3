package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/turbine/pool"
	"github.com/us3tech/us3/internal/turbine/stream"
)

func cmdStream(args []string) {
	fs := flag.NewFlagSet("stream", flag.ExitOnError)
	acc := cli.AccessFlags(fs)
	addr := fs.String("addr", "localhost:8080", i18n.T("address for the HTTP server"))
	conns := fs.Int("connections", 8, i18n.T("connections to the news server"))
	fs.Parse(args)
	tok := cli.MustToken(fs.Arg(0))
	acc.Resolve()

	// A pool, not one connection: read-ahead can only overlap fetches if
	// there is more than one connection to overlap them on
	// (docs/spike-readahead.md).
	p := pool.New(acc.DialRead, *conns, 5*time.Minute)
	defer p.Close()

	h, err := stream.Handler(tok, source.NewPooled(tok, p), *conns)
	if err != nil {
		cli.Die("%s", openFailure(tok, err))
	}
	streamBanner(os.Stderr, *addr, tok, h)
	if err := http.ListenAndServe(*addr, h); err != nil {
		cli.Die("%v", err)
	}
}

// openFailure turns what opening a token returned into a whole sentence.
// The errors from sevenz and source are fragments, and source.ErrMissing
// is not translated at all.
func openFailure(tok token.Token, err error) string {
	if tok.Version != 2 {
		return err.Error()
	}
	switch {
	case source.IsMissing(err):
		return i18n.T("The folder cannot be opened: an article of its directory is missing in every generation. It opens again once the upload is repaired.")
	case errors.Is(err, sevenz.ErrNotThisArchive):
		return i18n.T("The folder cannot be opened: its directory is damaged, or the token belongs to another upload.")
	}
	return i18n.Tf("The folder cannot be opened, because its directory could not be fetched: %v", err)
}

// streamBanner tells where to point a player. A folder gets its list and,
// when it holds exactly one media file, that file's address too: most
// uploads are one film with subtitles beside it.
func streamBanner(w io.Writer, addr string, tok token.Token, h http.Handler) {
	page := cli.PageAddress(addr)
	f, ok := h.(*stream.Folder)
	if !ok {
		fmt.Fprint(w, i18n.Tf("%s — %s, %d bytes, %d segments\n",
			page, stream.MIME(tok.Extension), tok.FileSize, tok.NSeg()))
		return
	}
	base := strings.TrimSuffix(page, "/")
	fmt.Fprintln(w, i18n.Tf("%s lists the folder (%d bytes, %d segments).", page, tok.StreamSize(), tok.NSeg()))
	if m, ok := f.Media(); ok {
		fmt.Fprintln(w, i18n.Tf("%s plays its media file.", base+stream.URLPath(m)))
	}
}
