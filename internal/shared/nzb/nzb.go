// Package nzb generates an NZB file from a token — for classic downloaders
// that don't speak US3.
//
// Everything in it is derived from the token: message IDs, file names,
// segment counts and the password. The NZB therefore carries both location
// *and* key, and must be handled as confidentially as the token itself.
package nzb

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/token"
)

const (
	xmlns  = "http://www.newzbin.com/DTD/2003/nzb"
	doctyp = `<!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.1//EN" ` +
		`"http://www.newzbin.com/DTD/nzb/nzb-1.1.dtd">`
)

// Field order determines document order: the DTD requires head before the
// file elements.
type doc struct {
	XMLName xml.Name `xml:"nzb"`
	NS      string   `xml:"xmlns,attr"`
	Meta    []meta   `xml:"head>meta"`
	Files   []file   `xml:"file"`
}

type meta struct {
	Type  string `xml:"type,attr"`
	Value string `xml:",chardata"`
}

type file struct {
	Poster   string    `xml:"poster,attr"`
	Date     int64     `xml:"date,attr"`
	Subject  string    `xml:"subject,attr"`
	Groups   []string  `xml:"groups>group"`
	Segments []segment `xml:"segments>segment"`
}

type segment struct {
	Bytes  int    `xml:"bytes,attr"`
	Number int    `xml:"number,attr"`
	ID     string `xml:",chardata"`
}

type Options struct {
	Group  string
	Poster string
	// Name is the file name the articles were posted under,
	// token.Token.ArticleName: ".zip" for version 1, ".7z" for version 2
	// (Spec §13.6). Only generation 0 is listed; the second copies of the
	// directory segments stay out (Spec §13.7).
	Name string
	// WithPassword writes the ZIP password as <meta type="password">.
	// Without it the user has to get it separately.
	WithPassword bool
}

// Write generates the NZB for a token.
func Write(w io.Writer, t token.Token, o Options) error {
	if o.Group == "" || o.Name == "" {
		return errors.New(i18n.T("group and name are required"))
	}
	blockLen := t.BlockLen()
	d := doc{NS: xmlns}

	if o.WithPassword {
		// NZB 1.1 knows this field; SABnzbd and NZBGet read it.
		d.Meta = append(d.Meta, meta{Type: "password", Value: t.Password()})
	}

	d.Files = append(d.Files, buildFile(o, int64(t.Created), o.Name,
		t.StreamSize(), blockLen, func(i int) string {
			return strings.Trim(t.SegmentID(uint64(i), 0), "<>")
		}))

	if t.Recovery > 0 {
		geo, err := par2.NewGeometry(t.StreamSize(), blockLen, int(t.Recovery), par2.DefaultTargetBlocks)
		if err != nil {
			return fmt.Errorf("%s: %w", i18n.T("PAR2 geometry"), err)
		}
		// Each PAR2 file becomes its own entry — a classic client
		// recognizes no set from a single .par2 (Spec §8.7).
		j := 0
		for _, pf := range geo.PostedLayout(o.Name, blockLen) {
			start := j
			d.Files = append(d.Files, buildFile(o, int64(t.Created), pf.Name,
				pf.Size, blockLen, func(k int) string {
					return strings.Trim(t.PAR2ID(uint64(start+k), 0), "<>")
				}))
			j += pf.Parts
		}
	}

	if _, err := io.WriteString(w, xml.Header+doctyp+"\n"); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if err := enc.Encode(d); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}

func buildFile(o Options, date int64, name string, size int64, blockLen int,
	id func(i int) string) file {
	parts := int((size + int64(blockLen) - 1) / int64(blockLen))
	f := file{Poster: o.Poster, Date: date,
		Subject: fmt.Sprintf("%s yEnc (1/%d)", name, parts),
		Groups:  []string{o.Group}}
	for i := 0; i < parts; i++ {
		n := blockLen
		if i == parts-1 {
			if rest := int(size % int64(blockLen)); rest != 0 {
				n = rest
			}
		}
		// This is the article size after encoding; yEnc adds roughly 3% on
		// ciphertext. Downloaders only use it for display.
		f.Segments = append(f.Segments, segment{
			Bytes: n + n/32 + 200, Number: i + 1, ID: id(i)})
	}
	return f
}
