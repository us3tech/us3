package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/pool"
)

// common is what dav and mount share: where the files are, how to reach the
// news server, and the pool that does it.
type common struct {
	libPath, accessPath string
	flags               library.Access
}

func addCommon(fs *flag.FlagSet) *common {
	c := &common{}
	fs.StringVar(&c.libPath, "library", "", i18n.T("library file (default: in the user configuration directory)"))
	fs.StringVar(&c.accessPath, "access", "", i18n.T("access file (default: in the user configuration directory)"))
	fs.StringVar(&c.flags.Host, "host", "", i18n.T("news server to read from"))
	fs.IntVar(&c.flags.Port, "port", 0, i18n.T("port"))
	fs.IntVar(&c.flags.Connections, "connections", 0, i18n.T("connections to the news server"))
	return c
}

// paths fills in the default files and returns the directory they live in.
func (c *common) paths() string {
	dir, err := library.Dir()
	if err != nil {
		cli.Die("%v", err)
	}
	if c.libPath == "" {
		c.libPath = filepath.Join(dir, "library")
	}
	if c.accessPath == "" {
		c.accessPath = filepath.Join(dir, "access")
	}
	return dir
}

// access returns the file alone and what this run dials with: the file
// under the environment under the flags (docs/webdav-design.md §4).
func (c *common) access() (file, effective library.Access) {
	c.paths()
	file, err := library.LoadAccess(c.accessPath)
	if err != nil {
		cli.Die(i18n.T("access file: %v"), err)
	}
	effective = resolveAccess(file, envAccess(os.Getenv), c.flags)
	if err := checkAccess(effective); err != nil {
		cli.Die("%v", err)
	}
	return file, effective
}

// open dials nothing: the pool builds connections on its first loan.
func (c *common) open() (library.Access, *library.Library, *pool.Pool) {
	_, acc := c.access()
	if acc.Host == "" {
		fmt.Fprintln(os.Stderr, i18n.T("no news server set — run turbine login or give -host"))
	} else if acc.User == "" {
		fmt.Fprintln(os.Stderr, i18n.T("no news server credentials — run turbine login"))
	}
	news := cli.Access{ReadHost: acc.Host, Port: acc.Port, User: acc.User, Pass: acc.Pass, Plain: acc.Plain}
	p := pool.New(news.DialRead, acc.Connections, 5*time.Minute)

	lib := library.Open(c.libPath)
	problems, err := lib.Refresh()
	if err != nil {
		cli.Die("%v", err)
	}
	for _, pr := range problems {
		fmt.Fprintln(os.Stderr, pr)
	}
	return acc, lib, p
}
