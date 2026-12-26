package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/source"
)

func store(t *testing.T) *Store {
	t.Helper()
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCreateAndRead(t *testing.T) {
	s := store(t)
	a, err := s.Create("/volume1/us3/in/film.mkv", 12_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == "" {
		t.Fatal("job without ID")
	}
	if a.Status != Pending {
		t.Errorf("Status = %q, expected %q", a.Status, Pending)
	}
	if a.Created.IsZero() {
		t.Error("Created is not set")
	}

	b, err := s.Read(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Source != a.Source || b.Size != a.Size {
		t.Errorf("read %+v, written %+v", b, a)
	}
}

// The token must be on disk before the first article goes out. Otherwise
// articles would lie unfindable in Usenet after a crash.
func TestTokenSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	s1, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s1.Create("/in/film.mkv", 1000)
	if err != nil {
		t.Fatal(err)
	}
	a.Token = "us3AQFTyRl_MyxolNxIdFOprr8od"
	a.Status = Running
	if err := s1.Write(a); err != nil {
		t.Fatal(err)
	}

	s2, err := NewStore(dir) // as after a restart
	if err != nil {
		t.Fatal(err)
	}
	b, err := s2.Read(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.Token != a.Token {
		t.Errorf("Token = %q, expected %q", b.Token, a.Token)
	}
	if b.Status != Running {
		t.Errorf("Status = %q, expected %q", b.Status, Running)
	}
}

func TestAllNewestFirst(t *testing.T) {
	s := store(t)
	var ids []string
	for _, name := range []string{"a.mkv", "b.mkv", "c.mkv"} {
		a, err := s.Create("/in/"+name, 100)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	all, err := s.All()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("%d jobs, expected 3", len(all))
	}
	if all[0].ID != ids[2] {
		t.Errorf("first job is %q, expected the most recently created %q", all[0].ID, ids[2])
	}
}

// A half-written job after a power loss would be worse than none at all —
// hence temp+rename.
func TestWriteIsAtomic(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Create("/in/film.mkv", 100)
	if err != nil {
		t.Fatal(err)
	}
	a.Token = "us3xyz"
	if err := s.Write(a); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Errorf("temporary file %q was left behind", e.Name())
		}
	}
}

func TestBitmapNextToTheJob(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Create("/in/film.mkv", 100)
	if err != nil {
		t.Fatal(err)
	}
	a.NSeg, a.NPar2 = 40, 4
	if err := s.Write(a); err != nil {
		t.Fatal(err)
	}
	b, err := s.Bitmap(a)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, total := b.Count(source.Segment); total != 40 {
		t.Errorf("bitmap knows %d segments, expected 40", total)
	}
	if _, err := os.Stat(filepath.Join(dir, a.ID+".bits")); err != nil {
		t.Errorf("bitmap file is missing: %v", err)
	}
}

func TestUnknownIDIsAnError(t *testing.T) {
	s := store(t)
	if _, err := s.Read("does-not-exist"); err == nil {
		t.Fatal("reading an unknown ID must fail")
	}
}

// A path separator in the ID would be a way out of the directory. The store
// itself assigns IDs, but Read accepts whatever the API hands it.
func TestIDWithPathIsRejected(t *testing.T) {
	s := store(t)
	for _, bad := range []string{"../secret", "a/b", "..", ""} {
		if _, err := s.Read(bad); err == nil {
			t.Errorf("Read(%q) should have failed", bad)
		}
	}
}

// A job written before version 2 has no format and is version 1; a folder
// job keeps its format, its file count and the entries the scan skipped.
func TestTheFormatDefaultsToOne(t *testing.T) {
	s := store(t)
	old, err := s.Create("/in/film.mkv", 1000)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(s.Dir(), old.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"format"`) || strings.Contains(string(raw), `"files"`) || strings.Contains(string(raw), `"skipped"`) {
		t.Errorf("a version 1 job writes version 2 fields: %s", raw)
	}
	if v := old.Version(); v != 1 {
		t.Errorf("Version() = %d without a format, want 1", v)
	}

	folder, err := s.Create("/in/Film", 5000)
	if err != nil {
		t.Fatal(err)
	}
	folder.Format, folder.Files, folder.Skipped = 2, 3, 1
	if err := s.Write(folder); err != nil {
		t.Fatal(err)
	}
	back, err := s.Read(folder.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.Version() != 2 || back.Files != 3 || back.Skipped != 1 {
		t.Errorf("read back format %d, files %d, skipped %d", back.Format, back.Files, back.Skipped)
	}
}
