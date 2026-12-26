package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/health"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
)

func cmdRepost(args []string) {
	fs := flag.NewFlagSet("repost", flag.ExitOnError)
	acc := cli.AccessFlags(fs)
	r := repostRun{acc: acc}
	fs.StringVar(&r.group, "group", "alt.binaries.test", i18n.T("newsgroup"))
	fs.StringVar(&r.from, "from", "us3 <us3@example.invalid>", i18n.T("From header"))
	fs.StringVar(&r.file, "file", "", i18n.T("the original source file or folder (required); without a job to compare names with, only its stream size is held against the token"))
	fs.IntVar(&r.workers, "workers", 6, i18n.T("concurrent connections"))
	fs.BoolVar(&r.dry, "dry-run", false, i18n.T("only show what would be posted"))
	fs.BoolVar(&r.bodies, "bodies", false, i18n.T("fetch every article's body instead of a sample"))
	fs.Parse(args)
	r.tok = cli.MustToken(fs.Arg(0))
	if r.file == "" {
		cli.Die("%s", i18n.T("-file is required: a repost is built from the source, not from PAR2"))
	}
	acc.Resolve()
	if err := r.run(context.Background(), os.Stdout, os.Stderr); err != nil {
		cli.Die("%v", err)
	}
}

// repostRun is one pmpwrk repost: its flags and token.
type repostRun struct {
	acc         *cli.Access
	tok         token.Token
	group, from string
	file        string
	workers     int
	dry, bodies bool
}

// run takes stock, reposts the lost articles from the source and then gives
// every directory segment down to one copy its second one (Spec §13.7), as
// the service's aftercare does. The dry run's list goes to out, the rest to
// msgs.
func (r repostRun) run(ctx context.Context, out, msgs io.Writer) error {
	tree, err := repostSource(r.file, r.tok)
	if err != nil {
		return err
	}

	fmt.Fprintln(msgs, i18n.T("taking stock …"))
	sample := 0.0
	if r.bodies {
		sample = 1
	}
	rep, err := health.Check(ctx, health.Options{
		Token: r.tok, Workers: r.workers, Sample: sample,
		Dial: func() (*nntp.Conn, error) { return r.acc.DialRead() },
	})
	if err != nil {
		return err
	}
	plan := rep.Repost()
	for _, it := range plan.CopiesStuck {
		fmt.Fprint(msgs, i18n.Tf("  segment %d: no generation is left for the second copy.\n", it.Index))
	}
	if rep.Complete() && len(plan.Copies) == 0 {
		fmt.Fprintln(msgs, i18n.T("nothing is missing."))
		return nil
	}

	var stuck error
	segs, pars := plan.Segments, plan.PAR2
	if !rep.Complete() {
		for _, it := range plan.Stuck {
			if it.Kind == source.Segment {
				fmt.Fprint(msgs, i18n.Tf("Segment %d is already in generation %d and cannot be reposted any higher.\n",
					it.Index, it.Gen))
			} else {
				fmt.Fprint(msgs, i18n.Tf("PAR2 article %d is already in generation %d and cannot be reposted any higher.\n",
					it.Index, it.Gen))
			}
		}
		if len(segs) == 0 && len(pars) == 0 {
			stuck = errors.New(i18n.Tf("Every lost article is already in generation %d, so none can be reposted.", source.MaxGen))
			if len(plan.Copies) == 0 {
				return stuck
			}
		} else {
			fmt.Fprint(msgs, i18n.Tf("%d segments and %d PAR2 articles will be reposted one generation higher.\n",
				len(segs), len(pars)))
			if pars == nil {
				fmt.Fprintln(msgs, i18n.T("PAR2 stays untouched and will not be recomputed."))
			}
		}
	}
	if len(plan.Copies) > 0 {
		fmt.Fprint(msgs, i18n.Tf("%d directory segments are readable in a single generation only and get their second copy.\n",
			len(plan.Copies)))
	}
	if r.dry {
		for _, i := range rep.SegmentsLost {
			if gen, ok := segs[int(i)]; ok {
				fmt.Fprint(out, i18n.Tf("  segment %d → %s\n", i, r.tok.SegmentID(i, gen)))
			}
		}
		for _, j := range rep.PAR2Lost {
			if gen, ok := pars[int(j)]; ok {
				fmt.Fprint(out, i18n.Tf("  PAR2 %d → %s\n", j, r.tok.PAR2ID(j, gen)))
			}
		}
		for _, it := range rep.DirThin {
			if g, ok := plan.Copies[int(it.Index)]; ok {
				fmt.Fprint(out, i18n.Tf("  segment %d: the second copy belongs under generation %d.\n", it.Index, g))
			}
		}
		return stuck
	}

	if stuck == nil && (len(segs) > 0 || len(pars) > 0) {
		if err := r.repostLost(ctx, tree, segs, pars, msgs); err != nil {
			return err
		}
	}
	if len(plan.Copies) == 0 {
		return stuck
	}
	// The copies come from the copy still readable, not from the source.
	conn, err := r.acc.DialRead()
	if err != nil {
		return errors.Join(stuck, err)
	}
	defer conn.Close()
	res, err := health.CopyThin(ctx, source.New(r.tok, conn), upload.Options{
		Token: r.tok, Group: r.group, From: r.from, Workers: r.workers,
		Poster: func() (upload.Articles, error) { return r.acc.DialPost() },
	}, plan)
	if err != nil {
		return errors.Join(stuck, err)
	}
	fmt.Fprint(msgs, i18n.Tf("%d directory segments copied into a further generation.\n", res.Segments))
	return stuck
}

func (r repostRun) repostLost(ctx context.Context, tree *sevenz.Tree, segs, pars map[int]uint8, msgs io.Writer) error {
	var src io.Reader
	var reopen func() (io.ReadCloser, error)
	if tree == nil {
		f, err := os.Open(r.file)
		if err != nil {
			return err
		}
		defer f.Close()
		src = f
		reopen = func() (io.ReadCloser, error) { return os.Open(r.file) }
	}

	last := time.Now()
	res, err := upload.Run(ctx, src, upload.Options{
		Token: r.tok, Group: r.group, From: r.from, Workers: r.workers,
		Poster:       func() (upload.Articles, error) { return r.acc.DialPost() },
		OnlySegments: segs, OnlyPAR2: pars,
		PAR2Budget: upload.MemoryBudget(0),
		Reopen:     reopen,
		Tree:       tree,
		Progress: func(done, total int, phase string) {
			if time.Since(last) < 300*time.Millisecond && done != total {
				return
			}
			last = time.Now()
			fmt.Fprint(msgs, i18n.Tf("\r%-5s %d/%d   ", phase, done, total))
		},
	})
	fmt.Fprintln(msgs)
	if err != nil {
		return err
	}
	fmt.Fprint(msgs, i18n.Tf("%d segments and %d PAR2 articles reposted (%s)\n",
		res.Segments, res.PAR2Parts, res.Duration.Round(time.Second)))
	return nil
}

// repostSource checks the source against the token before anything is
// posted: only the unchanged source yields byte-identical segments (Spec §6,
// §13.5). A version 2 upload comes back as its tree, scanned as the service
// scanned it; a version 1 upload as nil, to be read as a stream.
func repostSource(path string, tok token.Token) (*sevenz.Tree, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if tok.Version != 2 {
		if st.IsDir() {
			return nil, errors.New(i18n.Tf("%s is a folder, but the token names a single file.", path))
		}
		if uint64(st.Size()) != tok.FileSize {
			return nil, errors.New(i18n.Tf("the source is %d bytes, the token names %d — this isn't the same file",
				st.Size(), tok.FileSize))
		}
		return nil, nil
	}
	scan := sevenz.ScanFile
	if st.IsDir() {
		scan = daemon.ScanFolder
	}
	tree, err := scan(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := upload.SameStream(tok, tree); err != nil {
		return nil, err
	}
	return tree, nil
}
