package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/library"
)

func cmdLogin(args []string) {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	fs.Parse(args)
	dir, err := library.Dir()
	if err != nil {
		cli.Die("%v", err)
	}
	path := filepath.Join(dir, "access")
	if err := login(os.Stdin, os.Stderr, readSecret, path); err != nil {
		cli.Die("%v", err)
	}
	fmt.Fprint(os.Stderr, i18n.Tf("saved to %s\n", path))
}

// login asks for what the access file holds and keeps whatever is left
// empty. The secret reader is a parameter so a test can drive it without a
// terminal.
func login(in io.Reader, out io.Writer, secret func(*bufio.Reader, io.Writer) (string, error), path string) error {
	a, err := library.LoadAccess(path)
	if err != nil {
		return err
	}
	if a.Port == 0 {
		a.Port = 563
	}
	if a.Connections == 0 {
		a.Connections = 8
	}

	br := bufio.NewReader(in)
	ask := func(label, current string) (string, error) {
		fmt.Fprintf(out, "%s [%s]: ", label, current)
		line, err := br.ReadString('\n')
		if err != nil && line == "" {
			return "", err
		}
		if v := strings.TrimSpace(line); v != "" {
			return v, nil
		}
		return current, nil
	}

	if a.Host, err = ask(i18n.T("News server"), a.Host); err != nil {
		return err
	}
	port, err := ask(i18n.T("Port"), strconv.Itoa(a.Port))
	if err != nil {
		return err
	}
	if a.Port, err = strconv.Atoi(port); err != nil || a.Port <= 0 {
		return errors.New(i18n.Tf("port %q is not a number", port))
	}
	if a.User, err = ask(i18n.T("User"), a.User); err != nil {
		return err
	}
	fmt.Fprint(out, i18n.T("Password (empty keeps the current one): "))
	pass, err := secret(br, out)
	if err != nil {
		return err
	}
	if pass != "" {
		a.Pass = pass
	}
	return library.SaveAccess(path, a)
}

// readSecret turns off echo while the password is typed. stty exists on
// macOS, Linux and DSM; where it doesn't, or stdin is no terminal, the input
// stays visible and the prompt says so — rather than a dependency for one
// prompt.
func readSecret(r *bufio.Reader, out io.Writer) (string, error) {
	hidden := false
	if stty, err := exec.LookPath("stty"); err == nil {
		off := exec.Command(stty, "-echo")
		off.Stdin = os.Stdin
		if off.Run() == nil {
			hidden = true
			defer func() {
				on := exec.Command(stty, "echo")
				on.Stdin = os.Stdin
				on.Run()
				fmt.Fprintln(out)
			}()
		}
	}
	if !hidden {
		fmt.Fprint(out, i18n.T("(input is visible) "))
	}
	line, err := r.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
