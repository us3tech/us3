package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/dav"
)

func cmdDav(args []string) {
	fs := flag.NewFlagSet("dav", flag.ExitOnError)
	addr := fs.String("addr", "localhost:8080", i18n.T("address for the WebDAV server"))
	c := addCommon(fs)
	fs.StringVar(&c.flags.Auth, "auth", "", i18n.T("user:password the WebDAV clients must send"))
	fs.Parse(args)

	// No Close: turbine dav only ever ends through os.Exit.
	acc, lib, p := c.open()

	// Every token in the library is readable through the share, and a
	// token yields the password (docs/webdav-design.md §5.1).
	if needsAuth(*addr) && acc.Auth == "" {
		cli.Die(i18n.T("%s can be reached from the network — set -auth user:password or Auth in the access file"), *addr)
	}

	fmt.Fprint(os.Stderr, i18n.Tf("WebDAV on %s — library %s\n", cli.PageAddress(*addr), c.libPath))
	srv := &http.Server{
		Addr:    *addr,
		Handler: dav.Handler(dav.NewFS(lib, dav.Pooled(p, acc.Connections)), acc.Auth),
		// No WriteTimeout: a video stream runs for as long as the film.
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		cli.Die("%v", err)
	}
}
