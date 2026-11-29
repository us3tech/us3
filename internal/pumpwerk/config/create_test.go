package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCreateWritesAFileThatLoads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pmpwrk.conf")
	main := filepath.Join(dir, "pmpwrk")
	if err := Create(path, main); err != nil {
		t.Fatal(err)
	}
	c, warnings, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings %q; the file must be the owner's alone", warnings)
	}
	if c.MainDir != main || c.InDir != filepath.Join(main, "in") || c.DoneDir != filepath.Join(main, "done") || c.StateDir != filepath.Join(main, "state") {
		t.Errorf("dirs %q %q %q %q", c.MainDir, c.InDir, c.DoneDir, c.StateDir)
	}
	for _, key := range []string{"InDir", "DoneDir", "StateDir"} {
		if l, ok := c.Locked(key); !ok || l.Env {
			t.Errorf("%s: %+v, %v; want it derived from MainDir", key, l, ok)
		}
	}
	if c.Api.Bind != "127.0.0.1:8666" {
		t.Errorf("Api.Bind %q; a fresh desktop installation must not be open to the network", c.Api.Bind)
	}
	if len(c.Api.Token) < 32 {
		t.Errorf("token %d characters", len(c.Api.Token))
	}
	if c.Watch.Mode != ModeManual {
		t.Errorf("Watch.Mode %q; nothing should go out unasked", c.Watch.Mode)
	}
	if user, pass := c.Credentials(); user != "" || pass != "" {
		t.Error("the first file carries credentials")
	}
	for _, dir := range []string{c.InDir, c.DoneDir} {
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			t.Errorf("%s was not created: %v", dir, err)
		}
	}
	d := Defaults()
	if c.Server != (ServerConfig{PostHost: d.Server.PostHost, ReadHost: d.Server.ReadHost, Port: d.Server.Port, Connections: d.Server.Connections}) {
		t.Errorf("server %+v, want today's defaults", c.Server)
	}
}

func TestCreateLeavesAnExistingFileAlone(t *testing.T) {
	path := write(t, "MainDir = /mine\n")
	if err := Create(path, "/other"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("err %v, want fs.ErrExist", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "MainDir = /mine\n" {
		t.Errorf("file %q", b)
	}
}

func TestTwoFirstFilesGetTwoTokens(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.conf"), filepath.Join(dir, "b.conf")
	Create(a, dir)
	Create(b, dir)
	ca, _, _ := Load(a)
	cb, _, _ := Load(b)
	if ca.Api.Token == cb.Api.Token {
		t.Error("two installations share a token")
	}
}

// The first file explains the keys as the example does; a key added to
// the example and forgotten here would be one a desktop user never sees.
func TestTheFirstFileNamesEveryKey(t *testing.T) {
	c, err := parse("first.conf", []byte(first))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		if _, ok := c.raw[key]; !ok && key != "Server.Access" && key != "Second.Access" {
			t.Errorf("first.conf does not set %s", key)
		}
	}
}

func TestCreateRefusesAMainDirTheFileCannotHold(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a path with a line break is a Unix thing")
	}
	path := filepath.Join(t.TempDir(), "pmpwrk.conf")
	if err := Create(path, "/a\nServer.Port = 1"); err == nil {
		t.Error("a MainDir with a line break was written")
	}
}
