package main

import (
	"flag"
	"fmt"
	"os"

	"time"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/turbine/pool"
	"github.com/us3tech/us3/internal/turbine/stream"
)

func cmdStream(args []string) {
	fs := flag.NewFlagSet("stream", flag.ExitOnError)
	acc := cli.AccessFlags(fs)
	addr := fs.String("addr", ":8080", i18n.T("address for the HTTP server"))
	conns := fs.Int("connections", 8, i18n.T("connections to the news server"))
	fs.Parse(args)
	tok := cli.MustToken(fs.Arg(0))
	acc.Resolve()

	// A pool, not one connection: read-ahead can only overlap fetches if
	// there is more than one connection to overlap them on
	// (docs/spike-readahead.md).
	p := pool.New(acc.DialRead, *conns, 5*time.Minute)
	defer p.Close()

	fmt.Fprint(os.Stderr, i18n.Tf("%s — %s, %d bytes, %d segments\n",
		cli.PageAddress(*addr), stream.MIME(tok.Extension), tok.FileSize, tok.NSeg()))
	if err := stream.Serve(*addr, tok, source.NewPooled(tok, p), *conns); err != nil {
		cli.Die("%v", err)
	}
}
