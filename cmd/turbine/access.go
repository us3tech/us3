package main

import (
	"errors"
	"net"
	"strings"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"

	"github.com/us3tech/us3/internal/turbine/library"
)

// resolveAccess layers the file under the environment under the flags
// (docs/webdav-design.md §4). A browser starts turbine without an
// environment, so the file has to carry everything; with the credentials in
// the environment, the environment wins.
func resolveAccess(file, env, flags library.Access) library.Access {
	a := library.Access{Port: 563, Connections: 8}
	for _, layer := range []library.Access{file, env, flags} {
		if layer.Host != "" {
			a.Host = layer.Host
		}
		if layer.Port != 0 {
			a.Port = layer.Port
		}
		// User and password travel together, or a user from one source
		// would meet the password of another.
		if layer.User != "" {
			a.User, a.Pass = layer.User, layer.Pass
		}
		if layer.Connections != 0 {
			a.Connections = layer.Connections
		}
		if layer.Auth != "" {
			a.Auth = layer.Auth
		}
		if layer.Plain {
			a.Plain = true
		}
	}
	return a
}

// checkAccess refuses what would fail later and worse: a pool of fewer than
// one connection panics, and an Auth without both halves is no protection.
// The error never quotes Auth — it holds a password.
func checkAccess(a library.Access) error {
	if a.Connections < 1 {
		return errors.New(i18n.Tf("connections must be at least 1, not %d", a.Connections))
	}
	if a.Auth != "" {
		user, pass, ok := strings.Cut(a.Auth, ":")
		if !ok || user == "" || pass == "" {
			return errors.New(i18n.T("-auth and Auth in the access file must be user:password, with neither part empty"))
		}
	}
	return nil
}

// envAccess reads the same variables as cli.Access.Resolve.
func envAccess(getenv func(string) string) library.Access {
	a := library.Access{Host: getenv("NNTP_READ_HOST")}
	a.User, a.Pass = cli.EnvUser(getenv)
	return a
}

// needsAuth says whether addr reaches beyond this machine. An empty host
// (":8080") listens on every interface; a name other than localhost could
// resolve to anything.
func needsAuth(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return true
	}
	if host == "localhost" {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}
