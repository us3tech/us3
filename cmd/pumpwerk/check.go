package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/health"
	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
)

func cmdCheck(args []string) {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	acc := cli.AccessFlags(fs)
	workers := fs.Int("workers", 8, i18n.T("concurrent connections"))
	verbose := fs.Bool("v", false, i18n.T("list each missing article individually"))
	bodies := fs.Bool("bodies", false, i18n.T("fetch every article's body instead of a sample"))
	fs.Parse(args)
	tok := cli.MustToken(fs.Arg(0))
	acc.Resolve()

	last := time.Now()
	sample := 0.0
	if *bodies {
		sample = 1
	}
	rep, err := health.Check(context.Background(), health.Options{
		Token: tok, Workers: *workers, Sample: sample,
		Dial: func() (*nntp.Conn, error) { return acc.DialRead() },
		Progress: func(done, total int) {
			if time.Since(last) < 300*time.Millisecond && done != total {
				return
			}
			last = time.Now()
			fmt.Fprint(os.Stderr, i18n.Tf("\r%d/%d checked   ", done, total))
		},
	})
	fmt.Fprintln(os.Stderr)
	if err != nil {
		cli.Die("%v", err)
	}

	fmt.Print(i18n.Tf("checked      %d segments", rep.Segments))
	if rep.PAR2Parts > 0 {
		fmt.Print(i18n.Tf(" + %d PAR2 articles", rep.PAR2Parts))
	}
	fmt.Print(i18n.Tf(" in %s\n", rep.Duration.Round(time.Second)))

	fmt.Print(i18n.Tf("bodies       %d checked\n", rep.BodiesChecked))
	if rep.Escalated {
		fmt.Println(i18n.T("The server reports articles whose body is gone; every body was fetched."))
	}

	if len(rep.Repaired) > 0 {
		fmt.Print(i18n.Tf("repaired     %d articles are in a higher generation\n",
			len(rep.Repaired)))
		if *verbose {
			for _, it := range rep.Repaired {
				fmt.Print(i18n.Tf("  %s %d → gen %d\n", it.Kind, it.Index, it.Gen))
			}
		}
	}

	if rep.NeedsCopies() {
		// Spec §13.7: still complete, but one more loss closes the folder.
		fmt.Print(i18n.Tf("copies       %d directory segments are readable in a single generation only.\n",
			len(rep.DirThin)))
		plan := rep.Repost()
		for _, it := range plan.CopiesStuck {
			fmt.Print(i18n.Tf("  segment %d: no generation is left for the second copy.\n", it.Index))
		}
		if *verbose {
			for _, it := range rep.DirThin {
				if g, ok := plan.Copies[int(it.Index)]; ok {
					fmt.Print(i18n.Tf("  segment %d: the second copy belongs under generation %d.\n", it.Index, g))
				}
			}
		}
	}

	if rep.Complete() {
		fmt.Println(i18n.T("state        complete"))
		return
	}
	fmt.Print(i18n.Tf("missing      %d segments", len(rep.SegmentsLost)))
	if rep.PAR2Parts > 0 {
		fmt.Print(i18n.Tf(", %d PAR2 articles", len(rep.PAR2Lost)))
	}
	fmt.Println()
	if *verbose {
		for _, i := range rep.SegmentsLost {
			fmt.Print(i18n.Tf("  segment %d (%s)\n", i, tok.SegmentID(i, 0)))
		}
		for _, j := range rep.PAR2Lost {
			fmt.Print(i18n.Tf("  PAR2 %d (%s)\n", j, tok.PAR2ID(j, 0)))
		}
	}
	if rep.DataBlocks > 0 {
		fmt.Print(i18n.Tf("PAR2         %d of %d recovery blocks left, %d data blocks affected\n",
			rep.RecoveryBlocks-rep.LostRecoveryBlocks, rep.RecoveryBlocks, rep.LostBlocks))
		if rep.Repairable() {
			fmt.Println(i18n.T("             → repairable from PAR2"))
		} else {
			fmt.Println(i18n.T("             → NOT repairable from PAR2"))
		}
	}
	fmt.Println(i18n.T("\nWith the source file or folder at hand, this is enough:"))
	fmt.Print(i18n.Tf("  pmpwrk repost -file <source> %s\n", tok.String()))
	os.Exit(1)
}
