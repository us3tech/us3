//go:build linux

package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/mount"
	"github.com/us3tech/us3/internal/turbine/shelf"
)

func cmdMount(args []string) {
	fs := flag.NewFlagSet("mount", flag.ExitOnError)
	c := addCommon(fs)
	fs.Parse(args)
	if fs.NArg() != 1 {
		cli.Die("%s", i18n.T("Give exactly one folder to mount the library on."))
	}
	dir := fs.Arg(0)

	acc, lib, p := c.open()
	defer p.Close()

	stop := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() { <-sig; close(stop) }()

	fmt.Fprint(os.Stderr, i18n.Tf("Mounting library %s on %s.\n", c.libPath, dir))
	sh := shelf.New(lib, shelf.Pooled(p, acc.Connections))
	if err := mount.Serve(dir, sh, stop); err != nil {
		cli.Die("%v", err)
	}
}
