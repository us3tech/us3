package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/health"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
)

func cmdRepost(args []string) {
	fs := flag.NewFlagSet("repost", flag.ExitOnError)
	acc := cli.AccessFlags(fs)
	group := fs.String("group", "alt.binaries.test", i18n.T("newsgroup"))
	from := fs.String("from", "us3 <us3@example.invalid>", i18n.T("From header"))
	file := fs.String("file", "", i18n.T("the original source file (required)"))
	workers := fs.Int("workers", 6, i18n.T("concurrent connections"))
	dry := fs.Bool("dry-run", false, i18n.T("only show what would be posted"))
	fs.Parse(args)
	tok := cli.MustToken(fs.Arg(0))
	if *file == "" {
		cli.Die("%s", i18n.T("-file is required: a repost is built from the source, not from PAR2"))
	}
	acc.Resolve()

	st, err := os.Stat(*file)
	if err != nil {
		cli.Die("%v", err)
	}
	// Only the unchanged source yields byte-identical segments (Spec §6).
	if uint64(st.Size()) != tok.FileSize {
		cli.Die(i18n.T("the source is %d bytes, the token names %d — this isn't the same file"),
			st.Size(), tok.FileSize)
	}

	fmt.Fprintln(os.Stderr, i18n.T("taking stock …"))
	rep, err := health.Check(context.Background(), health.Options{
		Token: tok, Workers: *workers,
		Dial: func() (*nntp.Conn, error) { return acc.DialRead() },
	})
	if err != nil {
		cli.Die("%v", err)
	}
	if rep.Complete() {
		fmt.Fprintln(os.Stderr, i18n.T("nothing is missing."))
		return
	}

	// Every missing article goes out one generation higher.
	segs := map[int]uint8{}
	for _, i := range rep.SegmentsLost {
		segs[int(i)] = 1
	}
	var pars map[int]uint8
	if len(rep.PAR2Lost) > 0 {
		pars = map[int]uint8{}
		for _, j := range rep.PAR2Lost {
			pars[int(j)] = 1
		}
	}
	fmt.Fprint(os.Stderr, i18n.Tf("%d segments and %d PAR2 articles will be reposted under gen 1\n",
		len(segs), len(pars)))
	if pars == nil && len(segs) > 0 {
		fmt.Fprintln(os.Stderr, i18n.T("PAR2 stays untouched and will not be recomputed."))
	}
	if *dry {
		for _, i := range rep.SegmentsLost {
			fmt.Print(i18n.Tf("  segment %d → %s\n", i, tok.SegmentID(i, 1)))
		}
		for _, j := range rep.PAR2Lost {
			fmt.Print(i18n.Tf("  PAR2 %d → %s\n", j, tok.PAR2ID(j, 1)))
		}
		return
	}

	f, err := os.Open(*file)
	if err != nil {
		cli.Die("%v", err)
	}
	defer f.Close()

	last := time.Now()
	res, err := upload.Run(context.Background(), f, upload.Options{
		Token: tok, Group: *group, From: *from, Workers: *workers,
		Poster:       func() (upload.Articles, error) { return acc.DialPost() },
		OnlySegments: segs, OnlyPAR2: pars,
		PAR2Budget: upload.MemoryBudget(0),
		Reopen:     func() (io.ReadCloser, error) { return os.Open(*file) },
		Progress: func(done, total int, phase string) {
			if time.Since(last) < 300*time.Millisecond && done != total {
				return
			}
			last = time.Now()
			fmt.Fprint(os.Stderr, i18n.Tf("\r%-5s %d/%d   ", phase, done, total))
		},
	})
	fmt.Fprintln(os.Stderr)
	if err != nil {
		cli.Die("%v", err)
	}
	fmt.Fprint(os.Stderr, i18n.Tf("%d segments and %d PAR2 articles reposted (%s)\n",
		res.Segments, res.PAR2Parts, res.Duration.Round(time.Second)))
}
