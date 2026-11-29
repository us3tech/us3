package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func loaded(t *testing.T, content string) *Config {
	t.Helper()
	c, _, err := Load(write(t, content))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func onDisk(t *testing.T, c *Config) string {
	t.Helper()
	b, err := os.ReadFile(c.Path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The expected files are literals: a CRLF or a missing last line ending is
// visible here, invisible in a testdata file.
func TestSaveChangesOnlyTheLinesOfChangedKeys(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		changes  map[string]string
		want     string
	}{{
		name: "alignment and comments stay",
		in: "# head\n\nMainDir  = /v\nInDir    = ${MainDir}/in     # incoming\n" +
			"Server.Port        = 563\nServer.Connections = 8   # the account's limit\n",
		changes: map[string]string{"Server.Port": "119", "Server.Connections": "20"},
		want: "# head\n\nMainDir  = /v\nInDir    = ${MainDir}/in     # incoming\n" +
			"Server.Port        = 119\nServer.Connections = 20   # the account's limit\n",
	}, {
		name:    "a # without a space before it is part of a password",
		in:      "Server.Pass = old\n",
		changes: map[string]string{"Server.Pass": "pa#ss"},
		want:    "Server.Pass = pa#ss\n",
	}, {
		name:    "a missing key is appended, after a last line without an ending",
		in:      "MainDir = /v",
		changes: map[string]string{"Watch.Mode": "manual", "Web.Language": "de"},
		want:    "MainDir = /v\nWatch.Mode = manual\nWeb.Language = de\n",
	}, {
		name:    "CRLF stays CRLF, also for an appended key",
		in:      "MainDir = /v\r\nServer.PostHost = a.example.invalid\r\n",
		changes: map[string]string{"Server.PostHost": "b.example.invalid", "Watch.Mode": "manual"},
		want:    "MainDir = /v\r\nServer.PostHost = b.example.invalid\r\nWatch.Mode = manual\r\n",
	}, {
		name:    "an empty value gets one, a comment after it stays a comment",
		in:      "Script.Pre     =\nWeb.Password = # set on the page\n",
		changes: map[string]string{"Script.Pre": "/s/pre.sh", "Web.Password": "h"},
		want:    "Script.Pre     = /s/pre.sh\nWeb.Password = h # set on the page\n",
	}, {
		name:    "a value can be emptied",
		in:      "Script.Post = /s/post.sh\n",
		changes: map[string]string{"Script.Post": ""},
		want:    "Script.Post = \n",
	}, {
		name:    "a key that stands twice changes where Load reads it",
		in:      "Server.Port = 563\nServer.Port = 119\n",
		changes: map[string]string{"Server.Port": "443"},
		want:    "Server.Port = 563\nServer.Port = 443\n",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			c := loaded(t, tc.in)
			next, err := Save(c, tc.changes)
			if err != nil {
				t.Fatal(err)
			}
			if got := onDisk(t, c); got != tc.want {
				t.Errorf("file\n%q\nwant\n%q", got, tc.want)
			}
			again, _, err := Load(c.Path)
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range keys {
				if next.Value(key) != again.Value(key) {
					t.Errorf("%s: Save returned %q, Load reads %q", key, next.Value(key), again.Value(key))
				}
			}
			for key, want := range tc.changes {
				if got := again.Value(key); got != want {
					t.Errorf("%s = %q after the save, want %q", key, got, want)
				}
			}
		})
	}
}

// pmpwrk.conf.example is the foreign reference: a round trip that changes
// nothing leaves it byte for byte.
func TestARoundTripLeavesTheExampleByteIdentical(t *testing.T) {
	t.Setenv("US3_ACCESS", "user:secret")
	example, err := os.ReadFile(filepath.Join("..", "..", "..", "pmpwrk.conf.example"))
	if err != nil {
		t.Fatal(err)
	}
	c := loaded(t, string(example))
	same := map[string]string{}
	for _, key := range keys {
		if _, ok := c.raw[key]; !ok {
			continue
		}
		if _, locked := c.Locked(key); !locked {
			same[key] = c.Value(key)
		}
	}
	if _, err := Save(c, same); err != nil {
		t.Fatal(err)
	}
	if got := onDisk(t, c); got != string(example) {
		t.Errorf("the example changed:\n%s", firstLineDiff(string(example), got))
	}
}

func firstLineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := range max(len(w), len(g)) {
		var a, b string
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			b = g[i]
		}
		if a != b {
			return "line " + strconv.Itoa(i+1) + ": want " + strconv.Quote(a) + ", got " + strconv.Quote(b)
		}
	}
	return "line endings differ"
}

func TestSaveRefusesAHandEdit(t *testing.T) {
	c := loaded(t, "Server.Port = 563\n")
	if err := os.WriteFile(c.Path, []byte("Server.Port = 564\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(c, map[string]string{"Server.Port": "119"}); !errors.Is(err, ErrHandEdited) {
		t.Fatalf("err %v, want ErrHandEdited", err)
	}
	if got := onDisk(t, c); got != "Server.Port = 564\n" {
		t.Errorf("the hand edit was overwritten: %q", got)
	}
}

func TestSaveAfterSaveIsNoHandEdit(t *testing.T) {
	c := loaded(t, "Server.Port = 563\n")
	next, err := Save(c, map[string]string{"Server.Port": "119"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Save(next, map[string]string{"Server.Port": "120"}); err != nil {
		t.Fatalf("a second save after the first: %v", err)
	}
	if got := onDisk(t, c); got != "Server.Port = 120\n" {
		t.Errorf("file %q", got)
	}
}

// Validation first: a failed save leaves the file as it was.
func TestSaveChecksEveryValueBeforeItWrites(t *testing.T) {
	c := loaded(t, "Server.PostHost = a.example.invalid\nServer.Port = 563\n")
	_, err := Save(c, map[string]string{"Server.PostHost": "b.example.invalid", "Server.Port": "0"})
	var inv *Invalid
	if !errors.As(err, &inv) || inv.Key != "Server.Port" || inv.Reason != OutOfRange || inv.Min != 1 || inv.Max != 65535 {
		t.Fatalf("err %#v, want Server.Port out of 1..65535", err)
	}
	if got := onDisk(t, c); got != "Server.PostHost = a.example.invalid\nServer.Port = 563\n" {
		t.Errorf("a failed save wrote %q", got)
	}
}

func TestSaveRefusesWhatTheFileCannotHold(t *testing.T) {
	c := loaded(t, "Server.Pass = old\n")
	for value, reason := range map[string]Reason{
		"a\nb": Control, "a\x7fb": Control,
		"${X}": Placeholder,
		"a #b": Comment, "#ab": Comment, "a\t#b": Comment,
	} {
		_, err := Save(c, map[string]string{"Server.Pass": value})
		var inv *Invalid
		if !errors.As(err, &inv) || inv.Reason != reason {
			t.Errorf("%q: err %v, want reason %d", value, err, reason)
		}
	}
	for key, value := range map[string]string{
		"Server.PostHost": "", "Watch.Mode": "sometimes", "Server.Connections": "many", "Watch.SettleSeconds": "-1",
	} {
		if _, err := Save(c, map[string]string{key: value}); err == nil {
			t.Errorf("%s = %q was accepted", key, value)
		}
	}
	if got := onDisk(t, c); got != "Server.Pass = old\n" {
		t.Errorf("file %q", got)
	}
}

func TestSaveRefusesALockedKey(t *testing.T) {
	c := loaded(t, "MainDir = /v\nInDir = ${MainDir}/in\n")
	_, err := Save(c, map[string]string{"InDir": "/elsewhere"})
	var inv *Invalid
	if !errors.As(err, &inv) || inv.Key != "InDir" || inv.Reason != Locked {
		t.Fatalf("err %v, want InDir locked", err)
	}
	if _, err := Save(c, map[string]string{"MainDir": "/w"}); err != nil {
		t.Fatalf("the key a lock derives from: %v", err)
	}
	if again, _, _ := Load(c.Path); again.InDir != "/w/in" {
		t.Errorf("InDir %q, want it to follow MainDir", again.InDir)
	}
}

// A done directory equal to the source would put an uploaded file back in
// the source, and automatic mode would post it again.
func TestTheDoneDirectoryMustDifferFromTheSource(t *testing.T) {
	c := loaded(t, "InDir = /v/in\nDoneDir = /v/done\n")
	_, err := Save(c, map[string]string{"DoneDir": "/v/in/"})
	var inv *Invalid
	if !errors.As(err, &inv) || inv.Key != "DoneDir" || inv.Reason != SameAsSource {
		t.Fatalf("err %v, want DoneDir same as the source", err)
	}
}

// The same directory under another name is the same directory: a link to
// it, or another case of its name on a volume that ignores case.
func TestSaveRefusesTheSourceUnderAnotherName(t *testing.T) {
	root := t.TempDir()
	in, done := filepath.Join(root, "in"), filepath.Join(root, "done")
	os.Mkdir(in, 0o700)
	os.Mkdir(done, 0o700)
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(in, alias); err != nil {
		t.Skip("no symlinks here:", err)
	}
	aliases := []string{alias}
	if _, err := os.Stat(filepath.Join(root, "IN")); err == nil {
		aliases = append(aliases, filepath.Join(root, "IN"))
	}
	for _, other := range aliases {
		c := loaded(t, "InDir = "+in+"\nDoneDir = "+done+"\n")
		_, err := Save(c, map[string]string{"DoneDir": other})
		var inv *Invalid
		if !errors.As(err, &inv) || inv.Key != "DoneDir" || inv.Reason != SameAsSource {
			t.Errorf("DoneDir %s: err %v, want same as the source", other, err)
		}
	}
}

func TestSaveLeavesTheFileTheOwnersAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permissions")
	}
	c := loaded(t, "Server.Port = 563\n")
	os.Chmod(c.Path, 0o644)
	if _, err := Save(c, map[string]string{"Server.Port": "119"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(c.Path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode().Perm())
	}
}

func TestSaveKeepsTheBytesOfAnUnchangedKey(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		changes  map[string]string
	}{
		{"no space around the equals sign", "Server.Port=563\n", map[string]string{"Server.Port": "563"}},
		{"a raw text that reads differently", "Server.Port = 0563\n", map[string]string{"Server.Port": "0563"}},
		{"a locked key, raw", "MainDir = /v\nInDir = ${MainDir}/in\n", map[string]string{"InDir": "${MainDir}/in"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := loaded(t, tc.in)
			if _, err := Save(c, tc.changes); err != nil {
				t.Fatal(err)
			}
			if got := onDisk(t, c); got != tc.in {
				t.Errorf("file %q, want it unchanged %q", got, tc.in)
			}
		})
	}
}

// Comparing a guess with the resolved value would let a form probe a secret
// written as ${NAME}: only the raw text counts as unchanged.
func TestSaveGivesNoOracleForALockedValue(t *testing.T) {
	c := loaded(t, "MainDir = /v\nInDir = ${MainDir}/in\n")
	_, err := Save(c, map[string]string{"InDir": "/v/in"})
	var inv *Invalid
	if !errors.As(err, &inv) || inv.Reason != Locked {
		t.Fatalf("err %v, want InDir locked", err)
	}
}
