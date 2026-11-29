package library

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// Access is what turbine needs to reach the news server. It lives in a file
// because a browser starts turbine without an environment
// (docs/webdav-design.md §4).
type Access struct {
	Host        string
	Port        int
	User, Pass  string
	Connections int
	Auth        string // user:password WebDAV clients must send
	Plain       bool   // no TLS: a server of one's own, or a test stand-in
}

// LoadAccess reads the file. Only whole lines are comments, so a password
// may contain "#" and "=".
func LoadAccess(path string) (Access, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Access{}, nil
	}
	if err != nil {
		return Access{}, err
	}
	defer f.Close()

	var a Access
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		key, value, ok := strings.Cut(text, "=")
		if !ok {
			return Access{}, Problem{Line: n, Err: errors.New(i18n.T("expected Key = Value"))}
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "Host":
			a.Host = value
		case "User":
			a.User = value
		case "Pass":
			a.Pass = value
		case "Auth":
			a.Auth = value
		case "TLS":
			switch strings.ToLower(value) {
			case "yes":
				a.Plain = false
			case "no":
				a.Plain = true
			default:
				return Access{}, Problem{Line: n, Err: errors.New(i18n.Tf("%s wants yes or no, got %q", key, value))}
			}
		case "Port", "Connections":
			v, err := strconv.Atoi(value)
			if err != nil || v <= 0 {
				return Access{}, Problem{Line: n, Err: errors.New(i18n.Tf("%s wants a positive number, got %q", key, value))}
			}
			if key == "Port" {
				a.Port = v
			} else {
				a.Connections = v
			}
		default:
			return Access{}, Problem{Line: n, Err: errors.New(i18n.Tf("unknown key %q", key))}
		}
	}
	return a, sc.Err()
}

// SaveAccess replaces the file in one step, so an interrupted write never
// leaves half a password behind.
func SaveAccess(path string, a Access) error {
	var b strings.Builder
	b.WriteString("# turbine: access to the news server. Holds a password; keep it 0600.\n")
	fmt.Fprintf(&b, "Host        = %s\nPort        = %d\nUser        = %s\nPass        = %s\nConnections = %d\n",
		a.Host, a.Port, a.User, a.Pass, a.Connections)
	if a.Plain {
		b.WriteString("TLS         = no\n")
	}
	if a.Auth != "" {
		fmt.Fprintf(&b, "Auth        = %s\n", a.Auth)
	}
	return appfile.WriteAtomic(path, []byte(b.String()))
}
