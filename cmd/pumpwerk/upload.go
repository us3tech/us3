package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/api"
	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nzblnk"
	"github.com/us3tech/us3/internal/shared/token"
)

// cmdUpload hands the file or folder to the service instead of posting
// itself. That's the only way to keep track of how many connections to the
// server are open (docs/daemon-analysis.md §8).
func cmdUpload(args []string) {
	fs := flag.NewFlagSet("upload", flag.ExitOnError)
	conf := fs.String("c", "", i18n.T("configuration file (for address and token; default: pmpwrk.conf in the user configuration directory)"))
	wait := fs.Bool("w", true, i18n.T("wait for the end and show progress"))
	fs.Parse(args)
	if fs.NArg() != 1 {
		cli.Die("%s", i18n.T("give exactly one file or folder"))
	}

	path, _ := confPath(*conf)
	if err := uploadVia(clientFrom(path), fs.Arg(0), *wait, os.Stdout, os.Stderr); err != nil {
		cli.Die("%v", err)
	}
}

// queueService is what pmpwrk upload needs of the service.
type queueService interface {
	Enqueue(source string) (*state.Job, error)
	Job(id string) (*api.JobWithProgress, error)
	Status() (*daemon.Status, error)
}

// uploadVia enqueues source and, with wait, follows the job to its end: the
// token alone on out, for scripts, and everything else on msgs.
func uploadVia(c queueService, source string, wait bool, out, msgs io.Writer) error {
	a, err := c.Enqueue(source)
	if err != nil {
		return err
	}
	fmt.Fprint(msgs, i18n.Tf("job %s enqueued\n", a.ID))
	if !wait {
		return nil
	}

	for {
		time.Sleep(time.Second)
		got, err := c.Job(a.ID)
		if err != nil {
			return err
		}
		switch got.Status {
		case state.Done:
			fmt.Fprint(msgs, i18n.Tf("\rdone: %d segments, %d PAR2 articles%s\n",
				got.SegmentsDone, got.PAR2Done, strings.Repeat(" ", 20)))
			if tok, err := token.ParseToken(got.Token); err == nil {
				fmt.Fprint(msgs, i18n.Tf("nzblnk link: %s\n", nzblnk.Link{Title: daemon.LinkTitle(&got.Job), Token: tok}))
			}
			fmt.Fprintln(out, got.Token)
			return nil
		case state.Failed, state.Rejected, state.Stopped:
			if got.Token != "" {
				// Without the token, the already-posted articles would be unfindable.
				fmt.Fprint(msgs, i18n.Tf("token of the started upload: %s\n", got.Token))
			}
			return fmt.Errorf("%s: %s", got.Status, got.Error)
		}
		total := got.NSeg + got.NPar2
		done := got.SegmentsDone + got.PAR2Done
		if st, err := c.Status(); err == nil && st.Paused {
			fmt.Fprint(msgs, i18n.Tf("\rpaused  %d/%d   ", done, total))
			continue
		}
		if total > 0 {
			fmt.Fprint(msgs, i18n.Tf("\r%s  %d/%d (%d %%)   ",
				got.Status, done, total, done*100/total))
		} else {
			fmt.Fprint(msgs, i18n.Tf("\r%s …   ", got.Status))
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
