package handler

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDesktopExecRoundTrips(t *testing.T) {
	cmd := []string{"/opt/my turbine/turbine", "open", "-library", `/home/a/"x" $y \z 100%`}
	link := "nzblnk:?t=A&h=b"
	got := expandDesktop(desktopSplit(desktopExec(cmd)+" %u"), link)
	if want := append(slices.Clone(cmd), link); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestExpandDesktopFieldCodes(t *testing.T) {
	link := "nzblnk:?t=A&h=b"
	for exec, want := range map[string][]string{
		"nzbmonkey %u":           {"nzbmonkey", link},
		"nzbmonkey --icon %i %U": {"nzbmonkey", "--icon", link},
		"nzbmonkey":              {"nzbmonkey", link},
		`sh -c "echo 100%%" %f`:  {"sh", "-c", "echo 100%", link},
	} {
		if got := expandDesktop(desktopSplit(exec), link); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", exec, got, want)
		}
	}
}

func testXDG(t *testing.T, f *fakeRun) xdg {
	return xdg{run: f.run, start: f.start, dataHome: t.TempDir(), dataDirs: []string{t.TempDir()}}
}

func TestXDGClaimWritesTheDesktopFile(t *testing.T) {
	f := &fakeRun{}
	x := testXDG(t, f)
	if err := x.Claim("us3test", []string{"/opt/turbine", "open"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(x.dataHome, "applications", "turbine-us3test.desktop"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Exec=/opt/turbine open %u\n", "MimeType=x-scheme-handler/us3test;\n", "NoDisplay=true\n"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("no %q in\n%s", want, data)
		}
	}
	last := f.calls[len(f.calls)-1]
	if !slices.Equal(last, []string{"xdg-mime", "default", "turbine-us3test.desktop", "x-scheme-handler/us3test"}) {
		t.Errorf("last call %q", last)
	}
}

func TestXDGReleaseHandsBackAndRemovesTheDesktopFile(t *testing.T) {
	f := &fakeRun{}
	x := testXDG(t, f)
	if err := x.Claim("us3test", []string{"/opt/turbine", "open"}); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	if err := x.Release("us3test", "nzbmonkey.desktop"); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if !slices.Equal(last, []string{"xdg-mime", "default", "nzbmonkey.desktop", "x-scheme-handler/us3test"}) {
		t.Errorf("last call %q", last)
	}
	if _, err := os.Stat(filepath.Join(x.dataHome, "applications", desktopID("us3test"))); !os.IsNotExist(err) {
		t.Error("turbine's .desktop file survived")
	}
}

func TestXDGReleaseWithoutPredecessorOnlyRemovesTheFile(t *testing.T) {
	f := &fakeRun{}
	x := testXDG(t, f)
	if err := x.Claim("us3test", []string{"/opt/turbine", "open"}); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	if err := x.Release("us3test", ""); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 0 {
		t.Errorf("calls %q, want none", f.calls)
	}
	if _, err := os.Stat(filepath.Join(x.dataHome, "applications", desktopID("us3test"))); !os.IsNotExist(err) {
		t.Error("turbine's .desktop file survived")
	}
}

func TestXDGReleaseWithoutAFileIsFine(t *testing.T) {
	x := testXDG(t, &fakeRun{})
	if err := x.Release("us3test", ""); err != nil {
		t.Errorf("got %v", err)
	}
}

func TestXDGWithoutXdgMimeIsUnsupported(t *testing.T) {
	f := &fakeRun{reply: func([]string) ([]byte, error) {
		return nil, fmt.Errorf("xdg-mime: %w", exec.ErrNotFound)
	}}
	if _, err := testXDG(t, f).Current("us3test"); err != ErrUnsupported {
		t.Errorf("got %v", err)
	}
}

func TestXDGForwardFindsThePredecessorInTheDataDirs(t *testing.T) {
	f := &fakeRun{}
	x := testXDG(t, f)
	apps := filepath.Join(x.dataDirs[0], "applications")
	os.MkdirAll(apps, 0o755)
	entry := "[Desktop Entry]\nName=NZB Monkey\nExec=/usr/bin/nzbmonkey --quiet %u\n\n[Desktop Action x]\nExec=wrong\n"
	os.WriteFile(filepath.Join(apps, "nzbmonkey.desktop"), []byte(entry), 0o644)

	link := "nzblnk:?t=A&h=b"
	if err := x.Forward("nzbmonkey.desktop", link); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[0]; !slices.Equal(got, []string{"/usr/bin/nzbmonkey", "--quiet", link}) {
		t.Errorf("got %q", got)
	}
}

func TestXDGNotifyEndsTheOptions(t *testing.T) {
	f := &fakeRun{}
	testXDG(t, f).Notify("turbine", "-rm is a title")
	if got := f.calls[0]; !slices.Equal(got, []string{"notify-send", "--", "turbine", "-rm is a title"}) {
		t.Errorf("got %q", got)
	}
}

// An empty Exec= must not end with turbine starting the link itself as a
// program — and quoting it, password and all, in the error.
func TestXDGForwardRefusesAnEmptyExec(t *testing.T) {
	for _, exec := range []string{"Exec=", "Exec=%u"} {
		f := &fakeRun{}
		x := testXDG(t, f)
		dir := filepath.Join(x.dataHome, "applications")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "empty.desktop"), []byte("[Desktop Entry]\nType=Application\n"+exec+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := x.Forward("empty.desktop", "nzblnk:?t=A&h=b&p=secret"); err == nil {
			t.Errorf("%s: no error", exec)
		}
		if len(f.calls) != 0 {
			t.Errorf("%s: started %q", exec, f.calls)
		}
	}
}
