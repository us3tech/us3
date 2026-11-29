package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nzb"
	"github.com/us3tech/us3/internal/shared/token"
)

// writeNZB is what pmpwrk nzb writes; the page's NZB must equal it
// (docs/pumpwerk-ui-design.md §8).
func writeNZB(w io.Writer, tok token.Token, group, poster string, withPassword bool) error {
	return nzb.Write(w, tok, nzb.Options{Group: group, Poster: poster, Name: tok.ArticleName(), WithPassword: withPassword})
}

func cmdNZB(args []string) {
	fs := flag.NewFlagSet("nzb", flag.ExitOnError)
	group := fs.String("group", "alt.binaries.test", i18n.T("newsgroup"))
	out := fs.String("o", "", i18n.T("output file (default: stdout)"))
	poster := fs.String("poster", "us3 <us3@example.invalid>", i18n.T("poster attribute"))
	noPw := fs.Bool("no-password", false, i18n.T("don't write the password into the NZB"))
	fs.Parse(args)
	tok := cli.MustToken(fs.Arg(0))

	w := os.Stdout
	if *out != "" {
		f, err := os.Create(*out)
		if err != nil {
			cli.Die("%v", err)
		}
		defer f.Close()
		w = f
	}
	err := writeNZB(w, tok, *group, *poster, !*noPw)
	if err != nil {
		cli.Die("%v", err)
	}
	if *out != "" {
		fmt.Fprint(os.Stderr, i18n.Tf("NZB written: %s\n", *out))
		if *noPw {
			fmt.Fprint(os.Stderr, i18n.Tf("password for extraction: %s\n", tok.Password()))
		} else {
			fmt.Fprintln(os.Stderr, i18n.T("the password is in the NZB — which makes it as confidential as the token itself."))
		}
	}
}
