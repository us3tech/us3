package main

import (
	"bytes"
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/sevenz"
	"github.com/us3tech/us3/internal/shared/token"
)

func folderWith(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Holiday.2026")
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func v2TokenFor(t *testing.T, tree *sevenz.Tree) token.Token {
	t.Helper()
	size, err := sevenz.StreamSize(tree.Entries)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := token.NewV2(uint64(size), 375, 10)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// A repost scans a folder as the service did for the upload: a hidden
// name left behind by a file manager changes nothing.
func TestRepostScansAFolderAsTheServiceDoes(t *testing.T) {
	dir := folderWith(t, map[string]string{"film.mkv": "picture", "subs/film.srt": "words"})
	tree, err := daemon.ScanFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	tok := v2TokenFor(t, tree)
	if err := os.WriteFile(filepath.Join(dir, ".DS_Store"), []byte("finder"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := repostSource(dir, tok)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got.Entries) != 2 {
		t.Fatalf("tree %+v, want the two files", got)
	}
}

// Only the unchanged source yields byte-identical segments (Spec §6): a
// folder that now makes another stream is refused before anything is posted.
func TestRepostRefusesAFolderThatMakesAnotherStream(t *testing.T) {
	dir := folderWith(t, map[string]string{"film.mkv": "picture"})
	tree, err := daemon.ScanFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	tok := v2TokenFor(t, tree)
	if err := os.WriteFile(filepath.Join(dir, "extra.nfo"), []byte("more"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = repostSource(dir, tok)
	if err == nil || !strings.HasPrefix(err.Error(), "The source "+dir+" now makes a stream of") ||
		!strings.HasSuffix(err.Error(), "it is no longer the same source.") {
		t.Errorf("err %v, want the service's sentence naming the folder", err)
	}
}

// A single file uploaded as version 2 is reposted from that file, and a
// folder never stands in for a version 1 file.
func TestRepostTakesTheFileOfAV2UploadAndNoFolderForV1(t *testing.T) {
	dir := folderWith(t, map[string]string{"clip.mkv": "picture"})
	file := filepath.Join(dir, "clip.mkv")
	tree, err := sevenz.ScanFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := repostSource(file, v2TokenFor(t, tree)); err != nil || got == nil {
		t.Errorf("a single file as version 2: %v", err)
	}
	v1, err := token.New(7, 375, "mkv", 10)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := repostSource(file, v1); err != nil || got != nil {
		t.Errorf("a version 1 file: tree %v, %v", got, err)
	}
	if _, err := repostSource(dir, v1); err == nil {
		t.Error("a folder was taken for a version 1 upload")
	}
}

// uploadedFolder posts a v2 folder into a stand-in server, as the service
// would, and returns the run that reposts it from there.
func uploadedFolder(t *testing.T) (repostRun, *nntptest.Server, token.Token) {
	t.Helper()
	srv, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	film := make([]byte, 600_000)
	rand.New(rand.NewSource(8)).Read(film)
	dir := folderWith(t, map[string]string{"film.mkv": string(film), "film.nfo": "A film.\n"})
	tree, err := daemon.ScanFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	size, err := sevenz.StreamSize(tree.Entries)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := token.NewV2(uint64(size), 128, 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upload.Run(context.Background(), nil, upload.Options{
		Token: tok, Group: "alt.binaries.test", From: "us3 <us3@example.invalid>", Workers: 1,
		Poster: func() (upload.Articles, error) { return srv.Dial() },
		Tree:   tree, Retries: -1,
	}); err != nil {
		t.Fatal(err)
	}
	host, port := srv.HostPort()
	acc := &cli.Access{PostHost: host, ReadHost: host, Port: port, Plain: true}
	return repostRun{acc: acc, tok: tok, group: "alt.binaries.test", from: "us3 <us3@example.invalid>",
		file: dir, workers: 2, bodies: true}, srv, tok
}

// A lost data segment and a directory segment down to one copy: the
// command reposts the one from the folder and copies the other (Spec §13.7).
func TestRepostCommandPostsCopies(t *testing.T) {
	r, srv, tok := uploadedFolder(t)
	srv.Remove(tok.SegmentID(0, 1), tok.SegmentID(1, 0))
	var out, msgs bytes.Buffer
	if err := r.run(context.Background(), &out, &msgs); err != nil {
		t.Fatalf("%v\n%s", err, msgs.String())
	}
	if !srv.Has(tok.SegmentID(1, 1)) {
		t.Error("the lost segment was not reposted under generation 1")
	}
	if !srv.Has(tok.SegmentID(0, 2)) {
		t.Errorf("no second copy of segment 0 under generation 2:\n%s", msgs.String())
	}
	if !strings.Contains(msgs.String(), "1 directory segments copied into a further generation.") {
		t.Errorf("the copy is not reported:\n%s", msgs.String())
	}
}

// Nothing lost, but a directory segment down to one copy is not complete.
func TestRepostCommandDoesNotCallAThinDirectoryComplete(t *testing.T) {
	r, srv, tok := uploadedFolder(t)
	srv.Remove(tok.SegmentID(0, 1))
	var out, msgs bytes.Buffer
	if err := r.run(context.Background(), &out, &msgs); err != nil {
		t.Fatalf("%v\n%s", err, msgs.String())
	}
	if strings.Contains(msgs.String(), "nothing is missing.") {
		t.Errorf("a thin directory is called complete:\n%s", msgs.String())
	}
	if !srv.Has(tok.SegmentID(0, 2)) {
		t.Errorf("no second copy of segment 0 under generation 2:\n%s", msgs.String())
	}
}
