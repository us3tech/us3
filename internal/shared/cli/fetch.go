package cli

import (
	"flag"
	"fmt"
	"os"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/source"
)

// Fetch assembles the file the way a classic downloader does: via the
// position information in the yEnc header, not the order of the message
// IDs. That checks whether the upload is consistent for foreign clients.
func Fetch(args []string) {
	fs := flag.NewFlagSet("fetch", flag.ExitOnError)
	acc := AccessFlags(fs)
	out := fs.String("o", "", i18n.T("output file (default: <name>.zip or <name>.7z)"))
	withPar2 := fs.Bool("par2", false, i18n.T("also fetch the PAR2 files"))
	fs.Parse(args)
	tok := MustToken(fs.Arg(0))
	acc.Resolve()

	conn, err := acc.DialRead()
	if err != nil {
		Die(i18n.T("connection: %v"), err)
	}
	defer conn.Close()

	name := *out
	if name == "" {
		name = tok.ArticleName()
	}
	file := make([]byte, tok.StreamSize())
	var written int64
	// Spec §8.1 lets only streaming fill a definitively lost segment with
	// zeros. The export must fail instead, which is why this assembles from
	// GetPart rather than through a zipaes.Reader: a Reader here, with
	// FillMissing switched on, would write silent zeros into the file.
	src := source.New(tok, conn)
	for i := int64(0); i < tok.NSeg(); i++ {
		data, p, gen, err := src.GetPart(source.Segment, uint64(i))
		if err != nil {
			Die(i18n.T("segment %d: %v"), i, err)
		}
		if gen > 0 {
			fmt.Fprint(os.Stderr, i18n.Tf("\rsegment %d is in generation %d\n", i, gen))
		}
		if p.Begin < 1 || p.Begin+int64(len(data))-1 > int64(len(file)) {
			Die(i18n.T("segment %d names begin=%d, that doesn't fit in %d bytes"),
				i, p.Begin, len(file))
		}
		copy(file[p.Begin-1:], data)
		written += int64(len(data))
		fmt.Fprint(os.Stderr, i18n.Tf("\r%d/%d segments   ", i+1, tok.NSeg()))
	}
	fmt.Fprintln(os.Stderr)
	if written != tok.StreamSize() {
		Die(i18n.T("%d bytes assembled, expected %d"), written, tok.StreamSize())
	}
	if err := os.WriteFile(name, file, 0o644); err != nil {
		Die("%v", err)
	}
	fmt.Fprint(os.Stderr, i18n.Tf("%s written (%d bytes)\npassword: %s\n",
		name, len(file), tok.Password()))

	if !*withPar2 || tok.Recovery == 0 {
		return
	}
	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery), par2.DefaultTargetBlocks)
	if err != nil {
		Die(i18n.T("PAR2 geometry")+": %v", err)
	}
	j := 0
	for _, pf := range geo.PostedLayout(tok.ArticleName(), tok.BlockLen()) {
		buf := make([]byte, pf.Size)
		for k := 0; k < pf.Parts; k++ {
			data, p, _, err := src.GetPart(source.PAR2, uint64(j))
			if err != nil {
				Die(i18n.T("PAR2 article %d: %v"), j, err)
			}
			copy(buf[p.Begin-1:], data)
			j++
		}
		if err := os.WriteFile(pf.Name, buf, 0o644); err != nil {
			Die("%v", err)
		}
		fmt.Fprint(os.Stderr, i18n.Tf("%s (%d bytes, %d articles)\n", pf.Name, pf.Size, pf.Parts))
	}
}
