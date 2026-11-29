package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/desktop"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/handler"
	"github.com/us3tech/us3/internal/turbine/library"
)

func cmdOpen(args []string) {
	fs := flag.NewFlagSet("open", flag.ExitOnError)
	libPath := fs.String("library", "", i18n.T("library file (default: in the user configuration directory)"))
	fs.Parse(args)
	if fs.NArg() != 1 {
		usage()
	}
	dir, err := library.Dir()
	if err != nil {
		cli.Die("%v", err)
	}
	if *libPath == "" {
		*libPath = filepath.Join(dir, "library")
	}
	sys, err := handler.Native()
	if err != nil {
		cli.Die("%v", err)
	}
	sys = registeringNotifier{System: sys, register: func() error { return desktop.Register(appID, dir) }}
	os.Exit(openLink(fs.Arg(0), *libPath, filepath.Join(dir, "previous-handler"), sys, os.Stderr))
}

// openLink takes one clicked link (docs/webdav-design.md §7). It starts no
// server and talks to none: the library file is the only contact with
// turbine dav.
func openLink(raw, libPath, prevPath string, sys handler.System, stderr io.Writer) int {
	l, err := library.ParseLink(raw)
	switch {
	case err == nil:
		got, added, err := library.Append(libPath, l)
		switch {
		case err != nil:
			return report(sys, stderr, i18n.Tf("%s could not be added to the library: %v", l.Title, err), 1)
		case !added:
			return report(sys, stderr, i18n.Tf("%s is already in the library.", got.Title), 0)
		}
		return report(sys, stderr, i18n.Tf("%s is in the library now.", got.Title), 0)

	case library.IsForeign(err):
		prev, err := handler.LoadPrevious(prevPath)
		if err != nil {
			return report(sys, stderr, i18n.Tf("The handler before turbine could not be read: %v", err), 1)
		}
		if prev == "" {
			return report(sys, stderr, i18n.T("This is a classic nzblnk: link, and no program opened those before turbine."), 1)
		}
		if sys.Own(prev) {
			return report(sys, stderr, i18n.Tf("%s names turbine itself as the program before turbine, so classic nzblnk: links cannot be passed on. Correct or remove the file.", prevPath), 1)
		}
		// Unchanged, and without a notice: the other program speaks for
		// itself.
		if err := sys.Forward(prev, raw); err != nil {
			// A classic link can carry p=<password>, and the handler's
			// program may have printed the link into the error.
			hidden := strings.ReplaceAll(err.Error(), raw, "…")
			return report(sys, stderr, i18n.Tf("The link could not be passed on to %s: %v", prev, hidden), 1)
		}
		return 0
	}
	return report(sys, stderr, i18n.Tf("turbine cannot use this link: %v", err), 1)
}

// report shows msg as a notification and writes it to stderr as well:
// where there is no desktop — DSM, an SSH session — it lands in a log
// instead of nowhere.
func report(sys handler.System, stderr io.Writer, msg string, code int) int {
	fmt.Fprintln(stderr, msg)
	if err := sys.Notify("turbine", msg); err != nil && !errors.Is(err, handler.ErrUnsupported) {
		fmt.Fprintln(stderr, i18n.Tf("The notification could not be shown: %v", err))
	}
	return code
}
