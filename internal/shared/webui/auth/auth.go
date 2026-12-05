// Package auth is the optional password of both tools' interfaces
// (docs/web-design.md §6.1, docs/shared-webui-design.md §2): argon2id,
// a verifier that remembers a match and checks wrong ones one at a
// time, sessions in memory, login and logout, and the guard in front of
// everything else. The app names its paths and renders its pages.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
)

// verifier checks the interface's password (docs/web-design.md §6.1).
// WebDAV clients send it with every request and argon2id is slow on
// purpose, so a password that matched is remembered as its SHA-256 until
// the password changes. A wrong one is never remembered: each costs a full
// argon2id, which is the brake on guessing — one at a time, since each
// takes 64 MiB.
type verifier struct {
	queue chan struct{}

	mu   sync.Mutex
	hash string
	good [sha256.Size]byte
	has  bool

	runs    atomic.Int32 // argon2id computations so far, for the tests
	running atomic.Int32
	peak    atomic.Int32 // most at once, for the tests
}

func newVerifier(hash string) *verifier {
	return &verifier{queue: make(chan struct{}, 1), hash: hash}
}

func (v *verifier) set(hash string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.hash, v.has = hash, false
}

func (v *verifier) enabled() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.hash != ""
}

func (v *verifier) check(password string) bool {
	sum := sha256.Sum256([]byte(password))
	v.mu.Lock()
	hash, good, has := v.hash, v.good, v.has
	v.mu.Unlock()
	if hash == "" {
		return true
	}
	if has && subtle.ConstantTimeCompare(sum[:], good[:]) == 1 {
		return true
	}

	v.queue <- struct{}{}
	v.runs.Add(1)
	if n := v.running.Add(1); n > v.peak.Load() {
		v.peak.Store(n)
	}
	ok := Matches(hash, password)
	v.running.Add(-1)
	<-v.queue

	if ok {
		v.mu.Lock()
		if v.hash == hash { // not changed meanwhile
			v.good, v.has = sum, true
		}
		v.mu.Unlock()
	}
	return ok
}

// sessions live in memory: a restart or a new password ends them all.
// epoch counts every clear: a login that checked the password against a
// hash which a concurrent change then replaced must not still mint a
// session for it, so create takes the epoch read before that check and
// refuses if it no longer matches (review finding 2).
type sessions struct {
	mu    sync.Mutex
	ids   map[string]bool
	epoch int
}

func (s *sessions) currentEpoch() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch
}

func (s *sessions) create(epoch int) (id string, ok bool) {
	b := make([]byte, 32)
	rand.Read(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch != s.epoch {
		return "", false
	}
	id = base64.RawURLEncoding.EncodeToString(b)
	if s.ids == nil {
		s.ids = map[string]bool{}
	}
	s.ids[id] = true
	return id, true
}

func (s *sessions) valid(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ids[id]
}

func (s *sessions) drop(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.ids, id)
}

// clear ends every session and returns the new epoch, for a caller that
// wants to start a fresh one of its own right away (the settings page,
// after changing or setting the password).
func (s *sessions) clear() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids = nil
	s.epoch++
	return s.epoch
}

// Config is what an app tells the guard about its paths. In every path list
// an entry ending in "/" is a prefix, any other one the whole path.
type Config struct {
	Cookie      string   // session cookie: turbine's is "turbine_session"
	Realm       string   // Basic realm
	Public      []string // need no login: probe, login, logout, static files
	Ticketed    []string // the app checks its own permission: turbine's /play/
	Basic       []string // the password by Basic Auth with any user name: /dav
	NoRedirect  []string // a GET answers 401 instead of the login redirect
	LoginFailed func(w http.ResponseWriter, r *http.Request, next string)
	// TrustAnyName turns the home-name check off: every name is answered
	// without a password too. Only for an app whose owner trusts the network
	// it runs in and cannot reach it by a home name; see HomeHost.
	TrustAnyName bool
}

type Auth struct {
	c        Config
	verify   *verifier
	sessions sessions
	// loginRace is a test seam: nil in production, it lets a test land a
	// password change between login's check and its session creation.
	loginRace func()
}

// New fails for a configuration that would break the first time it is
// used — a missing cookie name, realm or failure page — so an app finds
// out at start, not at its first login.
func New(c Config, hash string) (*Auth, error) {
	for name, missing := range map[string]bool{
		"Cookie": c.Cookie == "", "Realm": c.Realm == "", "LoginFailed": c.LoginFailed == nil,
	} {
		if missing {
			return nil, fmt.Errorf("auth: Config.%s is missing", name)
		}
	}
	return &Auth{c: c, verify: newVerifier(hash)}, nil
}

func (a *Auth) Enabled() bool              { return a.verify.enabled() }
func (a *Auth) Check(password string) bool { return a.verify.check(password) }

// match: an entry ending in "/" is a prefix, any other one the whole path.
func match(rules []string, p string) bool {
	for _, r := range rules {
		if p == r || strings.HasSuffix(r, "/") && strings.HasPrefix(p, r) {
			return true
		}
	}
	return false
}

// Guard puts the password in front of everything else: a session for the
// pages, Basic Auth with any user name where the app says so
// (docs/web-design.md §6.1).
func (a *Auth) Guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !a.Enabled() || match(a.c.Public, p) || match(a.c.Ticketed, p) {
			next.ServeHTTP(w, r)
			return
		}
		if match(a.c.Basic, p) {
			_, pass, ok := r.BasicAuth()
			if !ok || !a.verify.check(pass) {
				w.Header().Set("WWW-Authenticate", `Basic realm="`+a.c.Realm+`"`)
				http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if a.Admitted(r) {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodGet && !match(a.c.NoRedirect, p) {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
	})
}

// Admitted reports whether r may still see the pages: no password, or a
// session that is still valid. A stream asks it again on every
// tick, since it outlives a logout or a new password (final review finding
// 10).
func (a *Auth) Admitted(r *http.Request) bool {
	if !a.Enabled() {
		return true
	}
	c, err := r.Cookie(a.c.Cookie)
	return err == nil && a.sessions.valid(c.Value)
}

func (a *Auth) setSessionCookie(w http.ResponseWriter, id string) {
	http.SetCookie(w, &http.Cookie{
		Name: a.c.Cookie, Value: id, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

// Inside keeps a login from sending the browser to another site: no control
// character or backslash — a browser can turn either into a path separator
// or strip it, defeating a plain prefix check (review finding 1;
// "/\t/evil.example/" reads as within-site here but as "//evil.example/",
// a protocol-relative URL, once a browser has stripped the tab) — and the
// rest must parse as a path with no scheme and no host of its own.
func Inside(next string) string {
	for i := 0; i < len(next); i++ {
		if c := next[i]; c < 0x20 || c == 0x7f || c == '\\' {
			return "/"
		}
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(next, "//") {
		return "/"
	}
	return next
}

func (a *Auth) Login(w http.ResponseWriter, r *http.Request) {
	next := Inside(r.PostFormValue("next"))
	// Without a password there is nothing to log in to; a session minted
	// now would only be ended by setting one (final review finding 8).
	if !a.verify.enabled() {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}
	// Read before check, which is slow on purpose: a password change that
	// lands while this argon2id runs must not leave a session behind for a
	// password that no longer holds (review finding 2). loginRace is a test
	// seam, nil outside auth_test.go, to land such a change deterministically
	// right after the check that would otherwise race it.
	epoch := a.sessions.currentEpoch()
	if !a.verify.check(r.PostFormValue("password")) {
		a.c.LoginFailed(w, r, next)
		return
	}
	if a.loginRace != nil {
		a.loginRace()
	}
	id, ok := a.sessions.create(epoch)
	if !ok {
		a.c.LoginFailed(w, r, next)
		return
	}
	a.setSessionCookie(w, id)
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (a *Auth) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(a.c.Cookie); err == nil {
		a.sessions.drop(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: a.c.Cookie, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// Replace puts a new password in force — set, changed or removed — and
// ends every session; with a password, the browser that set it gets a
// fresh one so it need not log in again (docs/web-design.md §6.1). The
// caller serializes calls; no other code ever clears the sessions.
func (a *Auth) Replace(w http.ResponseWriter, hash string) {
	a.verify.set(hash)
	epoch := a.sessions.clear()
	if hash == "" {
		return
	}
	if id, ok := a.sessions.create(epoch); ok {
		a.setSessionCookie(w, id)
	}
}

// HomeHost answers, while no password is set, only requests addressed by a
// name a home network uses: an address, a name without a dot, or one of the
// local suffixes. A public name that resolves here is DNS rebinding — a
// page on another site reaching the app as its own origin
// (docs/web-design.md §6.1, final review finding 2). With a password set,
// any name is fine: the password is the protection.
//
// Config.TrustAnyName answers every name without a password as well. The
// DSM package sets it: owners open DSM by a domain of their own, which this
// check refuses, and no secret can reach the browser past it, since DSM
// serves a package's ui/config to anyone (docs/synology-package-design.md
// §5.2). The owner trusts the home network; DNS rebinding stays possible
// until a password is set.
func (a *Auth) HomeHost(next http.Handler, refuse http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.Enabled() || a.c.TrustAnyName || HomeName(r.Host) {
			next.ServeHTTP(w, r)
			return
		}
		refuse(w, r)
	})
}

// No .fritz.box: .box is a public top-level domain, so fritz.box can be
// registered and rebound like any other public name.
var homeSuffixes = []string{".local", ".lan", ".home.arpa", ".internal"}

func HomeName(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	if host == "localhost" || !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range homeSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}
