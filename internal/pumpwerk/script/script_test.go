package script

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func script(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hook.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+content), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestSetsTheMetadataInTheEnvironment(t *testing.T) {
	out := filepath.Join(t.TempDir(), "seen.txt")
	s := script(t, `env | grep '^US3_' | sort > "`+out+`"`)

	u := Env{
		Event: "post", JobID: "20260910-120000-abcdef",
		Source: "/in/film.mkv", Size: 12345,
		Token: "us3AQFT", Group: "alt.binaries.test",
		Status: "done", Segments: 42, PAR2Parts: 4,
		Duration: 90 * time.Second, Reason: "One segment missing.",
	}
	if err := Run(context.Background(), s, u, 10*time.Second, quiet()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	seen := string(b)
	for _, want := range []string{
		"US3_EVENT=post",
		"US3_JOB_ID=20260910-120000-abcdef",
		"US3_SOURCE=/in/film.mkv",
		"US3_SIZE=12345",
		"US3_TOKEN=us3AQFT",
		"US3_GROUP=alt.binaries.test",
		"US3_STATUS=done",
		"US3_SEGMENTS=42",
		"US3_PAR2_PARTS=4",
		"US3_DURATION=90",
		"US3_REASON=One segment missing.",
	} {
		if !strings.Contains(seen, want) {
			t.Errorf("%s is missing from the environment:\n%s", want, seen)
		}
	}
}

// The pre-script's veto power: exit ≠ 0 means "don't upload this file".
func TestExitCodeBecomesAnError(t *testing.T) {
	s := script(t, "exit 3\n")
	err := Run(context.Background(), s, Env{Event: "pre"}, 10*time.Second, quiet())
	if err == nil {
		t.Fatal("exit 3 should have given an error")
	}
	if !strings.Contains(err.Error(), "3") {
		t.Errorf("the exit code is missing from the message: %v", err)
	}
}

// A hanging script must not block the queue.
func TestTimeoutEndsTheScript(t *testing.T) {
	s := script(t, "sleep 30\n")
	start := time.Now()
	err := Run(context.Background(), s, Env{Event: "post"}, 200*time.Millisecond, quiet())
	if err == nil {
		t.Fatal("the timeout should have kicked in")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("only aborted after %s — the timeout isn't taking effect", d)
	}
}

func TestEmptyPathDoesNothing(t *testing.T) {
	if err := Run(context.Background(), "", Env{}, time.Second, quiet()); err != nil {
		t.Errorf("without a script nothing should happen: %v", err)
	}
}

func TestMissingScriptGivesAnError(t *testing.T) {
	err := Run(context.Background(), "/does/not/exist.sh", Env{}, time.Second, quiet())
	if err == nil {
		t.Fatal("a configured but missing script must be noticed")
	}
}

func TestAbortViaContext(t *testing.T) {
	s := script(t, "sleep 30\n")
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	err := Run(ctx, s, Env{}, time.Minute, quiet())
	if err == nil {
		t.Fatal("the abort should have taken effect")
	}
	if !errors.Is(err, context.Canceled) && !strings.Contains(err.Error(), "aborted") {
		t.Logf("error was: %v", err) // the exact form is secondary
	}
}

// A script gets the token — that's its purpose. It must not get the server
// password: with that, anyone could post under this account, which the token
// alone doesn't allow.
func TestCredentialsStayOutOfTheScript(t *testing.T) {
	t.Setenv("US3_ACCESS", "user:secret")
	t.Setenv("NNTP_PASS", "another-secret")
	t.Setenv("HOME_SHOULD_SURVIVE", "yes")

	out := filepath.Join(t.TempDir(), "seen.txt")
	s := script(t, "printf '%s|%s|%s|%s' \"$US3_ACCESS\" \"$NNTP_PASS\" "+
		"\"$HOME_SHOULD_SURVIVE\" \"$US3_TOKEN\" > "+out+"\n")

	if err := Run(context.Background(), s, Env{Event: "post", Token: "us3abc"}, time.Minute, quiet()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Split(string(b), "|")
	if fields[0] != "" || fields[1] != "" {
		t.Errorf("the script saw the credentials: %q", b)
	}
	if fields[2] != "yes" {
		t.Errorf("the rest of the environment must stay: %q", b)
	}
	if fields[3] != "us3abc" {
		t.Errorf("the token has to reach the script: %q", b)
	}
}

// A script that starts children must not leave them behind on a timeout — on
// a NAS a forgotten ffmpeg keeps running for hours and holds the file open.
func TestTimeoutAlsoKillsTheChildren(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "child-was-here.txt")
	s := script(t, "(sleep 1; echo here > "+marker+") &\nsleep 30\n")

	if err := Run(context.Background(), s, Env{Event: "post"}, 100*time.Millisecond, quiet()); err == nil {
		t.Fatal("the timeout should have kicked in")
	}
	time.Sleep(1500 * time.Millisecond) // longer than the child would need
	if _, err := os.Stat(marker); err == nil {
		t.Error("the child survived the timeout and kept working")
	}
}

func TestTheTokenStaysOutOfTheLog(t *testing.T) {
	var logged bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logged, nil))
	s := script(t, "echo \"token is $US3_TOKEN\"\n")
	u := Env{Event: "post", JobID: "j1", Token: "us3SECRETTOKEN"}
	if err := Run(context.Background(), s, u, 10*time.Second, log); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logged.String(), "us3SECRETTOKEN") {
		t.Errorf("the token is in the log: %s", logged.String())
	}
	if !strings.Contains(logged.String(), "token is ") {
		t.Errorf("the line itself is gone from the log: %s", logged.String())
	}
}

// A script that encodes the token on its way out must not slip it past the
// filter: the share token is the key to the upload.
func TestTheEncodedTokenStaysOutOfTheLog(t *testing.T) {
	var logged bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logged, nil))
	s := script(t, "printf %s \"$US3_TOKEN\" | base64\n")
	const token = "us3SECRETTOKEN"
	u := Env{Event: "post", JobID: "j1", Token: token}
	if err := Run(context.Background(), s, u, 10*time.Second, log); err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{token, base64.StdEncoding.EncodeToString([]byte(token))} {
		if strings.Contains(logged.String(), leak) {
			t.Errorf("the log carries %q: %s", leak, logged.String())
		}
	}
	if !strings.Contains(logged.String(), "output=") {
		t.Errorf("the line itself is gone from the log: %s", logged.String())
	}
}

// The names config resolved the credentials from are filtered too, whatever
// they are called (docs/scripts.md).
func TestRunHidesTheNamedSecrets(t *testing.T) {
	t.Setenv("SECOND_CREDS", "u:secret")
	t.Setenv("OTHER_SURVIVES", "yes")
	out := filepath.Join(t.TempDir(), "seen.txt")
	s := script(t, "printf '%s|%s' \"$SECOND_CREDS\" \"$OTHER_SURVIVES\" > "+out+"\n")
	if err := Run(context.Background(), s, Env{Event: "red"}, time.Minute, quiet(), "SECOND_CREDS"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "|yes" {
		t.Errorf("the script saw %q, want only the other variable", b)
	}
}

// Unpadded base64 (base64 -w0 | tr -d =, Go's RawStdEncoding) is hidden too,
// and a padded form leaves no stray = behind its mark.
func TestRedactHidesEveryBase64Form(t *testing.T) {
	const token = "us3>>>???toke" // + and / in base64, and padded with ==
	b := []byte(token)
	for _, form := range []string{
		base64.StdEncoding.EncodeToString(b),
		base64.RawStdEncoding.EncodeToString(b),
		base64.URLEncoding.EncodeToString(b),
		base64.RawURLEncoding.EncodeToString(b),
	} {
		if got := redact("x "+form+" y", token); got != "x us3… y" {
			t.Errorf("%s: redacted to %q", form, got)
		}
	}
}

func TestHiddenCoversCredentialSuffixes(t *testing.T) {
	for _, n := range []string{"PROVIDER_ACCESS", "SECOND_ACCESS", "NNTP_PASS", "MY_PASSWORD", "PMPWRK_TOKEN"} {
		if !hidden("linux", n, nil) {
			t.Errorf("%s not hidden", n)
		}
	}
	if hidden("linux", "PATH", nil) || hidden("linux", "ACCESS_LOG", nil) {
		t.Error("over-hidden")
	}
	if !hidden("windows", "second_access", nil) {
		t.Error("windows must ignore case")
	}
}
