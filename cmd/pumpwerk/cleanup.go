package main

import (
	"errors"
	"flag"
	"runtime"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/desktop"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// cmdCleanup is what the Windows installer runs on uninstall: it takes out
// the start at login entry pmpwrk wrote and leaves the configuration, the
// queue and the news server access alone.
func cmdCleanup(args []string) {
	fs := flag.NewFlagSet("cleanup", flag.ExitOnError)
	fs.Parse(args)

	var sw desktop.Switch
	if autostartSupported(runtime.GOOS) {
		s, err := desktop.Autostart("pmpwrk", "us3.pmpwrk")
		if err != nil && !errors.Is(err, desktop.ErrUnsupported) {
			cli.Die("%v", err)
		}
		if err == nil {
			sw = s
		}
	}
	if err := cleanup(sw); err != nil {
		cli.Die("%v", err)
	}
}

// cleanup switches start at login off; a nil switch, or an entry that is
// not there, is nothing to do.
func cleanup(sw desktop.Switch) error {
	if sw == nil {
		return nil
	}
	if err := sw.Disable(); err != nil {
		return errors.New(i18n.Tf("Could not remove the start at login entry: %v", err))
	}
	return nil
}
