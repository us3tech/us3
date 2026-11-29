package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/handler"
	"github.com/us3tech/us3/internal/turbine/library"
)

func cmdRegister(args []string) {
	fs := flag.NewFlagSet("register", flag.ExitOnError)
	libPath := fs.String("library", "", i18n.T("library file turbine open writes to (default: in the user configuration directory)"))
	fs.Parse(args)

	dir, err := library.Dir()
	if err != nil {
		cli.Die("%v", err)
	}
	self, err := os.Executable()
	if err != nil {
		cli.Die("%v", err)
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	sys, err := handler.Native()
	if err != nil {
		cli.Die("%v", err)
	}
	if err := register(sys, self, i18n.Lang(), runtime.GOOS, *libPath, filepath.Join(dir, "previous-handler"), os.Stdout); err != nil {
		cli.Die("%v", err)
	}
}

func register(sys handler.System, self, lang, goos, libPath, prevPath string, out io.Writer) error {
	command, err := handlerCommand(self, lang, goos, libPath)
	if msg, ok := linksMessage(lang, libPath, prevPath, err); ok {
		return msg
	}
	if err != nil {
		return err
	}
	prev, err := handler.Register(sys, handler.Scheme, command, prevPath, lang)
	if msg, ok := linksMessage(lang, libPath, prevPath, err); ok {
		return msg
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.T("turbine now opens nzblnk: links."))
	if prev == "" {
		fmt.Fprintln(out, i18n.T("No program opened classic nzblnk: links before, so they have nowhere to go."))
	} else {
		fmt.Fprintln(out, i18n.Tf("Classic nzblnk: links go on to %s.", prev))
	}
	return nil
}

// errGoRun: English on purpose, like handler's sentinels — linksMessage
// words it in the reader's language.
var errGoRun = errors.New("turbine register run through go run")

// linksMessage words the errors of handlerCommand and
// handler.Register/Unregister that have a sentence of their own, in lang,
// the same way for `register` and for the settings page's links switch
// (system.go). ok is false for anything else — a raw error the caller
// passes on or wraps.
func linksMessage(lang, libPath, prevPath string, err error) (msg error, ok bool) {
	var refused handler.RefusedError
	switch {
	case err == nil:
		return nil, false
	case errors.Is(err, handler.ErrUnsupported):
		return noDesktopMessage(lang, libPath, prevPath), true
	case errors.Is(err, errGoRun):
		return errors.New(i18n.TIn(lang, "Run turbine register from the built binary, not through go run.")), true
	case errors.As(err, &refused):
		return errors.New(i18n.TfIn(lang, "LaunchServices refused the handler with status %s.", refused.Status)), true
	case handler.IsSentence(err):
		return err, true
	}
	return nil, false
}

// noDesktopMessage names the library the link would otherwise have to go
// into by hand.
func noDesktopMessage(lang, libPath, prevPath string) error {
	shown := libPath
	if shown == "" {
		shown = filepath.Join(filepath.Dir(prevPath), "library")
	}
	return errors.New(i18n.TfIn(lang, "This system has no desktop to register with. Add links to %s by hand.", shown))
}

// handlerCommand is what the system runs on a click, with the link after
// its last argument.
func handlerCommand(self, lang, goos, libPath string) ([]string, error) {
	// go run builds into a directory that is gone after the run.
	if strings.Contains(self, "go-build") {
		return nil, errGoRun
	}
	var command []string
	// do shell script starts without locale variables; the notice should
	// come in the language turbine was registered in.
	if goos == "darwin" {
		command = append(command, "/usr/bin/env", "US3_LANG="+lang)
	}
	command = append(command, self, "open")
	if libPath != "" {
		abs, err := filepath.Abs(libPath)
		if err != nil {
			return nil, err
		}
		command = append(command, "-library", abs)
	}
	return command, nil
}
