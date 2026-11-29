// Package cli holds what both tools share: server access, reading a token,
// and the subcommands needed on both sides.
package cli

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/token"
)

// ------------------------------------------------------------------ Access

// Access collects where to connect and with what credentials. Providers
// often separate the roles: one host takes posts, another reads and may
// answer POST with 440. There is no default host: US3 favours no provider.
type Access struct {
	PostHost, ReadHost string
	Port               int
	User, Pass         string
	Plain              bool          // no TLS: a server of one's own, or a test stand-in
	Timeout            time.Duration // dialling and each command; 0 means 60 seconds
}

// AccessFlags attaches the access flags to a FlagSet. The credentials
// themselves come only from the environment in Resolve, never from the
// command line — a command line ends up in the process list.
func AccessFlags(fs *flag.FlagSet) *Access {
	a := &Access{}
	fs.StringVar(&a.PostHost, "post-host", envOr("NNTP_POST_HOST", ""), i18n.T("host to post to"))
	fs.StringVar(&a.ReadHost, "read-host", envOr("NNTP_READ_HOST", ""), i18n.T("host to read from"))
	fs.IntVar(&a.Port, "port", 563, i18n.T("port"))
	return a
}

// Resolve gets user and password from the environment (EnvUser).
func (a *Access) Resolve() { a.User, a.Pass = EnvUser(os.Getenv) }

// EnvUser reads US3_ACCESS as user:password, then NNTP_USER and NNTP_PASS.
func EnvUser(getenv func(string) string) (user, pass string) {
	if user, pass = splitAccess(getenv("US3_ACCESS")); user != "" {
		return user, pass
	}
	return getenv("NNTP_USER"), getenv("NNTP_PASS")
}

// Dial connects to the given host and logs in.
func (a *Access) Dial(host string) (*nntp.Conn, error) {
	timeout := a.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	c, err := nntp.Dial(host, a.Port, !a.Plain, timeout, nil)
	if err != nil {
		return nil, err
	}
	if a.User != "" {
		if err := c.Auth(a.User, a.Pass); err != nil {
			c.Close()
			return nil, err
		}
	}
	c.ModeReader()
	return c, nil
}

// DialRead and DialPost are the two roles, spelled out.
func (a *Access) DialRead() (*nntp.Conn, error) { return a.Dial(a.ReadHost) }
func (a *Access) DialPost() (*nntp.Conn, error) { return a.Dial(a.PostHost) }

// -------------------------------------------------------------------- Help

// MustToken parses a token or aborts.
func MustToken(s string) token.Token {
	if s == "" {
		Die("%s", i18n.T("token missing"))
	}
	t, err := token.ParseToken(s)
	if err != nil {
		Die(i18n.T("token: %v"), err)
	}
	return t
}

// Alert, when set, shows Die's message as well: after a double click there
// is no terminal to read stderr in (docs/desktop-design.md §3.4). serve
// sets it; internal/shared cannot know the desktop package.
var Alert func(msg string)

func Die(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fmt.Fprintf(os.Stderr, "%s: %s\n", i18n.T("error"), msg)
	if Alert != nil {
		Alert(msg)
	}
	os.Exit(1)
}

func splitAccess(s string) (user, pass string) {
	if s == "" {
		return "", ""
	}
	user, pass, _ = strings.Cut(s, ":")
	return user, pass
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
