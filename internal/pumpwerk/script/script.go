// Package script runs the processing scripts before and after an upload,
// after the model of NZBGet: the metadata sits in the environment as
// US3_* variables.
//
// About the token: it's deliberately passed along — without it a script
// couldn't write the upload down, and that's exactly what it's for. But that
// also gives the script the key to the file (Spec §2). The script directory
// and its permissions are therefore security-relevant, and the script's
// output is logged, the token itself is not.
package script

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// Env is the metadata the script gets to see.
type Env struct {
	Event     string // "pre", "post" or "red"
	JobID     string
	Source    string
	Size      int64
	Token     string
	Group     string
	Status    string
	Error     string
	Segments  int
	PAR2Parts int
	Duration  time.Duration
	Reason    string // why the upload is red, at "red"
}

// secretVars are the credential variables a manual start carries (see
// docs/daemon-analysis.md §8). The script gets the token — that's its job — but not
// the server password: with it, someone could post under this account, which
// the token alone doesn't allow.
var secretVars = []string{"US3_ACCESS", "NNTP_USER", "NNTP_PASS", "US3_API_TOKEN"}

// inherited is the service's environment minus the credentials: the fixed
// names and those in secret.
func inherited(secret []string) []string {
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if hidden(runtime.GOOS, name, secret) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// credentialSuffixes catch credentials whose names the service can't know:
// a second provider's access variable, a password, a token.
var credentialSuffixes = []string{"_ACCESS", "_PASS", "_PASSWORD", "_TOKEN"}

// hidden reports whether name is a credential variable: one of the fixed
// names, one in secret, or any name ending in a credential suffix. Windows
// looks variables up regardless of case — `${US3_ACCESS}` resolves from
// us3_access — so the filter must match the same way there.
func hidden(goos, name string, secret []string) bool {
	match := func(n string) bool { return n == name }
	check := name
	if goos == "windows" {
		match = func(n string) bool { return strings.EqualFold(n, name) }
		check = strings.ToUpper(name)
	}
	for _, suf := range credentialSuffixes {
		if strings.HasSuffix(check, suf) {
			return true
		}
	}
	return slices.ContainsFunc(secretVars, match) || slices.ContainsFunc(secret, match)
}

func (u Env) vars() []string {
	return []string{
		"US3_EVENT=" + u.Event,
		"US3_JOB_ID=" + u.JobID,
		"US3_SOURCE=" + u.Source,
		"US3_SIZE=" + strconv.FormatInt(u.Size, 10),
		"US3_TOKEN=" + u.Token,
		"US3_GROUP=" + u.Group,
		"US3_STATUS=" + u.Status,
		"US3_ERROR=" + u.Error,
		"US3_SEGMENTS=" + strconv.Itoa(u.Segments),
		"US3_PAR2_PARTS=" + strconv.Itoa(u.PAR2Parts),
		"US3_DURATION=" + strconv.FormatInt(int64(u.Duration/time.Second), 10),
		"US3_REASON=" + u.Reason,
	}
}

// Run starts the script and waits for it to end. An empty path means: no
// script configured, nothing to do.
//
// The exit code becomes the error. For the pre-script, that's its veto
// power: whatever ends with ≠ 0 there doesn't get uploaded.
//
// secret names further variables the script must not inherit: those the
// configuration resolved its credentials from (config.SecretEnv).
func Run(ctx context.Context, path string, u Env, timeout time.Duration, log *slog.Logger, secret ...string) error {
	if path == "" {
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("script %s", path), err)
	}
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}

	run, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := command(run, path)
	cmd.Env = append(inherited(secret), u.vars()...)
	// The script often sits next to the data; a fixed working directory
	// saves it from having to guess where it was started.
	cmd.Dir = os.TempDir()
	// A net for anything that survives the cancel: stop waiting for the pipes.
	cmd.WaitDelay = 5 * time.Second
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output

	cleanup, err := start(cmd)
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("script %s", path), err)
	}
	err = cmd.Wait()
	cleanup()

	// The log is served at /log in desktop mode; an echoed token must not land there.
	text := redact(output.String(), u.Token)
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line != "" {
			log.Info("script", "event", u.Event, "job", u.JobID, "output", line)
		}
	}

	if run.Err() == context.DeadlineExceeded {
		return errors.New(i18n.Tf("script %s ran longer than %s and was terminated", path, timeout))
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return errors.New(i18n.Tf("script %s ended with code %d", path, ee.ExitCode()))
		}
		return fmt.Errorf("%s: %w", i18n.Tf("script %s", path), err)
	}
	return nil
}

// redact replaces the token in text, also in the encodings a script is
// likely to pass it on in — the share token is the key to the upload.
func redact(text, token string) string {
	if token == "" {
		return text
	}
	b := []byte(token)
	for _, form := range []string{
		token,
		url.QueryEscape(token),
		url.PathEscape(token),
		// Each padded form before its raw one, its prefix: else the
		// padding stays behind the mark.
		base64.StdEncoding.EncodeToString(b),
		base64.RawStdEncoding.EncodeToString(b),
		base64.URLEncoding.EncodeToString(b),
		base64.RawURLEncoding.EncodeToString(b),
	} {
		text = strings.ReplaceAll(text, form, "us3…")
	}
	return text
}

func command(ctx context.Context, path string) *exec.Cmd {
	a := argv(runtime.GOOS, path)
	return exec.CommandContext(ctx, a[0], a[1:]...)
}

// argv is the command line for the script at path on goos
// (docs/release-design.md §3.1): Windows cannot start a .ps1 by itself,
// everything else starts directly.
func argv(goos, path string) []string {
	if goos == "windows" && strings.EqualFold(filepath.Ext(path), ".ps1") {
		return []string{"powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", path}
	}
	return []string{path}
}
