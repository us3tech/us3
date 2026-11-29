package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/api"
	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// cmdUpload hands the file to the service instead of posting itself. That's
// the only way to keep track of how many connections to the server are open
// (docs/daemon-analysis.md §8).
func cmdUpload(args []string) {
	fs := flag.NewFlagSet("upload", flag.ExitOnError)
	conf := fs.String("c", "", i18n.T("configuration file (for address and token; default: pmpwrk.conf in the user configuration directory)"))
	wait := fs.Bool("w", true, i18n.T("wait for the end and show progress"))
	fs.Parse(args)
	if fs.NArg() != 1 {
		cli.Die("%s", i18n.T("give exactly one file"))
	}

	path, _ := confPath(*conf)
	c := clientFrom(path)
	a, err := c.Enqueue(fs.Arg(0))
	if err != nil {
		cli.Die("%v", err)
	}
	fmt.Fprint(os.Stderr, i18n.Tf("job %s enqueued\n", a.ID))
	if !*wait {
		return
	}

	for {
		time.Sleep(time.Second)
		got, err := c.Job(a.ID)
		if err != nil {
			cli.Die("%v", err)
		}
		switch got.Status {
		case state.Done:
			fmt.Fprint(os.Stderr, i18n.Tf("\rdone: %d segments, %d PAR2 articles%s\n",
				got.SegmentsDone, got.PAR2Done, strings.Repeat(" ", 20)))
			fmt.Println(got.Token)
			return
		case state.Failed, state.Rejected, state.Stopped:
			if got.Token != "" {
				// Without the token, the already-posted articles would be unfindable.
				fmt.Fprint(os.Stderr, i18n.Tf("token of the started upload: %s\n", got.Token))
			}
			cli.Die("%s: %s", got.Status, got.Error)
		}
		total := got.NSeg + got.NPar2
		done := got.SegmentsDone + got.PAR2Done
		if st, err := c.Status(); err == nil && st.Paused {
			fmt.Fprint(os.Stderr, i18n.Tf("\rpaused  %d/%d   ", done, total))
			continue
		}
		if total > 0 {
			fmt.Fprint(os.Stderr, i18n.Tf("\r%s  %d/%d (%d %%)   ",
				got.Status, done, total, done*100/total))
		} else {
			fmt.Fprint(os.Stderr, i18n.Tf("\r%s …   ", got.Status))
		}
	}
}

// clientFrom reads the address and token from the same file the service
// uses. Whoever can read the file can do anything anyway.
func clientFrom(conf string) *api.Client {
	cfg, _, err := config.Load(conf)
	if err != nil {
		cli.Die(i18n.T("%v — without the configuration neither address nor token is known"), err)
	}
	if cfg.Api.Token == "" {
		cli.Die(i18n.T("Api.Token is missing in %s"), conf)
	}
	return api.NewClient(strings.TrimSuffix(cli.PageAddress(cfg.Api.Bind), "/"), cfg.Api.Token)
}
