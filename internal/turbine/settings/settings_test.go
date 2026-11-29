package settings

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/appfile"
)

func TestMissingFileGivesTheDefaults(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "settings"))
	if err != nil {
		t.Fatal(err)
	}
	if s != Default() || s.Port != 8765 || !s.WebDAV {
		t.Errorf("got %+v, want port 8765 and WebDAV on", s)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "us3", "settings")
	want := Settings{Port: 9000, Mount: "/volume1/us3", WebDAV: false, Lang: "de",
		Password: "$argon2id$v=19$m=65536,t=3,p=4$c2FsdA$a2V5"}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// A key left out keeps its default: a file written by hand with only a
// port still has WebDAV on.
func TestAKeyLeftOutKeepsItsDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings")
	os.WriteFile(path, []byte("# mine\nPort = 9001\n"), 0o600)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Port != 9001 || !s.WebDAV {
		t.Errorf("got %+v", s)
	}
}

func TestLoadRejectsWhatItCannotRead(t *testing.T) {
	for _, content := range []string{
		"Port = 0\n", "Port = x\n", "WebDAV = maybe\n", "Language = fr\n", "Colour = red\n", "no equals sign\n",
	} {
		path := filepath.Join(t.TempDir(), "settings")
		os.WriteFile(path, []byte(content), 0o600)
		if _, err := Load(path); err == nil {
			t.Errorf("%q was accepted", strings.TrimSpace(content))
		}
	}
}

// docs/desktop-design.md §2.1: a double click shows the tray unless the
// settings say otherwise.
func TestTrayDefaultsToYesAndRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Tray {
		t.Fatal("no settings file, yet the tray is off")
	}
	s.Tray = false
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if back.Tray {
		t.Error("Tray = no did not survive a save and a load")
	}
	os.WriteFile(path, []byte("Tray = maybe\n"), 0o600)
	if _, err := Load(path); err == nil {
		t.Error("Tray = maybe was accepted")
	}
}

// The file a user already has must read and write as it always did
// (docs/shared-webui-design.md §4): the header, the keys aligned to the
// longest, an empty value as "Key = ".
func TestSaveWritesTheFileAsBefore(t *testing.T) {
	for _, c := range []struct {
		s    Settings
		want string
	}{
		{Default(), "# turbine serve: settings. Changed from the interface; editable by hand.\n" +
			"Port     = 8765\n" +
			"Mount    = \n" +
			"WebDAV   = yes\n" +
			"Language = \n" +
			"Password = \n" +
			"Tray     = yes\n"},
		{Settings{Port: 9000, Mount: "/volume1/us3 #2", WebDAV: false, Lang: "de",
			Password: "$argon2id$v=19$m=65536,t=3,p=4$c2FsdA$a2V5", Tray: false},
			"# turbine serve: settings. Changed from the interface; editable by hand.\n" +
				"Port     = 9000\n" +
				"Mount    = /volume1/us3 #2\n" +
				"WebDAV   = no\n" +
				"Language = de\n" +
				"Password = $argon2id$v=19$m=65536,t=3,p=4$c2FsdA$a2V5\n" +
				"Tray     = no\n"},
	} {
		path := filepath.Join(t.TempDir(), "settings")
		if err := Save(path, c.s); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(path)
		if string(got) != c.want {
			t.Errorf("file\n%s\nwant\n%s", got, c.want)
		}
	}
}

// A file edited by hand: CRLF, indentation, blank and comment lines, no
// spaces around "=", "#" inside a value, YES and No.
func TestLoadReadsAHandWrittenFileAsBefore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings")
	os.WriteFile(path, []byte("# mine\r\n\r\n  Port=9001  \r\n\tMount = /mnt/films #1 \r\n"+
		"   # indented comment\nWebDAV = NO\nLanguage =\nTray = Yes\n"), 0o600)
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{Port: 9001, Mount: "/mnt/films #1", WebDAV: false, Lang: "", Tray: true}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// Read line by line, the first wrong line is the one reported — a wrong
// value before a line without "=" included.
func TestLoadReportsTheFirstWrongLine(t *testing.T) {
	for content, line := range map[string]int{
		"Port = 9001\nColour = red\nno equals\n": 2,
		"Port = x\nno equals\n":                  1,
		"# c\nPort = 1\nno equals\nPort = x\n":   3,
		"\nTray = maybe\n":                       2,
	} {
		path := filepath.Join(t.TempDir(), "settings")
		os.WriteFile(path, []byte(content), 0o600)
		_, err := Load(path)
		var p appfile.Problem
		if !errors.As(err, &p) || p.Line != line {
			t.Errorf("%q: %v, want a problem on line %d", content, err, line)
		}
	}
}
