package rescue

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/par2"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/yenc"
	"github.com/us3tech/us3/internal/shared/zipaes"
)

// postTo makes a real upload land in the test server: every article goes in
// under the message ID its own header names, exactly as a server would file
// it.
type postTo struct{ srv *nntptest.Server }

func (p postTo) Close() error { return nil }

func (p postTo) Post(article string) (string, error) {
	head, _, ok := strings.Cut(article, "\r\n\r\n")
	if !ok {
		return "", fmt.Errorf("article without a blank line")
	}
	for _, line := range strings.Split(head, "\r\n") {
		if id, ok := strings.CutPrefix(line, "Message-ID: "); ok {
			p.srv.Put(id, article)
			return "", nil
		}
	}
	return "", fmt.Errorf("article without a Message-ID")
}

// zipStream reproduces the stream the upload posted, so the test knows what
// the segments have to contain.
func zipStream(t *testing.T, tok token.Token, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, err := zipaes.NewWriter(&buf, tok.Password(), tok.Salt(),
		int64(tok.FileSize), tok.Extension)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// upload posts a complete run into the server and returns the token.
func uploadInto(t *testing.T, srv *nntptest.Server, data []byte, recovery uint8) token.Token {
	t.Helper()
	tok, err := token.New(uint64(len(data)), 128, "mkv", recovery)
	if err != nil {
		t.Fatal(err)
	}
	_, err = upload.Run(context.Background(), bytes.NewReader(data), upload.Options{
		Token: tok, Group: "alt.binaries.test", From: "p@example.invalid",
		Workers: 2, Retries: -1, RetryPause: time.Millisecond,
		Poster: func() (upload.Articles, error) { return postTo{srv}, nil },
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	return tok
}

func connect(t *testing.T, srv *nntptest.Server) *nntp.Conn {
	t.Helper()
	c, err := srv.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// The whole point of PAR2 in this project: getting segments back that are
// gone from Usenet and whose source file no longer exists. Everything up to
// here could only report the loss.
func TestSegmentsAreRebuiltFromPAR2(t *testing.T) {
	data := make([]byte, 600*1024)
	rand.New(rand.NewSource(11)).Read(data)

	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })

	tok := uploadInto(t, srv, data, 40)
	stream := zipStream(t, tok, data)

	// Two segments vanish from Usenet — the kind of loss the aftercare
	// finds once retention has eaten into an upload.
	missing := []int{1, 3}
	for _, i := range missing {
		srv.Remove(tok.SegmentID(uint64(i), 0))
	}

	got, err := Segments(context.Background(),
		source.New(tok, connect(t, srv)), tok, missing)
	if err != nil {
		t.Fatalf("Segments: %v", err)
	}

	blockLen := tok.BlockLen()
	for _, i := range missing {
		want := stream[i*blockLen : min((i+1)*blockLen, len(stream))]
		if !bytes.Equal(got[i], want) {
			t.Errorf("segment %d was not rebuilt correctly: %d bytes instead of %d",
				i, len(got[i]), len(want))
		}
	}
}

// The last segment is the short one — an off-by-one in the padding would
// show up here and nowhere else.
func TestTheLastSegmentIsRebuiltToItsRealLength(t *testing.T) {
	data := make([]byte, 600*1024)
	rand.New(rand.NewSource(12)).Read(data)

	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })

	tok := uploadInto(t, srv, data, 40)
	stream := zipStream(t, tok, data)

	last := int(tok.NSeg()) - 1
	srv.Remove(tok.SegmentID(uint64(last), 0))

	got, err := Segments(context.Background(),
		source.New(tok, connect(t, srv)), tok, []int{last})
	if err != nil {
		t.Fatalf("Segments: %v", err)
	}
	want := stream[last*tok.BlockLen():]
	if !bytes.Equal(got[last], want) {
		t.Errorf("last segment %d bytes instead of %d", len(got[last]), len(want))
	}
}

// More loss than the recovery blocks can carry has to be refused, not
// papered over: a segment rebuilt from too little information is noise,
// and posting it would make the upload worse, not better.
func TestTooMuchLossIsRefused(t *testing.T) {
	data := make([]byte, 600*1024)
	rand.New(rand.NewSource(13)).Read(data)

	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })

	// 10 % recovery against half the segments gone.
	tok := uploadInto(t, srv, data, 10)
	var missing []int
	for i := 0; i < int(tok.NSeg())/2; i++ {
		missing = append(missing, i*2)
		srv.Remove(tok.SegmentID(uint64(i*2), 0))
	}

	if _, err := Segments(context.Background(),
		source.New(tok, connect(t, srv)), tok, missing); err == nil {
		t.Fatal("a loss beyond the recovery blocks was accepted")
	}
}

// article builds what a worker would post, so the test server holds the
// same thing a real upload would have left there.
func article(t *testing.T, id, name string, index, total int, begin, stream int64, data []byte) string {
	t.Helper()
	body, err := yenc.EncodeToBytes(data, yenc.Part{
		Name: name, Number: index + 1, Total: total, TotalSize: stream,
		Begin: begin, End: begin + int64(len(data)) - 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("From: p@example.invalid\r\nNewsgroups: alt.binaries.test\r\n"+
		"Subject: %s yEnc (%d/%d)\r\nMessage-ID: %s\r\n\r\n%s",
		name, index+1, total, id, body)
}

// postSet lays a complete upload into the server by hand, with a geometry
// whose PAR2 blocks span several segments. Going through upload.Run is not
// an option here: it fixes targetBlocks, so M > 1 would need a file of
// 536 MB or more.
func postSet(t *testing.T, srv *nntptest.Server, tok token.Token, stream []byte,
	targetBlocks int) par2.Geometry {

	t.Helper()
	blockLen := tok.BlockLen()
	name := tok.ArticleName()
	nSeg := int(tok.NSeg())

	for i := 0; i < nSeg; i++ {
		chunk := stream[i*blockLen : min((i+1)*blockLen, len(stream))]
		srv.Put(tok.SegmentID(uint64(i), 0),
			article(t, tok.SegmentID(uint64(i), 0), name, i, nSeg,
				int64(i)*int64(blockLen)+1, int64(len(stream)), chunk))
	}

	geo, err := par2.NewGeometry(tok.StreamSize(), blockLen, int(tok.Recovery), targetBlocks)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := par2.NewEncoderNamed(geo, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := enc.Write(stream); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	par2Stream, err := enc.Stream()
	if err != nil {
		t.Fatal(err)
	}
	files, err := par2.SplitOrdered(par2Stream, name)
	if err != nil {
		t.Fatal(err)
	}
	j := 0
	for _, f := range files {
		parts := (len(f.Data) + blockLen - 1) / blockLen
		for k := 0; k < parts; k++ {
			chunk := f.Data[k*blockLen : min((k+1)*blockLen, len(f.Data))]
			id := tok.PAR2ID(uint64(j), 0)
			srv.Put(id, article(t, id, f.Name, k, parts,
				int64(k)*int64(blockLen)+1, int64(len(f.Data)), chunk))
			j++
		}
	}
	return geo
}

// The production case: a PAR2 block spans several segments, so a single
// lost segment costs a whole block of recovery capacity — and the rebuilt
// block has to be cut at the right offset to get the segment back. With
// M = 1 that offset is always zero and any mistake in it stays invisible.
func TestSegmentIsCutFromTheRightPlaceInItsBlock(t *testing.T) {
	data := make([]byte, 600*1024)
	rand.New(rand.NewSource(14)).Read(data)

	tok, err := token.New(uint64(len(data)), 128, "mkv", 40)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })

	stream := zipStream(t, tok, data)
	const targetBlocks = 4
	geo := postSet(t, srv, tok, stream, targetBlocks)

	perBlock := geo.Par2BlockLen / tok.BlockLen()
	if perBlock < 2 {
		t.Fatalf("%d segments per PAR2 block — the test needs at least 2", perBlock)
	}
	t.Logf("%d segments per PAR2 block, %d blocks, %d recovery",
		perBlock, geo.NBlocks, geo.ParityBlocks)

	// One segment from the front of its block and one from further in, so a
	// wrong offset cannot come out right by accident.
	missing := []int{0, perBlock + 1}
	for _, i := range missing {
		srv.Remove(tok.SegmentID(uint64(i), 0))
	}

	got, err := segments(context.Background(),
		source.New(tok, connect(t, srv)), tok, missing, targetBlocks)
	if err != nil {
		t.Fatalf("segments: %v", err)
	}
	for _, i := range missing {
		want := stream[i*tok.BlockLen() : min((i+1)*tok.BlockLen(), len(stream))]
		if !bytes.Equal(got[i], want) {
			t.Errorf("segment %d was cut from the wrong place in its block", i)
		}
	}
}
