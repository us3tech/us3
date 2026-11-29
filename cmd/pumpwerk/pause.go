package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// cmdPause and cmdResume reach the running service, as upload does; a
// cron job pauses with them (docs/pumpwerk-header-design.md §1).
func cmdPause(args []string)  { pauseOrResume("pause", args) }
func cmdResume(args []string) { pauseOrResume("resume", args) }

func pauseOrResume(name string, args []string) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	conf := fs.String("c", "", i18n.T("configuration file (for address and token; default: pmpwrk.conf in the user configuration directory)"))
	fs.Parse(args)
	path, _ := confPath(*conf)
	c := clientFrom(path)
	if name == "pause" {
		if err := c.Pause(); err != nil {
			cli.Die("%v", err)
		}
		fmt.Fprintln(os.Stderr, i18n.T("pmpwrk is paused; nothing goes to Usenet until it resumes."))
		return
	}
	if err := c.Resume(); err != nil {
		cli.Die("%v", err)
	}
	fmt.Fprintln(os.Stderr, i18n.T("pmpwrk goes on."))
}
