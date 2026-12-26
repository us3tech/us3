package nzb

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/token"
)

// This is how a downloader reads the NZB — deliberately with its own
// struct, not the generator's, so a bug there shows up here too.
type readback struct {
	Head struct {
		Meta []struct {
			Type  string `xml:"type,attr"`
			Value string `xml:",chardata"`
		} `xml:"meta"`
	} `xml:"head"`
	Files []struct {
		Subject  string   `xml:"subject,attr"`
		Poster   string   `xml:"poster,attr"`
		Date     int64    `xml:"date,attr"`
		Groups   []string `xml:"groups>group"`
		Segments []struct {
			Bytes  int    `xml:"bytes,attr"`
			Number int    `xml:"number,attr"`
			ID     string `xml:",chardata"`
		} `xml:"segments>segment"`
	} `xml:"file"`
}

func build(t *testing.T, tok token.Token, withPw bool) ([]byte, readback) {
	t.Helper()
	var buf bytes.Buffer
	err := Write(&buf, tok, Options{
		Group: "alt.binaries.test", Poster: "us3 <us3@example.invalid>",
		Name: "abc123.zip", WithPassword: withPw,
	})
	if err != nil {
		t.Fatal(err)
	}
	var rb readback
	if err := xml.Unmarshal(buf.Bytes(), &rb); err != nil {
		t.Fatalf("own NZB unreadable: %v", err)
	}
	return buf.Bytes(), rb
}

func testToken(t *testing.T, size uint64, recovery uint8) token.Token {
	t.Helper()
	tok, err := token.New(size, 128, "mkv", recovery)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// Per NZB 1.1 the password belongs in <head>, not in the file name.
func TestPasswordInHead(t *testing.T) {
	tok := testToken(t, 3_000_000, 10)
	raw, rb := build(t, tok, true)

	var got string
	for _, m := range rb.Head.Meta {
		if m.Type == "password" {
			got = m.Value
		}
	}
	if got != tok.Password() {
		t.Errorf("password in NZB = %q, want %q", got, tok.Password())
	}

	// head must come before the first file, or the DTD rejects it.
	if i, j := bytes.Index(raw, []byte("<head>")), bytes.Index(raw, []byte("<file")); i < 0 || i > j {
		t.Errorf("head is at %d, first file at %d", i, j)
	}
	if !bytes.Contains(raw, []byte(`PUBLIC "-//newzBin//DTD NZB 1.1//EN"`)) {
		t.Error("the DOCTYPE line is missing")
	}

	// Without the option the password must not appear anywhere.
	rawNo, rbNo := build(t, tok, false)
	if len(rbNo.Head.Meta) != 0 {
		t.Errorf("without WithPassword, %d meta entries are in the head", len(rbNo.Head.Meta))
	}
	if bytes.Contains(rawNo, []byte(tok.Password())) {
		t.Error("the password appears in the NZB although it wasn't wanted")
	}
}

// Every message ID in the NZB must match the derivation from the token —
// otherwise the downloader fetches nothing.
func TestMessageIDsMatchTheToken(t *testing.T) {
	tok := testToken(t, 3_000_000, 10)
	_, rb := build(t, tok, true)

	if len(rb.Files) < 2 {
		t.Fatalf("only %d files, expected more with PAR2", len(rb.Files))
	}

	// First file: the segments of the ZIP stream.
	data := rb.Files[0]
	if want := int(tok.NSeg()); len(data.Segments) != want {
		t.Errorf("%d segments, want %d", len(data.Segments), want)
	}
	for i, s := range data.Segments {
		if want := strings.Trim(tok.SegmentID(uint64(i), 0), "<>"); s.ID != want {
			t.Errorf("segment %d: %s, want %s", i, s.ID, want)
		}
		if s.Number != i+1 {
			t.Errorf("segment %d carries number=%d", i, s.Number)
		}
		if strings.ContainsAny(s.ID, "<>") {
			t.Errorf("segment %d carries angle brackets: %s", i, s.ID)
		}
	}

	// After that, the PAR2 files, with consecutive indices.
	geo, err := par2.NewGeometry(tok.StreamSize(), tok.BlockLen(), int(tok.Recovery), par2.DefaultTargetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	layout := geo.PostedLayout("abc123.zip", tok.BlockLen())
	if len(rb.Files) != 1+len(layout) {
		t.Fatalf("%d files in the NZB, want %d", len(rb.Files), 1+len(layout))
	}
	j := 0
	for n, pf := range layout {
		f := rb.Files[1+n]
		if !strings.HasPrefix(f.Subject, pf.Name+" ") {
			t.Errorf("file %d has subject %q, want the name %q", n, f.Subject, pf.Name)
		}
		if len(f.Segments) != pf.Parts {
			t.Errorf("%s: %d segments, precomputed %d", pf.Name, len(f.Segments), pf.Parts)
		}
		for _, s := range f.Segments {
			if want := strings.Trim(tok.PAR2ID(uint64(j), 0), "<>"); s.ID != want {
				t.Errorf("%s: %s, want %s", pf.Name, s.ID, want)
			}
			j++
		}
	}
	t.Logf("%d files, %d message IDs, all derived from the token",
		len(rb.Files), int(tok.NSeg())+j)
}

// Without PAR2 only one file may appear in the NZB.
func TestWithoutPAR2(t *testing.T) {
	tok := testToken(t, 500_000, 0)
	_, rb := build(t, tok, true)
	if len(rb.Files) != 1 {
		t.Errorf("%d files, expected one without PAR2", len(rb.Files))
	}
}

// The header of every file must carry group and poster; a downloader needs
// both to search at all.
func TestHeaderData(t *testing.T) {
	tok := testToken(t, 1_000_000, 20)
	_, rb := build(t, tok, true)
	for i, f := range rb.Files {
		if len(f.Groups) != 1 || f.Groups[0] != "alt.binaries.test" {
			t.Errorf("file %d: groups %v", i, f.Groups)
		}
		if f.Poster != "us3 <us3@example.invalid>" {
			t.Errorf("file %d: poster %q", i, f.Poster)
		}
		if f.Date != int64(tok.Created) {
			t.Errorf("file %d: date=%d, want %d", i, f.Date, tok.Created)
		}
	}
}

func ExampleWrite() {
	tok, _ := token.ParseToken(
		"us3AdSwMr68w8mItcl_ujBrnYD7j4N1uqf_Pks3C5-VHAW6AAAkGAEAAAAYPXxqdwFta3YMJoGPIQ")
	var buf bytes.Buffer
	_ = Write(&buf, tok, Options{Group: "alt.binaries.test",
		Poster: "p <p@example.invalid>", Name: "abc.zip", WithPassword: true})
	for _, l := range strings.Split(buf.String(), "\n")[:6] {
		fmt.Println(l)
	}
	// Output:
	// <?xml version="1.0" encoding="UTF-8"?>
	// <!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.1//EN" "http://www.newzbin.com/DTD/nzb/nzb-1.1.dtd">
	// <nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">
	//   <head>
	//     <meta type="password">ozQ3csNcX6wgO1Mc37pkcWSRwUo75dkZVmHyoMwqQpE</meta>
	//   </head>
}

// Spec §13.6/§13.7: a version 2 NZB names a .7z, carries the password and
// lists only generation 0 — the second copies of the directory segments
// stay out, a classic downloader repairs through PAR2.
func TestNZBNamesA7zFile(t *testing.T) {
	tok, err := token.NewV2(3_000_000, 128, 10)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := Write(&buf, tok, Options{Group: "alt.binaries.test", Poster: "us3 <us3@example.invalid>",
		Name: tok.ArticleName(), WithPassword: true}); err != nil {
		t.Fatal(err)
	}
	var rb readback
	if err := xml.Unmarshal(buf.Bytes(), &rb); err != nil {
		t.Fatal(err)
	}
	if len(rb.Head.Meta) != 1 || rb.Head.Meta[0].Type != "password" || rb.Head.Meta[0].Value != tok.Password() {
		t.Errorf("head %+v; want the password as <meta type=\"password\">", rb.Head.Meta)
	}
	name := tok.DerivedName() + ".7z"
	if want := fmt.Sprintf("%s yEnc (1/%d)", name, tok.NSeg()); rb.Files[0].Subject != want {
		t.Errorf("subject %q, want %q", rb.Files[0].Subject, want)
	}
	if len(rb.Files[0].Segments) != int(tok.NSeg()) {
		t.Errorf("%d segments listed, want %d", len(rb.Files[0].Segments), tok.NSeg())
	}
	for i, s := range rb.Files[0].Segments {
		if want := strings.Trim(tok.SegmentID(uint64(i), 0), "<>"); s.ID != want {
			t.Errorf("segment %d is %s, want generation 0 %s", i, s.ID, want)
		}
	}
	for _, f := range rb.Files[1:] {
		if !strings.HasPrefix(f.Subject, name+".") || !strings.Contains(f.Subject, ".par2 yEnc") {
			t.Errorf("PAR2 file %q does not belong to %s", f.Subject, name)
		}
	}
	if strings.Contains(buf.String(), ".zip") {
		t.Error("a version 2 NZB mentions a .zip")
	}
}
