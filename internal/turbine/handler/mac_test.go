package handler

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func testMac(t *testing.T, f *fakeRun) mac {
	return mac{run: f.run, apps: filepath.Join(t.TempDir(), "Applications"), app: "US3Test.app", bundleID: "invalid.us3.test", missing: `turbine is "gone" \ here`}
}

// macReply acts like the real tools: osacompile leaves a bundle behind,
// the JXA scripts answer.
func macReply(current, status string) func([]string) ([]byte, error) {
	return func(c []string) ([]byte, error) {
		switch {
		case c[0] == "/usr/bin/osacompile":
			return nil, os.MkdirAll(filepath.Join(c[2], "Contents"), 0o755)
		case slices.Contains(c, jxaCurrent):
			return []byte(current + "\n"), nil
		case slices.Contains(c, jxaSetDefault):
			return []byte(status + "\n"), nil
		}
		return nil, nil
	}
}

func TestMacClaimBuildsRegistersAndSets(t *testing.T) {
	f := &fakeRun{reply: macReply("", "0")}
	m := testMac(t, f)
	if err := m.Claim("us3test", []string{"/opt/turbine", "open"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.dest()); err != nil {
		t.Errorf("no bundle at %s", m.dest())
	}
	var joined []string
	for _, c := range f.calls {
		joined = append(joined, strings.Join(c, " "))
	}
	all := strings.Join(joined, "\n")
	for _, want := range []string{
		"CFBundleIdentifier -string invalid.us3.test",
		"LSUIElement -bool true",
		`"CFBundleURLSchemes":["us3test"]`,
		lsregister + " -f " + m.dest(),
		jxaSetDefault + " us3test invalid.us3.test",
		// The notice for a missing binary is compiled into the applet.
		appleString(m.missing),
	} {
		if !strings.Contains(all, want) {
			t.Errorf("no call with %q in\n%s", want, all)
		}
	}
	// Built beside the destination; nothing of the build stays.
	entries, _ := os.ReadDir(m.apps)
	if len(entries) != 1 {
		t.Errorf("%s holds %d entries", m.apps, len(entries))
	}
}

func TestMacClaimReplacesAnOldBundle(t *testing.T) {
	f := &fakeRun{reply: macReply("", "0")}
	m := testMac(t, f)
	stale := filepath.Join(m.dest(), "stale")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.Claim("us3test", []string{"/opt/turbine", "open"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("old bundle survived")
	}
}

func TestMacClaimFailsOnARefusal(t *testing.T) {
	m := testMac(t, &fakeRun{reply: macReply("", "-54")})
	var refused RefusedError
	if err := m.Claim("us3test", []string{"/opt/turbine"}); !errors.As(err, &refused) || refused.Status != "-54" {
		t.Errorf("err = %v, want a RefusedError with OSStatus -54", err)
	}
}

func TestMacCurrentAndOwn(t *testing.T) {
	m := testMac(t, &fakeRun{reply: macReply("com.newslazer.client", "0")})
	got, err := m.Current("us3test")
	if err != nil || got != "com.newslazer.client" {
		t.Errorf("got %q, %v", got, err)
	}
	if m.Own(got) || !m.Own("INVALID.us3.test") {
		t.Error("Own wrong")
	}
}

func TestMacForwardAndNotifyPassArgumentsUntouched(t *testing.T) {
	f := &fakeRun{}
	m := testMac(t, f)
	link := `nzblnk:?t=A "B" & C&h=abc`
	m.Forward("com.newslazer.client", link)
	m.Notify("turbine", `Say "hi" \ done`)
	if got := f.calls[0]; !slices.Equal(got, []string{"/usr/bin/open", "-b", "com.newslazer.client", link}) {
		t.Errorf("forward %q", got)
	}
	if got := f.calls[1]; got[len(got)-1] != `Say "hi" \ done` || got[len(got)-2] != "turbine" {
		t.Errorf("notify %q", got)
	}
}

func TestAppletSourceQuotesThePath(t *testing.T) {
	src := appletSource([]string{`/Users/a "b"\c/turbine`, "open"}, "gone")
	if !strings.Contains(src, `quoted form of "/Users/a \"b\"\\c/turbine"`) {
		t.Errorf("source:\n%s", src)
	}
	if !strings.Contains(src, "quoted form of theURL") || !strings.Contains(src, "try") {
		t.Errorf("source:\n%s", src)
	}
}

// A binary that is gone makes sh exit 126 or 127, and turbine never runs to
// say so: the applet has to (docs/webdav-design.md §7). Every other failure
// turbine has reported itself.
func TestAppletSourceReportsAMissingBinary(t *testing.T) {
	msg := `turbine "moved" \ away`
	src := appletSource([]string{"/opt/turbine", "open"}, msg)
	for _, want := range []string{
		"on error number n",
		"n is 126 or n is 127",
		"display notification " + appleString(msg) + ` with title "turbine"`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("no %q in source:\n%s", want, src)
		}
	}
}

// osacompile is the reference for AppleScript syntax. It compiles only,
// registers nothing.
func TestAppletSourceCompiles(t *testing.T) {
	if runtime.GOOS != "darwin" || testing.Short() {
		t.Skip("needs osacompile")
	}
	out := filepath.Join(t.TempDir(), "Probe.app")
	src := appletSource([]string{`/Users/a "b"\c/turbine`, "open", "-library", "/tmp/x y"}, `turbine "moved" \ away`)
	if msg, err := exec.Command("/usr/bin/osacompile", "-o", out, "-e", src).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s\n%s", err, msg, src)
	}
}

func TestMacReleaseHandsBackAndDeregisters(t *testing.T) {
	f := &fakeRun{reply: macReply("", "0")}
	m := testMac(t, f)
	if err := os.MkdirAll(m.dest(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.Release("us3test", "com.newslazer.client"); err != nil {
		t.Fatal(err)
	}
	var joined []string
	for _, c := range f.calls {
		joined = append(joined, strings.Join(c, " "))
	}
	all := strings.Join(joined, "\n")
	for _, want := range []string{
		jxaSetDefault + " us3test com.newslazer.client",
		lsregister + " -u " + m.dest(),
	} {
		if !strings.Contains(all, want) {
			t.Errorf("no call with %q in\n%s", want, all)
		}
	}
	if _, err := os.Stat(m.dest()); err == nil {
		t.Error("applet directory survived")
	}
}

func TestMacReleaseWithoutPredecessorOnlyDeregisters(t *testing.T) {
	f := &fakeRun{reply: macReply("", "0")}
	m := testMac(t, f)
	if err := os.MkdirAll(m.dest(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.Release("us3test", ""); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		if slices.Contains(c, jxaSetDefault) {
			t.Errorf("set default called although there was no predecessor: %q", c)
		}
	}
	last := f.calls[len(f.calls)-1]
	if !slices.Equal(last, []string{lsregister, "-u", m.dest()}) {
		t.Errorf("last call %q", last)
	}
	if _, err := os.Stat(m.dest()); err == nil {
		t.Error("applet directory survived")
	}
}

func TestBundleOf(t *testing.T) {
	for exe, want := range map[string]string{
		"/Applications/turbine.app/Contents/MacOS/turbine":   "/Applications/turbine.app",
		"/Applications/turbine 2.app/Contents/MacOS/turbine": "/Applications/turbine 2.app",
		"/usr/local/bin/turbine":                             "",
	} {
		if got := BundleOf(exe); got != want {
			t.Errorf("BundleOf(%q) = %q, want %q", exe, got, want)
		}
	}
}

// macReplyWithID answers plutil -extract CFBundleIdentifier with id, and
// otherwise behaves like macReply.
func macReplyWithID(current, status, id string) func([]string) ([]byte, error) {
	base := macReply(current, status)
	return func(c []string) ([]byte, error) {
		if len(c) > 1 && c[0] == "/usr/bin/plutil" && c[1] == "-extract" {
			return []byte(id + "\n"), nil
		}
		return base(c)
	}
}

// docs/desktop-design.md §4.1: from a bundle, no applet — the bundle itself.
func TestClaimFromABundleSetsTheBundleAsDefault(t *testing.T) {
	f := &fakeRun{reply: macReply("", "0")}
	m := testMac(t, f)
	m.bundle = filepath.Join(t.TempDir(), "turbine 2.app")
	m.appID = "com.example.turbine"
	if err := os.MkdirAll(filepath.Join(m.bundle, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.Claim("us3test", []string{"/opt/turbine", "open"}); err != nil {
		t.Fatal(err)
	}
	var joined []string
	for _, c := range f.calls {
		if c[0] == "/usr/bin/osacompile" {
			t.Errorf("osacompile called in bundle mode: %q", c)
		}
		joined = append(joined, strings.Join(c, " "))
	}
	all := strings.Join(joined, "\n")
	for _, want := range []string{
		lsregister + " -f " + m.bundle,
		jxaSetDefault + " us3test com.example.turbine",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("no call with %q in\n%s", want, all)
		}
	}
}

func TestClaimFromABundleRemovesTheOldApplet(t *testing.T) {
	f := &fakeRun{reply: macReplyWithID("", "0", "invalid.us3.test")}
	m := testMac(t, f)
	m.bundle = filepath.Join(t.TempDir(), "turbine 2.app")
	m.appID = "com.example.turbine"
	old := filepath.Join(m.apps, "turbine.app")
	if err := os.MkdirAll(filepath.Join(old, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.Claim("us3test", []string{"/opt/turbine", "open"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("old applet survived")
	}
	var deregistered bool
	for _, c := range f.calls {
		if slices.Equal(c, []string{lsregister, "-u", old}) {
			deregistered = true
		}
	}
	if !deregistered {
		t.Errorf("no lsregister -u for old applet in %v", f.calls)
	}
}

// The app is installed right where the applet used to live, and must never
// be mistaken for it.
func TestTheAppIsNeverTakenForTheOldApplet(t *testing.T) {
	f := &fakeRun{reply: macReplyWithID("", "0", "invalid.us3.test")}
	m := testMac(t, f)
	m.bundle = filepath.Join(m.apps, "turbine.app")
	m.appID = "invalid.us3.test.app"
	if err := os.MkdirAll(filepath.Join(m.bundle, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.Claim("us3test", []string{"/opt/turbine", "open"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.bundle); err != nil {
		t.Error("the app itself was removed")
	}
	for _, c := range f.calls {
		if slices.Equal(c, []string{lsregister, "-u", m.bundle}) {
			t.Errorf("unexpected lsregister -u on the app itself: %q", c)
		}
	}
}

// An old applet must count as turbine, or Release could hand the scheme
// back to a bundle that has since been deleted.
func TestTheOldAppletCountsAsTurbine(t *testing.T) {
	m := mac{bundleID: "us3.turbine", appID: "com.example.turbine"}
	if !m.Own("us3.turbine") || !m.Own(m.appID) {
		t.Error("Own does not recognise both the old applet and the current bundle")
	}
}

func TestReleaseFromABundleOnlySetsThePredecessor(t *testing.T) {
	f := &fakeRun{reply: macReply("", "0")}
	m := testMac(t, f)
	m.bundle = filepath.Join(t.TempDir(), "turbine.app")
	m.appID = "com.example.turbine"
	if err := os.MkdirAll(filepath.Join(m.bundle, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.Release("us3test", "com.newslazer.client"); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %v, want exactly one", f.calls)
	}
	if want := []string{"/usr/bin/osascript", "-l", "JavaScript", "-e", jxaSetDefault, "us3test", "com.newslazer.client"}; !slices.Equal(f.calls[0], want) {
		t.Errorf("call = %q, want %q", f.calls[0], want)
	}
	if _, err := os.Stat(m.bundle); err != nil {
		t.Error("the bundle was removed")
	}
}

// Without a predecessor, LaunchServices has nothing to fall back to
// (docs/desktop-design.md §4): the bundle stays the handler and Release
// says why.
func TestReleaseFromABundleWithoutPredecessorReportsErrNoPredecessor(t *testing.T) {
	f := &fakeRun{reply: macReply("", "0")}
	m := testMac(t, f)
	m.bundle = filepath.Join(t.TempDir(), "turbine.app")
	m.appID = "com.example.turbine"
	if err := os.MkdirAll(filepath.Join(m.bundle, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.Release("us3test", ""); !errors.Is(err, ErrNoPredecessor) {
		t.Errorf("err = %v, want ErrNoPredecessor", err)
	}
	if len(f.calls) != 0 {
		t.Errorf("calls = %v, want none", f.calls)
	}
	if _, err := os.Stat(m.bundle); err != nil {
		t.Error("the bundle was removed")
	}
}

// Reading is harmless: nothing changes in LaunchServices.
func TestMacCurrentReadsLaunchServices(t *testing.T) {
	if runtime.GOOS != "darwin" || testing.Short() {
		t.Skip("needs LaunchServices")
	}
	m := mac{run: execRun}
	if got, err := m.Current("https"); err != nil || got == "" {
		t.Errorf("https: %q, %v", got, err)
	}
	if got, err := m.Current("us3-no-such-scheme"); err != nil || got != "" {
		t.Errorf("unknown scheme: %q, %v", got, err)
	}
}
