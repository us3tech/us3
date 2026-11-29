package cli

import (
	"flag"
	"fmt"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/par2"
)

// Info shows everything derivable from a token alone — without a single
// connection. Both tools carry the command, because it needs nothing beyond
// the token itself (Spec §4).
func Info(args []string) {
	fs := flag.NewFlagSet("info", flag.ExitOnError)
	fs.Parse(args)
	tok := MustToken(fs.Arg(0))

	fmt.Print(i18n.Tf("version      %d\n", tok.Version))
	fmt.Print(i18n.Tf("file size    %d bytes\n", tok.FileSize))
	fmt.Print(i18n.Tf("created      %s\n", time.Unix(int64(tok.Created), 0).UTC().Format(time.RFC3339)))
	fmt.Print(i18n.Tf("block size   %d KiB = %d bytes\n", tok.BlockSize, tok.BlockLen()))
	fmt.Print(i18n.Tf("extension    %s\n", tok.Extension))
	fmt.Print(i18n.Tf("PAR2         %d %%\n", tok.Recovery))
	fmt.Print(i18n.Tf("ZIP size     %d bytes\n", tok.ZipSize()))
	fmt.Print(i18n.Tf("segments     %d\n", tok.NSeg()))
	fmt.Print(i18n.Tf("article name %s\n", tok.ArticleName()))
	fmt.Print(i18n.Tf("password     %s\n", tok.Password()))
	if tok.Recovery > 0 {
		geo, err := par2.NewGeometry(tok.ZipSize(), tok.BlockLen(), int(tok.Recovery), par2.DefaultTargetBlocks)
		if err == nil {
			fmt.Print(i18n.Tf("PAR2 blocks  %d data, %d recovery (M=%d), %d articles\n",
				geo.NBlocks, geo.ParityBlocks, geo.M,
				(geo.Par2Size()+int64(tok.BlockLen())-1)/int64(tok.BlockLen())))
		}
	}
	fmt.Print(i18n.Tf("segment 0    %s\n", tok.SegmentID(0, 0)))
	fmt.Print(i18n.Tf("segment %-4d %s\n", tok.NSeg()-1, tok.SegmentID(uint64(tok.NSeg()-1), 0)))
}
