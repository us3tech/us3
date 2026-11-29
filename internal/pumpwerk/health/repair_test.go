package health

import (
	"bytes"
	"context"
	"io"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/source"
	"github.com/us3tech/us3/internal/shared/token"
	"github.com/us3tech/us3/internal/shared/zipaes"
)

// The whole repair path against the real server: upload with a gap, find the
// gap via an inventory check, repost from the source, and finally read the
// file back in full — through the generation search.
//
// Only runs with US3_TEST_ACCESS (user:password), US3_TEST_POST_HOST and
// US3_TEST_READ_HOST in the environment. Real articles get posted; the file stays deliberately small.
func TestRepairCycleOnUsenet(t *testing.T) {
	user, pass := splitAccess(os.Getenv("US3_TEST_ACCESS"))
	postHost, readHost := os.Getenv("US3_TEST_POST_HOST"), os.Getenv("US3_TEST_READ_HOST")
	if user == "" || postHost == "" || readHost == "" {
		t.Skip("US3_TEST_ACCESS, US3_TEST_POST_HOST or US3_TEST_READ_HOST not set — probe against the real server skipped")
	}
	if testing.Short() {
		t.Skip("short run")
	}

	dial := func(host string) func() (*nntp.Conn, error) {
		return func() (*nntp.Conn, error) {
			c, err := nntp.Dial(host, 563, true, 60*time.Second, nil)
			if err != nil {
				return nil, err
			}
			if err := c.Auth(user, pass); err != nil {
				c.Close()
				return nil, err
			}
			c.ModeReader()
			return c, nil
		}
	}
	post, read := dial(postHost), dial(readHost)

	// Keep it small: 5 segments of 128 KiB.
	plain := make([]byte, 5*131072-777)
	rand.New(rand.NewSource(time.Now().UnixNano())).Read(plain)
	tok, err := token.New(uint64(len(plain)), 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	nSeg := int(tok.NSeg())
	const missing = 2

	// 1) Upload, but leave one segment out — as if it had been lost.
	only := map[int]uint8{}
	for i := 0; i < nSeg; i++ {
		if i != missing {
			only[i] = 0
		}
	}
	opts := upload.Options{
		Token: tok, Group: "alt.binaries.test", From: "us3 <us3@example.invalid>",
		Workers: 4, Poster: func() (upload.Articles, error) { return post() },
		OnlySegments: only,
	}
	if _, err := upload.Run(context.Background(), bytes.NewReader(plain), opts); err != nil {
		t.Fatalf("upload: %v", err)
	}
	t.Logf("%d of %d segments uploaded, segment %d deliberately missing",
		len(only), nSeg, missing)
	time.Sleep(4 * time.Second) // propagation to the read server

	// 2) The gap must be noticed.
	rep, err := Check(context.Background(), Options{Token: tok, Workers: 4, Dial: read})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Complete() {
		t.Fatal("the inventory reports complete although a segment is missing")
	}
	if len(rep.SegmentsLost) != 1 || rep.SegmentsLost[0] != missing {
		t.Fatalf("reported as missing: %v, expected [%d]", rep.SegmentsLost, missing)
	}
	t.Logf("inventory finds exactly segment %d", missing)

	// 3) Repost from the source, one generation higher.
	opts.OnlySegments = map[int]uint8{missing: 1}
	res, err := upload.Run(context.Background(), bytes.NewReader(plain), opts)
	if err != nil {
		t.Fatalf("repost: %v", err)
	}
	if res.Segments != 1 {
		t.Errorf("%d segments reposted, expected 1", res.Segments)
	}
	time.Sleep(4 * time.Second)

	// 4) Now everything must be there — the repaired piece in generation 1.
	rep, err = Check(context.Background(), Options{Token: tok, Workers: 4, Dial: read})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Complete() {
		t.Fatalf("still missing after the repair: %v", rep.SegmentsLost)
	}
	found := false
	for _, it := range rep.Repaired {
		if it.Kind == source.Segment && it.Index == missing && it.Gen == 1 {
			found = true
		}
	}
	if !found {
		t.Errorf("segment %d is not reported as generation 1: %+v", missing, rep.Repaired)
	}
	t.Logf("complete after the repost, segment %d sits in generation 1", missing)

	// 5) And the file must be readable again.
	conn, err := read()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	l, err := zipaes.NewLayout(tok.Password(), tok.Salt(), int64(tok.FileSize), tok.Extension)
	if err != nil {
		t.Fatal(err)
	}
	src := source.New(tok, conn)
	r := zipaes.NewReader(l, tok.BlockLen(), src.SegmentFunc())
	got := make([]byte, len(plain))
	if _, err := io.ReadFull(io.NewSectionReader(r, 0, int64(len(plain))), got); err != nil {
		t.Fatalf("reading: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatal("the file read back differs from the original")
	}
	t.Logf("%d bytes read back over %d article fetches, bit-identical", len(got), src.Probes)
}

// Without the generation search, a repaired segment would stay unfindable —
// the reader would treat it as lost even though it's sitting in Usenet.
func TestWithoutGenerationSearchFindsNothing(t *testing.T) {
	tok, err := token.New(1_000_000, 128, "mkv", 0)
	if err != nil {
		t.Fatal(err)
	}
	a := tok.SegmentID(3, 0)
	b := tok.SegmentID(3, 1)
	if a == b {
		t.Fatal("the generation doesn't change the message ID")
	}
	t.Logf("gen 0: %s", a)
	t.Logf("gen 1: %s", b)
}

func splitAccess(s string) (user, pass string) {
	if s == "" {
		return "", ""
	}
	user, pass, _ = strings.Cut(s, ":")
	return user, pass
}
