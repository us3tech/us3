package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/handler"
	"github.com/us3tech/us3/internal/turbine/library"
)

// cmdCleanup is what the Windows installer runs on uninstall: it takes out
// what turbine registered with the system and leaves the library, the
// configuration and the news server access alone.
func cmdCleanup(args []string) {
	fs := flag.NewFlagSet("cleanup", flag.ExitOnError)
	fs.Parse(args)

	dir, err := library.Dir()
	if err != nil {
		cli.Die("%v", err)
	}
	s := newSystem("", "", i18n.Lang(), "", filepath.Join(dir, "previous-handler"))
	if err := cleanup(s, os.Stdout); err != nil {
		cli.Die("%v", err)
	}
}

// cleanup releases the link handler and switches the Start menu entry and
// start at login off. What is not registered, or cannot exist on this
// system, is no error; a failing step does not stop the others.
func cleanup(s *system, out io.Writer) error {
	var errs []error
	if s.links != nil {
		err := handler.Unregister(s.links, handler.Scheme, s.prevPath)
		switch {
		case err == nil, errors.Is(err, handler.ErrUnsupported):
		case errors.Is(err, handler.ErrNoPredecessor):
			// Nothing more can be done; the user should still hear of it.
			fmt.Fprintln(out, noPredecessorMessage(s.lang))
		default:
			if msg, ok := linksMessage(s.lang, s.libPath, s.prevPath, err); ok {
				err = msg
			}
			errs = append(errs, err)
		}
	}
	if s.autostart != nil {
		if err := s.autostart.Disable(); err != nil {
			errs = append(errs, errors.New(i18n.Tf("Could not remove the start at login entry: %v", err)))
		}
	}
	if s.startMenu != nil {
		if err := s.startMenu.Disable(); err != nil {
			errs = append(errs, errors.New(i18n.Tf("Could not remove the Start menu entry: %v", err)))
		}
	}
	return errors.Join(errs...)
}
