package config

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "pmpwrk.conf")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadsValuesAndComments(t *testing.T) {
	p := write(t, `
# A line that gets ignored
MainDir = /volume1/us3
InDir   = ${MainDir}/in     # there's a comment here too
DoneDir = ${MainDir}/done

Server.PostHost = post.example.net
Server.Port     = 563
Upload.Recovery = 10
Api.Bind        = 0.0.0.0:8666
`)
	c, _, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.InDir != "/volume1/us3/in" {
		t.Errorf("InDir = %q, expected /volume1/us3/in", c.InDir)
	}
	if c.DoneDir != "/volume1/us3/done" {
		t.Errorf("DoneDir = %q", c.DoneDir)
	}
	if c.Server.PostHost != "post.example.net" || c.Server.Port != 563 {
		t.Errorf("Server = %+v", c.Server)
	}
	if c.Upload.Recovery != 10 {
		t.Errorf("Recovery = %d, expected 10", c.Upload.Recovery)
	}
	if c.Api.Bind != "0.0.0.0:8666" {
		t.Errorf("Api.Bind = %q", c.Api.Bind)
	}
}

// The bridge to a secret manager: a value may come from the environment, so
// a manual start can still take US3_ACCESS from there.
func TestValueFromEnvironment(t *testing.T) {
	t.Setenv("US3_ACCESS", "user:secret")
	p := write(t, "Server.Access = ${US3_ACCESS}\n")
	c, _, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	u, pw := c.Credentials()
	if u != "user" || pw != "secret" {
		t.Errorf("Credentials = %q/%q, expected user/secret", u, pw)
	}
}

func TestUserAndPassSeparately(t *testing.T) {
	p := write(t, "Server.User = anna\nServer.Pass = s3cr3t-pass\n")
	c, _, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	u, pw := c.Credentials()
	if u != "anna" || pw != "s3cr3t-pass" {
		t.Errorf("Credentials = %q/%q", u, pw)
	}
}

// A password that ends up in a log by accident has been seen by the provider.
// So the config must not print itself in full.
func TestSecretsDoNotAppearInOutput(t *testing.T) {
	p := write(t, "Server.User = anna\nServer.Pass = s3cr3t-pass\nApi.Token = tok-abc\n")
	c, _, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	out := c.String()
	for _, forbidden := range []string{"s3cr3t-pass", "tok-abc"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("String() contains %q:\n%s", forbidden, out)
		}
	}
	if !strings.Contains(out, "anna") {
		t.Error("String() should show the username — that's not a secret")
	}
}

// Whoever can read the file can post and see every token.
func TestWarnsOnTooOpenPermissions(t *testing.T) {
	p := write(t, "Server.User = anna\n")
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	_, warnings, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(warnings) == 0 {
		t.Fatal("no warning about the file permissions")
	}
	if !strings.Contains(strings.Join(warnings, " "), "0644") {
		t.Errorf("warning doesn't name the permissions: %v", warnings)
	}
}

func TestUnknownKeyIsAnError(t *testing.T) {
	p := write(t, "Server.Hosst = typo\n")
	if _, _, err := Load(p); err == nil {
		t.Fatal("a typo in the key must be noticed, not silently ignored")
	}
}

func TestDefaultsWhenNothingIsSet(t *testing.T) {
	p := write(t, "")
	c, _, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Server.PostHost != "" || c.Server.ReadHost != "" {
		t.Errorf("a provider's host is a default: %+v", c.Server)
	}
	if c.Server.Port != 563 || c.Server.Connections != 8 {
		t.Errorf("Port/Connections = %d/%d, expected 563/8", c.Server.Port, c.Server.Connections)
	}
	if c.Upload.BlockSize != 375 || c.Upload.Recovery != 10 {
		t.Errorf("Upload defaults = %+v", c.Upload)
	}
	if c.Upload.Group != "alt.binaries.test" {
		t.Errorf("Group = %q", c.Upload.Group)
	}
}

// The shipped example is the first file anyone copies. An unknown key in it
// would turn the very first start into an error message.
func TestExampleFileParses(t *testing.T) {
	c, _, err := Load("../../../pmpwrk.conf.example")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.InDir != "/volume1/us3/in" {
		t.Errorf("InDir = %q, expected the MainDir substitution", c.InDir)
	}
	if c.Api.Bind != "0.0.0.0:8666" {
		t.Errorf("Api.Bind = %q", c.Api.Bind)
	}
}

// The overview must show the username no matter which spelling carries it.
// With US3_ACCESS the credentials arrive in one piece, and an empty "User"
// line next to "Password (set)" reads like a broken configuration.
func TestOverviewShowsTheUserFromAccess(t *testing.T) {
	p := write(t, "Server.Access = anna:s3cr3t-pass\n")
	c, _, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	out := c.String()
	if !strings.Contains(out, "anna") {
		t.Errorf("String() does not show the username from Access:\n%s", out)
	}
	if strings.Contains(out, "s3cr3t-pass") {
		t.Errorf("String() leaks the password:\n%s", out)
	}
}

func TestTheNewKeysHaveTheirDefaults(t *testing.T) {
	c, _, err := Load(write(t, "MainDir = /v\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Watch.Mode != ModeAuto {
		t.Errorf("Watch.Mode = %q; an existing installation must behave as before", c.Watch.Mode)
	}
	if c.Web.Password != "" || c.Web.Language != "" {
		t.Errorf("Web = %+v, want no password and the browser's language", c.Web)
	}
}

func TestDesktopTrayDefaultsToYes(t *testing.T) {
	if !Defaults().Desktop.Tray {
		t.Error("Desktop.Tray must default to yes")
	}
	c := Defaults()
	if err := c.set("Desktop.Tray", "no"); err != nil || c.Desktop.Tray {
		t.Errorf("set no: %v, Tray %v", err, c.Desktop.Tray)
	}
	if got := c.Value("Desktop.Tray"); got != "no" {
		t.Errorf("Value = %q, want no", got)
	}
}

func TestWatchModeAndLanguageTakeOnlyTheirValues(t *testing.T) {
	for _, line := range []string{"Watch.Mode = sometimes\n", "Web.Language = fr\n"} {
		if _, _, err := Load(write(t, line)); err == nil {
			t.Errorf("%q was accepted", line)
		}
	}
	c, _, err := Load(write(t, "Watch.Mode = manual\nWeb.Language = de\n"))
	if err != nil || c.Watch.Mode != ModeManual || c.Web.Language != "de" {
		t.Errorf("got %+v, %+v, %v", c.Watch, c.Web, err)
	}
}

func TestLockedNamesTheRawValueAndWhereItCameFrom(t *testing.T) {
	t.Setenv("US3_ACCESS", "user:secret")
	c, _, err := Load(write(t, "MainDir = /v\nInDir = ${MainDir}/in\nServer.Access = ${US3_ACCESS}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Locked("MainDir"); ok {
		t.Error("a literal counts as locked")
	}
	if l, ok := c.Locked("InDir"); !ok || l.Raw != "${MainDir}/in" || l.Env {
		t.Errorf("InDir: %+v, %v; want ${MainDir}/in from a key", l, ok)
	}
	if l, ok := c.Locked("Server.Access"); !ok || l.Raw != "${US3_ACCESS}" || !l.Env {
		t.Errorf("Server.Access: %+v, %v; want it from the environment", l, ok)
	}
	if _, ok := c.Locked("Server.Port"); ok {
		t.Error("a key the file lacks counts as locked")
	}
}

// An unknown ${NAME} stays as written; the page must not present that text
// as a value the environment supplied (docs/pumpwerk-ui-design.md §3).
func TestLockedTellsAnUnsetVariable(t *testing.T) {
	t.Setenv("PMPWRK_SET", "x")
	c, _, err := Load(write(t, "MainDir = /v\nInDir = ${MainDir}/in\nDoneDir = ${PMPWRK_SET}/done\nServer.Access = ${PMPWRK_SURELY_UNSET}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if l, _ := c.Locked("Server.Access"); !l.Env || !l.Unset {
		t.Errorf("Server.Access: %+v, want an unset environment name", l)
	}
	for _, key := range []string{"InDir", "DoneDir"} {
		if l, _ := c.Locked(key); l.Unset {
			t.Errorf("%s: %+v counts as unset", key, l)
		}
	}
}

// Value is what Save writes; set must read it back as the same value.
func TestValueWritesWhatSetReads(t *testing.T) {
	sample := map[string]string{
		"MainDir": "/m", "InDir": "/m/in", "DoneDir": "/m/done", "StateDir": "/m/state",
		"Watch.SettleSeconds": "45", "Watch.Mode": "manual",
		"Server.PostHost": "post.example.invalid", "Server.ReadHost": "read.example.invalid",
		"Server.Port": "119", "Server.Connections": "20",
		"Server.User": "anna", "Server.Pass": "pa#ss", "Server.Access": "anna:pa#ss",
		"Second.Check": "yes", "Second.Host": "news.second.example.invalid", "Second.Port": "443",
		"Second.Connections": "6", "Second.User": "bea", "Second.Pass": "se#cret",
		"Second.Access": "bea:se#cret", "Second.GraceHours": "48",
		"Upload.Group": "alt.binaries.test", "Upload.From": "probe <probe@example.invalid>",
		"Upload.BlockSize": "500", "Upload.Recovery": "5", "Upload.Retries": "2", "Upload.MaxRecoveryMB": "512",
		"Upload.Format": "2",
		"Api.Bind":      "127.0.0.1:9000", "Api.Token": "t0ken",
		"Web.Password": "$argon2id$v=19$m=65536,t=3,p=4$c2FsdA$a2V5", "Web.Language": "de",
		"Desktop.Tray": "no",
		"Script.Pre":   "/s/pre.sh", "Script.Post": "/s/post.sh", "Script.Notice": "/s/notice.sh", "Script.Timeout": "60",
		"Aftercare.IntervalHours": "24", "Aftercare.AutoRepost": "yes", "Aftercare.AutoRescue": "yes", "Aftercare.MaxReposts": "3",
	}
	if len(sample) != len(keys) {
		t.Fatalf("the sample has %d keys, keys has %d", len(sample), len(keys))
	}
	for _, key := range keys {
		c := Defaults()
		if err := c.set(key, sample[key]); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if got := c.Value(key); got != sample[key] {
			t.Errorf("%s: Value %q, set %q", key, got, sample[key])
		}
	}
}

// pmpwrk.conf.example is the reference for every key; a key it does not
// name is one nobody can find.
func TestTheExampleNamesEveryKey(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "pmpwrk.conf.example"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parse("pmpwrk.conf.example", data); err != nil {
		t.Fatalf("the example does not load: %v", err)
	}
	for _, key := range keys {
		if !regexp.MustCompile(`(?m)^#?\s*` + regexp.QuoteMeta(key) + `\s*=`).Match(data) {
			t.Errorf("the example does not name %s", key)
		}
	}
}

func TestSecondDefaultsAreOff(t *testing.T) {
	c := Defaults()
	if c.Second.On() || c.Second.Port != 563 || c.Second.Connections != 4 || c.Second.GraceHours != 24 {
		t.Errorf("Second = %+v", c.Second)
	}
}

func TestSecondNeedsTheSwitchAndAHost(t *testing.T) {
	for _, tc := range []struct {
		check bool
		host  string
		on    bool
	}{{false, "", false}, {true, "", false}, {false, "h.example.invalid", false}, {true, "h.example.invalid", true}} {
		s := SecondConfig{Check: tc.check, Host: tc.host}
		if s.On() != tc.on {
			t.Errorf("Check %v, Host %q: On %v, want %v", tc.check, tc.host, s.On(), tc.on)
		}
	}
}

func TestSecondServerCarriesTheAccess(t *testing.T) {
	t.Setenv("SECOND_ACCESS", "u:p")
	c, _, err := Load(write(t, "Second.Host = b.example.invalid\nSecond.Port = 119\nSecond.Connections = 2\nSecond.Access = ${SECOND_ACCESS}\nSecond.GraceHours = 12\n"))
	if err != nil {
		t.Fatal(err)
	}
	srv := c.Second.Server()
	if u, p := srv.Credentials(); u != "u" || p != "p" {
		t.Errorf("credentials %q, %q", u, p)
	}
	if srv.ReadHost != "b.example.invalid" || srv.PostHost != srv.ReadHost || srv.Port != 119 || srv.Connections != 2 {
		t.Errorf("Server() = %+v", srv)
	}
	if c.Second.Grace() != 12*time.Hour {
		t.Errorf("Grace %v", c.Second.Grace())
	}
	if _, ok := c.Locked("Second.Access"); !ok {
		t.Error("Second.Access should be locked")
	}
}

func TestTheOverviewNamesTheSecondOnlyWhenOn(t *testing.T) {
	c := Defaults()
	if strings.Contains(c.String(), "Second") {
		t.Errorf("off, yet named:\n%s", c.String())
	}
	c.Second = SecondConfig{Check: true, Host: "b.example.invalid", Port: 563, Connections: 4, User: "bea", Pass: "se-cret"}
	out := c.String()
	var line string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "Second") {
			line = l
		}
	}
	for _, want := range []string{"b.example.invalid", "563", "4", "bea", "(set)"} {
		if !strings.Contains(line, want) {
			t.Errorf("line %q lacks %q", line, want)
		}
	}
	if strings.Contains(out, "se-cret") {
		t.Error("the password is in the overview")
	}
}

// Scripts must not inherit what the credentials were read from
// (docs/scripts.md): SecretEnv names it, also through a key in between.
func TestSecretEnvNamesTheCredentialSources(t *testing.T) {
	t.Setenv("PMPWRK_T_ACCESS", "u:p")
	t.Setenv("PMPWRK_T_PASS", "x")
	t.Setenv("PMPWRK_T_TOKEN", "y")
	t.Setenv("PMPWRK_T_GROUP", "alt.test")
	c, _, err := Load(write(t, "Server.Access = ${PMPWRK_T_ACCESS}\n"+
		"Second.Pass = pre-${PMPWRK_T_PASS}\n"+
		"Api.Token = ${PMPWRK_T_TOKEN}\n"+
		"Second.Access = ${Api.Token}\n"+
		"Server.Pass = ${PMPWRK_T_SURELY_UNSET}\n"+
		"Upload.Group = ${PMPWRK_T_GROUP}\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := c.SecretEnv()
	slices.Sort(got)
	if want := []string{"PMPWRK_T_ACCESS", "PMPWRK_T_PASS", "PMPWRK_T_TOKEN"}; !slices.Equal(got, want) {
		t.Errorf("SecretEnv = %v, want %v", got, want)
	}
	if got := Defaults().SecretEnv(); len(got) != 0 {
		t.Errorf("without a file: %v", got)
	}
}

func TestScriptNoticeIsEmptyByDefault(t *testing.T) {
	if Defaults().Script.Notice != "" {
		t.Error("Script.Notice must default to empty: no script runs unless asked")
	}
}

// The page's password and the API token open pmpwrk itself; a script must
// not inherit what they were read from either.
func TestSecretEnvNamesThePasswordAndTheTokenSources(t *testing.T) {
	t.Setenv("PMPWRK_T_WEBPASS", "w")
	t.Setenv("PMPWRK_T_APITOKEN", "a")
	c, _, err := Load(write(t, "Web.Password = ${PMPWRK_T_WEBPASS}\nApi.Token = ${PMPWRK_T_APITOKEN}\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := c.SecretEnv()
	slices.Sort(got)
	if want := []string{"PMPWRK_T_APITOKEN", "PMPWRK_T_WEBPASS"}; !slices.Equal(got, want) {
		t.Errorf("SecretEnv = %v, want %v", got, want)
	}
}

func TestTheOverviewNamesTheNoticeScriptOnlyWhenSet(t *testing.T) {
	c := Defaults()
	c.Script.Pre, c.Script.Post = "/s/pre.sh", "/s/post.sh"
	if out := c.String(); !strings.Contains(out, "Scripts    pre=/s/pre.sh post=/s/post.sh\n") || strings.Contains(out, "notice") {
		t.Errorf("without Script.Notice:\n%s", out)
	}
	c.Script.Notice = "/s/red.sh"
	if out := c.String(); !strings.Contains(out, "Scripts    pre=/s/pre.sh post=/s/post.sh notice=/s/red.sh\n") {
		t.Errorf("with Script.Notice:\n%s", out)
	}
}

func TestALineWithoutAssignmentKeepsItsContentOutOfTheError(t *testing.T) {
	for content, secret := range map[string]string{
		"Api.Token tok-abc\n":                            "tok-abc",
		"Api.Token tok-abc==\n":                          "tok-abc", // base64 padding: the = splits inside the token
		"Server.Pass\ttok-abc=x\n":                       "tok-abc",
		"dG9rZW4=\n":                                     "dG9rZW4", // a bare padded base64 value
		"$argon2id$v=19$m=65536,t=3,p=4$c2FsdA$aGFzaA\n": "argon2id",
		"Api.Token:abc=def\n":                            "abc",
	} {
		_, _, err := Load(write(t, content))
		if err == nil {
			t.Errorf("%q: loaded, want an error", content)
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%q: error echoes the value: %v", content, err)
		}
		if !strings.Contains(err.Error(), ":1:") {
			t.Errorf("%q: error does not name the line: %v", content, err)
		}
	}
}

// A misspelt key is named, so the person finds the line.
func TestAnUnknownKeyIsNamed(t *testing.T) {
	for _, content := range []string{"Server.Prot = 119\n", "OutDir = /x\n"} {
		_, _, err := Load(write(t, content))
		if err == nil || !strings.Contains(err.Error(), "unknown key") {
			t.Errorf("%q: %v, want an unknown key", content, err)
		}
	}
}

func TestEveryKeyLooksLikeAKey(t *testing.T) {
	for _, k := range keys {
		if !looksLikeKey(k) {
			t.Errorf("%s does not look like a key", k)
		}
	}
}

func TestLoadRefusesNumbersOutOfTheirRange(t *testing.T) {
	for _, content := range []string{
		"Second.GraceHours = 0\n",
		"Server.Port = -1\n",
		"Server.Connections = 101\n",
	} {
		_, _, err := Load(write(t, content))
		if err == nil {
			t.Errorf("%q: loaded, want a range error", content)
			continue
		}
		var inv *Invalid
		if !errors.As(err, &inv) || inv.Reason != OutOfRange {
			t.Errorf("%q: error %v is not a range refusal", content, err)
		}
		if !strings.Contains(err.Error(), ":1:") {
			t.Errorf("%q: error does not name the line: %v", content, err)
		}
	}
	c, _, err := Load(write(t, "Second.GraceHours = 1\n"))
	if err != nil || c.Second.GraceHours != 1 {
		t.Errorf("GraceHours 1 inside the range: %v, %+v", err, c)
	}
}

// Upload.Format applies to single files only; a folder is always version 2.
func TestUploadFormatAcceptsOneAndTwo(t *testing.T) {
	if f := Defaults().Upload.Format; f != 1 {
		t.Errorf("default Upload.Format = %d, want 1", f)
	}
	for _, want := range []int{1, 2} {
		c, _, err := Load(write(t, "Upload.Format = "+string(rune('0'+want))+"\n"))
		if err != nil {
			t.Fatalf("Upload.Format = %d: %v", want, err)
		}
		if c.Upload.Format != want {
			t.Errorf("Upload.Format = %d read as %d", want, c.Upload.Format)
		}
	}
	for _, bad := range []string{"0", "3", "-1"} {
		_, _, err := Load(write(t, "Upload.Format = "+bad+"\n"))
		var inv *Invalid
		if !errors.As(err, &inv) || inv.Reason != OutOfRange {
			t.Errorf("Upload.Format = %s: error %v, want a range refusal", bad, err)
		}
	}
}
