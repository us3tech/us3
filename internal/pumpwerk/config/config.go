// Package config reads the service's settings from a file in the style of
// NZBGet: one assignment per line, `#` comments, `${NAME}` substitutes a
// previously defined key or an environment variable.
//
// Why a file and not the environment: a system service starts after a reboot
// without a session, and a secret manager needs an unlocked keyring
// (docs/daemon-analysis.md §8). The ${NAME} substitution is the bridge — a
// manual start can take US3_ACCESS from the environment and still keep the
// secret out of the file.
package config

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/i18n"
)

type ServerConfig struct {
	PostHost    string
	ReadHost    string
	Port        int
	User        string
	Pass        string
	Access      string // "user:pass" in one piece, an alternative to User/Pass
	Connections int
}

// SecondConfig is the optional account at another provider that confirms
// every upload (docs/pumpwerk-second-provider-design.md §1). It only reads.
type SecondConfig struct {
	Check       bool
	Host        string
	Port        int
	User, Pass  string
	Access      string // "user:pass", as Server.Access
	Connections int
	GraceHours  int
}

// On is false for a switch without a host: there is nothing to ask.
func (s SecondConfig) On() bool { return s.Check && s.Host != "" }

func (s SecondConfig) Server() ServerConfig {
	return ServerConfig{
		PostHost: s.Host, ReadHost: s.Host, Port: s.Port,
		User: s.User, Pass: s.Pass, Access: s.Access, Connections: s.Connections,
	}
}

func (s SecondConfig) Grace() time.Duration { return time.Duration(s.GraceHours) * time.Hour }

type UploadConfig struct {
	Group     string
	From      string
	BlockSize int
	Recovery  int
	Retries   int

	// MaxRecoveryMB is the budget the PAR2 recovery blocks may occupy. A set
	// that doesn't fit is computed in several passes over the source rather
	// than turning the job down, so a small value costs time, not the job.
	// 0 means the memory actually available decides.
	MaxRecoveryMB int

	// Format is the token version for a single file, 1 or 2; a folder is
	// always version 2 (Spec §13).
	Format int
}

type ApiConfig struct {
	Bind  string
	Token string
}

// The two modes of the source directory (docs/pumpwerk-ui-design.md §4).
const (
	ModeAuto   = "auto"   // a file that lands is enqueued on its own
	ModeManual = "manual" // the source page lists it and someone adds it
)

type WatchConfig struct {
	Mode string

	// SettleSeconds is the time the file size must stay unchanged before the
	// file counts as fully landed. Over SMB, a large file sits incomplete for
	// minutes.
	SettleSeconds int
}

// WebConfig is the interface's own: the password as turbine keeps it, and
// the language the pages speak.
type WebConfig struct {
	Password string // argon2id hash; empty for none
	Language string // "", "en" or "de"; empty lets the browser decide
}

// DesktopConfig is what pmpwrk does when it runs on a desktop session
// (docs/pumpwerk-tray-design.md §2).
type DesktopConfig struct {
	Tray bool // the menu bar icon; yes by default
}

type AftercareConfig struct {
	// IntervalHours is the gap between two checks per job. 0 turns aftercare
	// off.
	IntervalHours int

	// AutoRepost automatically reposts what's missing from the source.
	AutoRepost bool

	// AutoRescue lets the service rebuild lost segments from the PAR2 set
	// when the source is gone, and repost them. Off by default, and
	// deliberately so: a rescue fetches practically the whole upload back
	// out of Usenet, tens of gigabytes to recover a few megabytes
	// (internal/pumpwerk/rescue).
	AutoRescue bool

	// MaxReposts caps how often a job may be reposted. Posted articles are
	// not retrievable; a bug in loss detection must not fill up Usenet
	// overnight.
	MaxReposts int
}

type ScriptConfig struct {
	Pre  string
	Post string
	// Notice runs once per upload that turns red
	// (docs/pumpwerk-aftercare-design.md §4).
	Notice  string
	Timeout int // seconds
}

type Config struct {
	Path     string
	MainDir  string
	InDir    string
	DoneDir  string
	StateDir string

	Server ServerConfig
	Second SecondConfig
	Upload UploadConfig
	Api    ApiConfig
	Watch  WatchConfig
	Script ScriptConfig
	Web    WebConfig

	Desktop DesktopConfig

	Aftercare AftercareConfig

	// What Load saw, for Save (docs/pumpwerk-ui-design.md §3): the file's
	// bytes, to notice a hand edit, each key's text before ${…} was
	// resolved, whether a name in it came from the environment, and whether
	// one was set nowhere, and the environment names each key drew from.
	loaded   []byte
	raw      map[string]string
	fromEnv  map[string]bool
	unset    map[string]bool
	envNames map[string][]string
}

// String prints the settings without the secrets. A password that once stood
// in a log has been seen by the provider.
func (c *Config) String() string {
	var b strings.Builder
	b.WriteString(i18n.Tf("File       %s\n", c.Path))
	b.WriteString(i18n.Tf("MainDir    %s\n", c.MainDir))
	b.WriteString(i18n.Tf("InDir      %s\n", c.InDir))
	b.WriteString(i18n.Tf("DoneDir    %s\n", c.DoneDir))
	b.WriteString(i18n.Tf("StateDir   %s\n", c.StateDir))
	b.WriteString(i18n.Tf("Server     %s (post) / %s (read), port %d, %d connections\n",
		c.Server.PostHost, c.Server.ReadHost, c.Server.Port, c.Server.Connections))
	// Not c.Server.User: with US3_ACCESS both halves sit in Access, and
	// the raw field would print an empty line next to "Password (set)".
	user, _ := c.Credentials()
	b.WriteString(i18n.Tf("User       %s\n", user))
	b.WriteString(i18n.Tf("Password   %s\n", mask(c.Server.Pass, c.Server.Access)))
	if c.Second.On() {
		user, _ := c.Second.Server().Credentials()
		b.WriteString(i18n.Tf("Second     %s, port %d, %d connections, user %s, password %s\n",
			c.Second.Host, c.Second.Port, c.Second.Connections, user, mask(c.Second.Pass, c.Second.Access)))
	}
	b.WriteString(i18n.Tf("Upload     %s, %d KiB, %d %% PAR2\n",
		c.Upload.Group, c.Upload.BlockSize, c.Upload.Recovery))
	b.WriteString(i18n.Tf("API        %s, token %s\n", c.Api.Bind, mask(c.Api.Token)))
	if c.Script.Notice == "" {
		b.WriteString(i18n.Tf("Scripts    pre=%s post=%s\n", c.Script.Pre, c.Script.Post))
	} else {
		b.WriteString(i18n.Tf("Scripts    pre=%s post=%s notice=%s\n", c.Script.Pre, c.Script.Post, c.Script.Notice))
	}
	return b.String()
}

func mask(values ...string) string {
	for _, w := range values {
		if w != "" {
			return i18n.T("(set)")
		}
	}
	return i18n.T("(empty)")
}

// Credentials resolves the two spellings: Access in one piece takes priority,
// because that's the form US3_ACCESS has in the environment.
func (s ServerConfig) Credentials() (user, pass string) {
	if s.Access != "" {
		u, p, _ := strings.Cut(s.Access, ":")
		return u, p
	}
	return s.User, s.Pass
}

func (c *Config) Credentials() (user, pass string) { return c.Server.Credentials() }

// Defaults is what applies without a configuration file.
func Defaults() *Config {
	return &Config{
		Server: ServerConfig{
			Port: 563, Connections: 8,
		},
		Second: SecondConfig{Port: 563, Connections: 4, GraceHours: 24},
		Upload: UploadConfig{
			Group: "alt.binaries.test", From: "us3 <us3@example.invalid>",
			BlockSize: 375, Recovery: 10, Retries: 4, Format: 1,
		},
		Api:     ApiConfig{Bind: "0.0.0.0:8666"},
		Watch:   WatchConfig{Mode: ModeAuto, SettleSeconds: 30},
		Script:  ScriptConfig{Timeout: 300},
		Desktop: DesktopConfig{Tray: true},

		Aftercare: AftercareConfig{IntervalHours: 168, AutoRepost: false, MaxReposts: 5},
	}
}

// Load reads the file. The returned warnings are things that don't prevent
// the start but belong in the log — foremost among them too-lax permissions.
func Load(path string) (*Config, []string, error) {
	var warnings []string
	st, err := os.Stat(path)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", i18n.T("configuration"), err)
	}
	if perm := st.Mode().Perm(); perm&0o077 != 0 {
		warnings = append(warnings, i18n.Tf(
			"%s is %#o — whoever can read it can post and see every token; 0600 is recommended",
			path, perm))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", i18n.T("configuration"), err)
	}
	c, err := parse(path, data)
	if err != nil {
		return nil, nil, err
	}
	return c, warnings, nil
}

// parse reads a file's bytes as Load does; Save uses it to check what it is
// about to write.
func parse(path string, data []byte) (*Config, error) {
	c := Defaults()
	c.Path, c.loaded = path, data
	c.raw, c.fromEnv, c.unset = map[string]string{}, map[string]bool{}, map[string]bool{}
	c.envNames = map[string][]string{}
	set, lineOf := map[string]string{}, map[string]int{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for line := 1; sc.Scan(); line++ {
		s := strings.TrimSpace(sc.Text())
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		key, value, ok := strings.Cut(s, "=")
		key = strings.TrimSpace(key)
		// The line's content stays out of the error: "Api.Token tok-abc" —
		// or "Api.Token abc==" cut at the padding — would put the token on
		// stderr, into the log and onto the page (looksLikeKey).
		if !ok || !looksLikeKey(key) {
			return nil, errors.New(i18n.Tf("%s:%d: not an assignment (expected Key = value)", path, line))
		}
		raw := strings.TrimSpace(stripComment(value))
		value, env, unset, names, refs := expand(raw, set)
		if err := c.set(key, value); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		for _, r := range refs {
			names = append(names, c.envNames[r]...)
		}
		c.envNames[key] = names
		set[key], c.raw[key], c.fromEnv[key], c.unset[key] = value, raw, env, unset
		lineOf[key] = line
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	// The ranges Save holds the page to hold the file too: GraceHours 0
	// would make the second provider's first check final.
	for _, key := range slices.Sorted(maps.Keys(ranges)) {
		v, ok := set[key]
		if !ok {
			continue
		}
		r := ranges[key]
		if n, _ := strconv.Atoi(v); n < r[0] || n > r[1] {
			return nil, fmt.Errorf("%s:%d: %w", path, lineOf[key],
				&Invalid{Key: key, Reason: OutOfRange, Min: r[0], Max: r[1]})
		}
	}
	return c, nil
}

// stripComment removes a `#` and everything after it — but only when
// whitespace precedes it. Otherwise a password containing `#` would lose its
// second half.
func stripComment(s string) string {
	for i := 1; i < len(s); i++ {
		if s[i] == '#' && (s[i-1] == ' ' || s[i-1] == '\t') {
			return s[:i]
		}
	}
	return s
}

// expand resolves ${NAME}: first against keys set earlier, then against the
// environment. An unknown name is left as-is, so a typo stays visible instead
// of resolving to an empty string. env reports a name that did not come
// from set: the environment, or none; unset a name found in neither. names
// are the environment variables resolved, refs the keys of set used.
func expand(s string, set map[string]string) (value string, env, unset bool, names, refs []string) {
	var b strings.Builder
	for {
		i := strings.Index(s, "${")
		if i < 0 {
			b.WriteString(s)
			return b.String(), env, unset, names, refs
		}
		j := strings.Index(s[i:], "}")
		if j < 0 {
			b.WriteString(s)
			return b.String(), env, unset, names, refs
		}
		name := s[i+2 : i+j]
		b.WriteString(s[:i])
		if v, ok := set[name]; ok {
			b.WriteString(v)
			refs = append(refs, name)
		} else if v, ok := os.LookupEnv(name); ok {
			b.WriteString(v)
			env = true
			names = append(names, name)
		} else {
			b.WriteString(s[i : i+j+1]) // left unchanged
			env, unset = true, true
		}
		s = s[i+j+1:]
	}
}

func (c *Config) set(key, value string) error {
	num := func(dst *int) error {
		n, err := strconv.Atoi(value)
		if err != nil {
			return errors.New(i18n.Tf("%s needs a number, not %q", key, value))
		}
		*dst = n
		return nil
	}
	switch key {
	case "MainDir":
		c.MainDir = value
	case "InDir":
		c.InDir = value
	case "DoneDir":
		c.DoneDir = value
	case "StateDir":
		c.StateDir = value
	case "Server.PostHost":
		c.Server.PostHost = value
	case "Server.ReadHost":
		c.Server.ReadHost = value
	case "Server.Port":
		return num(&c.Server.Port)
	case "Server.User":
		c.Server.User = value
	case "Server.Pass":
		c.Server.Pass = value
	case "Server.Access":
		c.Server.Access = value
	case "Server.Connections":
		return num(&c.Server.Connections)
	case "Second.Check":
		c.Second.Check = value == "yes" || value == "true" || value == "1"
	case "Second.Host":
		c.Second.Host = value
	case "Second.Port":
		return num(&c.Second.Port)
	case "Second.Connections":
		return num(&c.Second.Connections)
	case "Second.User":
		c.Second.User = value
	case "Second.Pass":
		c.Second.Pass = value
	case "Second.Access":
		c.Second.Access = value
	case "Second.GraceHours":
		return num(&c.Second.GraceHours)
	case "Upload.Group":
		c.Upload.Group = value
	case "Upload.From":
		c.Upload.From = value
	case "Upload.BlockSize":
		return num(&c.Upload.BlockSize)
	case "Upload.Recovery":
		return num(&c.Upload.Recovery)
	case "Upload.Retries":
		return num(&c.Upload.Retries)
	case "Upload.MaxRecoveryMB":
		return num(&c.Upload.MaxRecoveryMB)
	case "Upload.Format":
		return num(&c.Upload.Format)
	case "Api.Bind":
		c.Api.Bind = value
	case "Api.Token":
		c.Api.Token = value
	case "Watch.SettleSeconds":
		return num(&c.Watch.SettleSeconds)
	case "Aftercare.IntervalHours":
		return num(&c.Aftercare.IntervalHours)
	case "Aftercare.AutoRepost":
		c.Aftercare.AutoRepost = value == "yes" || value == "true" || value == "1"
	case "Aftercare.AutoRescue":
		c.Aftercare.AutoRescue = value == "yes" || value == "true" || value == "1"
	case "Aftercare.MaxReposts":
		return num(&c.Aftercare.MaxReposts)
	case "Script.Pre":
		c.Script.Pre = value
	case "Script.Post":
		c.Script.Post = value
	case "Script.Notice":
		c.Script.Notice = value
	case "Script.Timeout":
		return num(&c.Script.Timeout)
	case "Watch.Mode":
		if value != ModeAuto && value != ModeManual {
			return errors.New(i18n.Tf("%s wants auto or manual, not %q", key, value))
		}
		c.Watch.Mode = value
	case "Web.Password":
		c.Web.Password = value
	case "Web.Language":
		if value != "" && value != "en" && value != "de" {
			return errors.New(i18n.Tf("%s wants en, de or nothing, not %q", key, value))
		}
		c.Web.Language = value
	case "Desktop.Tray":
		c.Desktop.Tray = value == "yes" || value == "true" || value == "1"
	default:
		return errors.New(i18n.Tf("unknown key %q", key))
	}
	return nil
}

// Lock is a value Load resolved from ${…}. The page shows it but only the
// file changes it, so the page never replaces a derivation with a literal
// behind the user's back (docs/pumpwerk-ui-design.md §3).
type Lock struct {
	Raw   string // as in the file: "${MainDir}/in"
	Env   bool   // a name in it came from the environment, not from a key above
	Unset bool   // a name in it is set nowhere and stands as written
}

func (c *Config) Locked(key string) (Lock, bool) {
	raw, ok := c.raw[key]
	if !ok || !strings.Contains(raw, "${") {
		return Lock{}, false
	}
	return Lock{Raw: raw, Env: c.fromEnv[key], Unset: c.unset[key]}, true
}

// SecretEnv names the environment variables the credentials were resolved
// from, also through a key in between: a script inherits the environment,
// and the fixed list of credential names cannot know what a file calls them
// (docs/scripts.md). The page's password and the API token count as well:
// either opens pmpwrk itself.
func (c *Config) SecretEnv() []string {
	var out []string
	for _, key := range []string{"Server.Access", "Server.Pass", "Second.Access", "Second.Pass", "Web.Password", "Api.Token"} {
		for _, n := range c.envNames[key] {
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// keys are the keys pmpwrk.conf knows, in the order of pmpwrk.conf.example.
var keys = []string{
	"MainDir", "InDir", "DoneDir", "StateDir",
	"Watch.SettleSeconds", "Watch.Mode",
	"Server.PostHost", "Server.ReadHost", "Server.Port", "Server.Connections",
	"Server.User", "Server.Pass", "Server.Access",
	"Second.Check", "Second.Host", "Second.Port", "Second.Connections",
	"Second.User", "Second.Pass", "Second.Access", "Second.GraceHours",
	"Upload.Group", "Upload.From", "Upload.BlockSize", "Upload.Recovery", "Upload.Retries", "Upload.MaxRecoveryMB",
	"Upload.Format",
	"Api.Bind", "Api.Token",
	"Web.Password", "Web.Language", "Desktop.Tray",
	"Script.Pre", "Script.Post", "Script.Notice", "Script.Timeout",
	"Aftercare.IntervalHours", "Aftercare.AutoRepost", "Aftercare.AutoRescue", "Aftercare.MaxReposts",
}

// Value is key's value as Save writes it, which set reads back as the same.
func (c *Config) Value(key string) string {
	n := strconv.Itoa
	switch key {
	case "MainDir":
		return c.MainDir
	case "InDir":
		return c.InDir
	case "DoneDir":
		return c.DoneDir
	case "StateDir":
		return c.StateDir
	case "Watch.SettleSeconds":
		return n(c.Watch.SettleSeconds)
	case "Watch.Mode":
		return c.Watch.Mode
	case "Server.PostHost":
		return c.Server.PostHost
	case "Server.ReadHost":
		return c.Server.ReadHost
	case "Server.Port":
		return n(c.Server.Port)
	case "Server.Connections":
		return n(c.Server.Connections)
	case "Server.User":
		return c.Server.User
	case "Server.Pass":
		return c.Server.Pass
	case "Server.Access":
		return c.Server.Access
	case "Second.Check":
		return appfile.YesNo(c.Second.Check)
	case "Second.Host":
		return c.Second.Host
	case "Second.Port":
		return n(c.Second.Port)
	case "Second.Connections":
		return n(c.Second.Connections)
	case "Second.User":
		return c.Second.User
	case "Second.Pass":
		return c.Second.Pass
	case "Second.Access":
		return c.Second.Access
	case "Second.GraceHours":
		return n(c.Second.GraceHours)
	case "Upload.Group":
		return c.Upload.Group
	case "Upload.From":
		return c.Upload.From
	case "Upload.BlockSize":
		return n(c.Upload.BlockSize)
	case "Upload.Recovery":
		return n(c.Upload.Recovery)
	case "Upload.Retries":
		return n(c.Upload.Retries)
	case "Upload.MaxRecoveryMB":
		return n(c.Upload.MaxRecoveryMB)
	case "Upload.Format":
		return n(c.Upload.Format)
	case "Api.Bind":
		return c.Api.Bind
	case "Api.Token":
		return c.Api.Token
	case "Web.Password":
		return c.Web.Password
	case "Web.Language":
		return c.Web.Language
	case "Desktop.Tray":
		return appfile.YesNo(c.Desktop.Tray)
	case "Script.Pre":
		return c.Script.Pre
	case "Script.Post":
		return c.Script.Post
	case "Script.Notice":
		return c.Script.Notice
	case "Script.Timeout":
		return n(c.Script.Timeout)
	case "Aftercare.IntervalHours":
		return n(c.Aftercare.IntervalHours)
	case "Aftercare.AutoRepost":
		return appfile.YesNo(c.Aftercare.AutoRepost)
	case "Aftercare.AutoRescue":
		return appfile.YesNo(c.Aftercare.AutoRescue)
	case "Aftercare.MaxReposts":
		return n(c.Aftercare.MaxReposts)
	}
	return ""
}

// looksLikeKey is a key's shape: Section.Name with a section pmpwrk knows,
// or a top-level …Dir. Anything else is not echoed as a key: a bare padded
// base64 value, "$argon2id$v=19$…" or "Api.Token:abc=def" cut at their first
// = would put part of a secret into the error.
func looksLikeKey(key string) bool {
	word := func(s string) bool {
		if s == "" || s[0] < 'A' || s[0] > 'Z' {
			return false
		}
		for _, r := range s {
			if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
				return false
			}
		}
		return true
	}
	section, name, dotted := strings.Cut(key, ".")
	if !dotted {
		return word(key) && strings.HasSuffix(key, "Dir")
	}
	return word(section) && word(name) && slices.ContainsFunc(keys, func(k string) bool {
		return strings.HasPrefix(k, section+".")
	})
}
