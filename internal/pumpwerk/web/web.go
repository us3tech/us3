// Package web is pmpwrk's interface: the jobs, the source directory, the
// aftercare and the settings as server-rendered pages, drawn with
// internal/shared/webui in turbine's manner (docs/pumpwerk-ui-design.md). /api/ and /metrics
// pass by it to internal/pumpwerk/api, behind their bearer token alone.
package web

import (
	"embed"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/webui"
	"github.com/us3tech/us3/internal/shared/webui/auth"
)

// Baked into the binary: a service that needs a directory of files next
// to it is one more failure mode on a NAS.
//
//go:embed assets
var assets embed.FS

var static = func() fs.FS {
	sub, err := fs.Sub(assets, "assets/static")
	if err != nil {
		panic(err) // only if the embed pattern stops matching
	}
	return sub
}()

type Options struct {
	Daemon *daemon.Service
	Store  *state.Store
	// API answers /api/ and /metrics. It checks its bearer token and
	// nothing else: scripts and pmpwrk upload need the token, never a
	// session (docs/pumpwerk-ui-design.md §6).
	API http.Handler
	// Dial reaches the post host and logs in, as the service posts; "Test
	// connection" uses it with what the form holds. cmd/pumpwerk passes
	// the TLS dial.
	Dial func(config.ServerConfig) (*nntp.Conn, error)
	// Quit ends the service; nil leaves its button off the page.
	Quit func()
	// TestNotify sends a test notification; nil leaves its button off the
	// page.
	TestNotify func() error
	// ShowTray puts the menu-bar icon in force; nil leaves its switch off
	// the page (docs/pumpwerk-tray-design.md §2).
	ShowTray func(bool)
	// Autostart is start at login; nil leaves its switch off the page
	// (docs/release-design.md §3.4).
	Autostart Autostart
	// LogPath is the run's log file for /log; "" leaves the page and its
	// link out.
	LogPath string
	// Location is the zone times are shown in; nil means time.Local.
	Location *time.Location
}

// Autostart is the system's start-at-login entry. Its state comes from the
// system, never from pmpwrk.conf (docs/desktop-design.md §4).
type Autostart interface {
	On() bool
	Set(on bool) error
}

type Server struct {
	o     Options
	d     *daemon.Service
	care  careActions
	ui    *webui.UI
	auth  *auth.Auth
	local bool // Api.Bind at start listens on a loopback address only

	// saveMu holds a save whole — read the settings, write the file, apply
	// them — so two saves never publish over each other (save.go).
	saveMu sync.Mutex

	streams atomic.Int32 // open /events streams, for a test
}

// Probe is what a second start asks (docs/web-design.md §2.4).
var Probe = appfile.Probe{Path: "/_pmpwrk", Header: "X-Pmpwrk"}

// New fails only for a broken build or a configuration the interface
// cannot run with.
func New(o Options) (*Server, error) {
	if o.Location == nil {
		o.Location = time.Local
	}
	cfg := o.Daemon.Config()
	s := &Server{o: o, d: o.Daemon, care: o.Daemon, local: loopback(cfg.Api.Bind)}
	icon, err := fs.ReadFile(static, "icon.svg")
	if err != nil {
		return nil, err
	}
	f := frame
	f.IconSVG = icon
	if s.ui, err = webui.New(webui.Config{
		Frame: f, State: pageState{s}, Templates: assets, Patterns: []string{"assets/templates/*.tmpl"},
		Static: static,
	}); err != nil {
		return nil, err
	}
	if s.auth, err = auth.New(s.authConfig(), cfg.Web.Password); err != nil {
		return nil, err
	}
	return s, nil
}

// loopback reports a bind address no other machine can reach.
func loopback(bind string) bool {
	host, _, err := net.SplitHostPort(bind)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

func (s *Server) authConfig() auth.Config {
	return auth.Config{
		Cookie:      "pmpwrk_session",
		Realm:       "pmpwrk",
		Public:      []string{"/_pmpwrk", "/login", "/logout", "/static/"},
		NoRedirect:  []string{"/events", "/strip"},
		LoginFailed: s.ui.LoginFailed,
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /_pmpwrk", Probe)
	mux.Handle("GET /static/", s.ui.Static())
	mux.HandleFunc("GET /{$}", s.jobsPage)
	mux.HandleFunc("GET /jobs/parts", s.jobsParts)
	mux.HandleFunc("GET /events", s.events)
	mux.HandleFunc("GET /log", s.serveLog)
	mux.HandleFunc("GET /strip", s.stripPart)
	mux.HandleFunc("POST /pause", s.pauseOrContinue(s.d.Pause, "unsaved"))
	mux.HandleFunc("POST /resume", s.pauseOrContinue(s.d.Continue, "unremoved"))
	mux.HandleFunc("POST /jobs/{id}/cancel", s.cancel(s.d.Cancel, "ended"))
	mux.HandleFunc("POST /jobs/{id}/remove", s.cancel(s.d.Remove, "waiting"))
	mux.HandleFunc("POST /jobs/{id}/retry", s.retry)
	mux.HandleFunc("POST /jobs/{id}/move", s.move)
	mux.HandleFunc("POST /jobs/{id}/link", s.link)
	mux.HandleFunc("GET /jobs/{id}/nzb", s.nzbFile)
	mux.HandleFunc("GET /source", s.sourcePage)
	mux.HandleFunc("GET /source/files", s.sourceFiles)
	mux.HandleFunc("POST /source/add", s.addFiles)
	mux.HandleFunc("POST /source/mode", s.setMode)
	mux.HandleFunc("GET /aftercare", s.careListPage)
	mux.HandleFunc("GET /aftercare/all", s.careAllPage)
	mux.HandleFunc("GET /aftercare/{id}", s.carePage)
	mux.HandleFunc("GET /aftercare/{id}/part", s.careLive)
	mux.HandleFunc("POST /aftercare/{id}/check", s.careAct("check"))
	mux.HandleFunc("POST /aftercare/{id}/repost", s.careAct("repost"))
	mux.HandleFunc("POST /aftercare/{id}/rescue", s.careAct("rescue"))
	mux.HandleFunc("POST /aftercare/{id}/ack", s.careAct("ack"))
	mux.HandleFunc("GET /settings", s.settingsPage)
	mux.HandleFunc("POST /settings/server", s.saveServer)
	mux.HandleFunc("POST /settings/second", s.saveSecond)
	mux.HandleFunc("POST /settings/source", s.saveSource)
	mux.HandleFunc("POST /settings/aftercare", s.saveAftercare)
	mux.HandleFunc("POST /settings/token", s.newToken)
	mux.HandleFunc("POST /settings/language", s.language)
	mux.HandleFunc("POST /settings/password", s.password)
	mux.HandleFunc("POST /settings/desktop", s.desktop)
	mux.HandleFunc("GET /login", s.ui.LoginPage)
	mux.HandleFunc("POST /login", s.auth.Login)
	mux.HandleFunc("POST /logout", s.auth.Logout)
	// As turbine's (docs/web-design.md §6.1): the origin check refuses a
	// POST another site made the browser send, the guard asks for the
	// password, and HomeHost outside both refuses a public name while no
	// password is set — after DNS rebinding the origin check sees nothing.
	pages := s.auth.HomeHost(http.NewCrossOriginProtection().Handler(s.auth.Guard(mux)), s.misdirected)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The API bypasses all three: it has its token, and scripts send
		// neither a session nor a home name (docs/pumpwerk-ui-design.md §6).
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/metrics" {
			s.o.API.ServeHTTP(w, r)
			return
		}
		pages.ServeHTTP(w, r)
	})
}

func (s *Server) misdirected(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "")
	http.Error(w, i18n.TIn(p.Lang, "Open pmpwrk by this machine's address or its name in the home network, or set a password in the settings."), http.StatusMisdirectedRequest)
}

// serveLog hands the run's log over, so a viewer can pass it on. It sits
// behind the password like every page; slog events carry no token.
func (s *Server) serveLog(w http.ResponseWriter, r *http.Request) {
	if s.o.LogPath == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, s.o.LogPath)
}
