// Package sourcetest puts a US3 upload into an nntptest server, built from
// the shared pieces alone. Tests in internal/turbine may not reach into
// pumpwerk's upload, and they need neither PAR2 nor posting — only articles
// a reader can fetch.
package sourcetest

import (
	"bytes"
	"io"
	"math/rand"
	"testing"

	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/yenc"
	"github.com/us3tech/us3/internal/shared/zipaes"
)

// Data is reproducible filler for a test file.
func Data(n int, seed int64) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// Upload stores data as generation-0 segments with 128 KB blocks and
// returns the token that finds them.
func Upload(t testing.TB, srv *nntptest.Server, data []byte, ext string) token.Token {
	t.Helper()
	tok, err := token.New(uint64(len(data)), 128, ext, 0)
	if err != nil {
		t.Fatal(err)
	}
	var zip bytes.Buffer
	w, err := zipaes.NewWriter(&zip, tok.Password(), tok.Salt(), int64(len(data)), tok.Extension)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	Put(t, srv, tok, zip.Bytes())
	return tok
}

// UploadV2 stores files and empty dirs as one version 2 stream (Spec §13)
// with 128 KB blocks. Directory segments go out once, under generation 0:
// a reader needs no second copy.
func UploadV2(t testing.TB, srv *nntptest.Server, files map[string][]byte, dirs []string) token.Token {
	t.Helper()
	var entries []sevenz.Entry
	for p, d := range files {
		entries = append(entries, sevenz.Entry{Path: p, Size: int64(len(d))})
	}
	for _, d := range dirs {
		entries = append(entries, sevenz.Entry{Path: d, Dir: true})
	}
	entries, err := sevenz.Arrange(entries)
	if err != nil {
		t.Fatal(err)
	}
	size, err := sevenz.StreamSize(entries)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := token.NewV2(uint64(size), 128, 0)
	if err != nil {
		t.Fatal(err)
	}
	l, err := sevenz.NewLayout(entries, sevenz.KeysOf(tok))
	if err != nil {
		t.Fatal(err)
	}
	var stream bytes.Buffer
	if err := sevenz.Write(&stream, l, func(p string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(files[p])), nil
	}); err != nil {
		t.Fatal(err)
	}
	Put(t, srv, tok, stream.Bytes())
	return tok
}

// Put stores stream as the generation-0 segments of tok.
func Put(t testing.TB, srv *nntptest.Server, tok token.Token, stream []byte) {
	t.Helper()
	if int64(len(stream)) != tok.StreamSize() {
		t.Fatalf("stream is %d bytes, token says %d", len(stream), tok.StreamSize())
	}
	bl := tok.BlockLen()
	total := int(tok.NSeg())
	for i := range total {
		from := i * bl
		to := min(from+bl, len(stream))
		body, err := yenc.EncodeToBytes(stream[from:to], yenc.Part{
			Name: tok.ArticleName(), Number: i + 1, Total: total,
			TotalSize: int64(len(stream)), Begin: int64(from) + 1, End: int64(to),
		})
		if err != nil {
			t.Fatal(err)
		}
		id := tok.SegmentID(uint64(i), 0)
		srv.Put(id, "Message-ID: "+id+"\r\n\r\n"+string(body))
	}
}
