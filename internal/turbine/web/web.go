// Package web is turbine serve's interface: the library, the status and the
// settings as server-rendered pages, WebDAV under /dav/, and the mount, all
// on one shelf and one pool (docs/web-design.md).
package web

import (
	"embed"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/webui"
	"github.com/us3tech/us3/internal/shared/webui/auth"
	"github.com/us3tech/us3/internal/turbine/dav"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/pool"
	"github.com/us3tech/us3/internal/turbine/settings"
	"github.com/us3tech/us3/internal/turbine/shelf"
	"github.com/us3tech/us3/internal/turbine/status"
)

// Everything is baked into the binary — a service that needs a directory
// of files next to it is one more failure mode on a NAS.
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

func mustReadAsset(name string) string {
	b, err := assets.ReadFile(name)
	if err != nil {
		panic(err) // only if the embed pattern stops matching
	}
	return string(b)
}

type Options struct {
	LibraryPath, AccessPath, SettingsPath string
	// Access is what this run dials with: the file under the environment
	// under the flags. FileAccess is the file alone — what the settings
	// page edits and saves, so a password from the environment never ends
	// up on disk.
	Access, FileAccess library.Access
	Settings           settings.Settings // as in the file
	Port               int               // this run's, which a flag may override
	// Mount serves sh on dir until stop closes. nil where this system has no
	// FUSE; cmd/turbine passes mount.Serve on Linux — web cannot import it.
	Mount func(dir string, sh *shelf.Shelf, stop <-chan struct{}) error
	// LogPath is turbine.log in desktop mode (docs/desktop-design.md §3.5);
	// empty from a terminal, where stderr is the log.
	LogPath string
	// Quit ends the service (docs/desktop-design.md §2.5); ShowTray shows
	// or hides the tray icon at once. Both come from cmd/turbine, which owns
	// the HTTP server and the tray; nil leaves their controls off the page.
	Quit     func()
	ShowTray func(bool)
	// System reaches the desktop's link handler, start-at-login and Start
	// menu switches (docs/desktop-design.md §4); cmd/turbine implements it,
	// nil where there is no desktop. web never imports handler or desktop —
	// System is how it reaches them anyway.
	System System
	// TrustAnyName answers every host name without a password, not only a
	// home network's (docs/synology-package-design.md §5.2). Only the DSM
	// package sets it, through US3_TRUST_ANY_NAME=1 in cmd/turbine.
	TrustAnyName bool
}

// System is how the settings page reaches the desktop (docs/desktop-design.md
// §4). cmd/turbine implements it; nil where there is no desktop. Every
// method takes the page's language: what it returns is read by the viewer,
// not by whoever started the process.
type System interface {
	State(lang string) SystemState
	SetLinks(on bool, lang string) error
	SetAutostart(on bool, lang string) error
	SetStartMenu(on bool, lang string) error
}

type SystemState struct {
	Links, Autostart, StartMenu          bool
	CanLinks, CanAutostart, CanStartMenu bool   // false: the switch is not shown
	Note                                 string // in State's language; e.g. why the links switch stays on
}

type Server struct {
	o       Options
	lib     *library.Library
	sh      *shelf.Shelf
	conns   *pool.Switch
	st      *status.Status
	dav     http.Handler
	files   *dav.FS  // the share's file source; /dav/ and /play/ read through it
	tickets *tickets // docs/playback-design.md §1.3
	ui      *webui.UI
	stop    chan struct{}

	auth *auth.Auth // docs/web-design.md §6.1

	streams atomic.Int32 // open status streams, for a test

	closeOnce sync.Once

	// remountMu serializes remount's take-down and install as a whole: the
	// settings page calls it from concurrent requests, and two overlapping
	// runs must never both bring up a mount at once (docs/web-design.md
	// §6.1).
	remountMu sync.Mutex

	// saveMu serializes a save on the settings page end to end — read the
	// current state, validate, write the file, publish it — across news,
	// shares and language alike. Without it two overlapping saves (a
	// language change and a shares change, say) each read the settings
	// before the other's write and one publishes over the other's change,
	// in memory and in the file (review finding, Task 12). "Test" holds no
	// lock: it writes nothing.
	saveMu sync.Mutex

	// sysMu guards sysCache and sysGen: Options.System.State() can shell
	// out (osascript, reg.exe), so its result is cached for stateCacheTTL,
	// per language since Note is worded in it, and read by both the library
	// and the settings page on every request (docs/desktop-design.md §4).
	// sysGen counts clearSystemState calls. Separate from mu: systemState
	// must never be called while mu is held (settings.go's view()).
	sysMu    sync.Mutex
	sysGen   uint64
	sysCache map[string]cachedState

	mu        sync.Mutex
	settings  settings.Settings
	access    library.Access // dialled with
	file      library.Access // as in the file
	mountStop chan struct{}
	mountDone chan struct{}
	// closed is set by Close before it takes the mount and the pool down;
	// a settings save still running then must bring neither back up
	// (final review finding 6).
	closed bool
}

func New(o Options) *Server {
	s := &Server{
		o: o, st: status.New(), stop: make(chan struct{}),
		settings: o.Settings, access: o.Access, file: o.FileAccess,
	}
	ui, err := webui.New(webui.Config{
		Frame: frame, State: pageState{s}, Templates: assets, Patterns: []string{"assets/templates/*.tmpl"},
		Funcs: template.FuncMap{"pair": pair}, Static: static,
	})
	if err != nil {
		panic(err) // a broken build, as template.Must before
	}
	s.ui = ui
	a, err := auth.New(s.authConfig(), o.Settings.Password)
	if err != nil {
		panic(err) // a broken build, as webui.New above
	}
	s.auth = a
	s.lib = library.Open(o.LibraryPath)
	s.conns = pool.NewSwitch(s.newPool(o.Access))
	s.sh = shelf.New(s.lib, shelf.PooledWith(s.conns, func() int { return s.conns.Stats().Size }, shelf.Hooks{
		Fetched: s.st.Count,
		Gap: func(name string, seg, total int) {
			s.st.Add(status.Notice{Kind: status.Gap, Title: titleOf(name), Percent: percent(seg, total)})
		},
		GiveUp: func(name string, seg, total int) {
			s.st.Add(status.Notice{Kind: status.GiveUp, Title: titleOf(name), Percent: percent(seg, total)})
		},
	}))
	s.files = dav.NewFSOn(s.sh)
	s.dav = dav.Prefixed(s.files, "/dav")
	s.tickets = newTickets(time.Now)
	go s.st.Run(s.stop)
	if o.Mount != nil && o.Settings.Mount != "" {
		s.remount(o.Settings.Mount)
	}
	return s
}

// newPool dials nothing: the pool builds connections on its first loan. A
// refusal stands on the status page until a dial succeeds again
// (docs/web-design.md §6.2).
func (s *Server) newPool(a library.Access) *pool.Pool {
	news := cli.Access{ReadHost: a.Host, Port: a.Port, User: a.User, Pass: a.Pass, Plain: a.Plain}
	return pool.New(func() (*nntp.Conn, error) {
		c, err := news.DialRead()
		if err != nil {
			s.st.Stand("news", status.Notice{Kind: status.NewsServer, Err: err})
			return nil, err
		}
		s.st.Clear("news")
		return c, nil
	}, a.Connections, 5*time.Minute)
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /_turbine", probe)
	mux.Handle("GET /static/", s.ui.Static())
	mux.HandleFunc("/dav/", s.serveDAV)
	mux.HandleFunc("GET /play/{ticket}/{path...}", s.play)
	// Without it the mux redirects /play/{ticket} to /play/{ticket}/; play
	// refuses the empty path with a 404 like any other wrong one.
	mux.HandleFunc("GET /play/{ticket}", s.play)
	mux.HandleFunc("GET /{$}", s.libraryPage)
	mux.HandleFunc("POST /library/add", s.addLink)
	mux.HandleFunc("GET /library/browse", s.browse)
	mux.HandleFunc("GET /library/rename", s.entryPage("rename"))
	mux.HandleFunc("POST /library/rename", s.renameEntry)
	mux.HandleFunc("POST /library/link", s.entryLink)
	mux.HandleFunc("POST /library/play", s.playTicket)
	mux.HandleFunc("GET /library/play.m3u", s.playlist)
	mux.HandleFunc("GET /library/remove", s.entryPage("remove"))
	mux.HandleFunc("POST /library/remove", s.removeEntry)
	mux.HandleFunc("GET /status", s.statusPage)
	mux.HandleFunc("GET /status/events", s.statusEvents)
	mux.HandleFunc("GET /log", s.serveLog)
	mux.HandleFunc("GET /settings", s.settingsPage)
	mux.HandleFunc("POST /settings/news", s.news)
	mux.HandleFunc("POST /settings/shares", s.shares)
	mux.HandleFunc("POST /settings/language", s.language)
	mux.HandleFunc("POST /settings/password", s.password)
	mux.HandleFunc("POST /settings/desktop", s.desktop)
	mux.HandleFunc("GET /login", s.ui.LoginPage)
	mux.HandleFunc("POST /login", s.auth.Login)
	mux.HandleFunc("POST /logout", s.auth.Logout)
	// docs/web-design.md §6.1: a POST another site made the browser send is
	// refused, password or not. Requests without Origin and Sec-Fetch-Site
	// — WebDAV clients, curl — pass. s.auth.Guard sits inside: the password gate
	// applies only to what got past the origin check. s.auth.HomeHost sits
	// outside both: after DNS rebinding the browser counts the other site's
	// requests as same-origin, so the origin check cannot see them.
	return s.auth.HomeHost(http.NewCrossOriginProtection().Handler(s.auth.Guard(mux)), s.misdirected)
}

func (s *Server) webDAV() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings.WebDAV
}

func (s *Server) serveDAV(w http.ResponseWriter, r *http.Request) {
	if !s.webDAV() {
		http.NotFound(w, r)
		return
	}
	s.dav.ServeHTTP(w, r)
}

// Close stops the mount, the sampling and the pool. Idempotent: cmd/turbine
// reaches it from both a deferred call in serve and a signal handler for a
// clean shutdown on Ctrl-C, and either order must not panic on an
// already-closed channel.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.remount("")
		close(s.stop)
	})
	return s.conns.Close()
}

// stateCacheTTL bounds how stale a switch's state on the page can be: long
// enough that a page load never shells out, short enough that a change made
// outside turbine (the user picks another default handler, say) shows up
// without a restart.
const stateCacheTTL = 30 * time.Second

type cachedState struct {
	st SystemState
	at time.Time
}

// systemState returns Options.System.State(lang), cached for
// stateCacheTTL. Callers must not hold s.mu: State() may block on a
// subprocess.
func (s *Server) systemState(lang string) SystemState {
	s.sysMu.Lock()
	if c, ok := s.sysCache[lang]; ok && time.Since(c.at) < stateCacheTTL {
		s.sysMu.Unlock()
		return c.st
	}
	gen := s.sysGen
	s.sysMu.Unlock()

	st := s.o.System.State(lang)

	s.sysMu.Lock()
	// A switch changed while State ran: what it read may predate the
	// change, so it must not stand for the next 30 seconds.
	if s.sysGen == gen {
		if s.sysCache == nil {
			s.sysCache = map[string]cachedState{}
		}
		s.sysCache[lang] = cachedState{st, time.Now()}
	}
	s.sysMu.Unlock()
	return st
}

// clearSystemState drops the cache so the next read reflects a change just
// made through a Set… call.
func (s *Server) clearSystemState() {
	s.sysMu.Lock()
	s.sysGen++
	s.sysCache = nil
	s.sysMu.Unlock()
}

// probe is what a second start asks (docs/web-design.md §2.4).
var probe = appfile.Probe{Path: "/_turbine", Header: "X-Turbine"}

// Alive reports whether a turbine answers at url — not just anything
// listening on the port.
func Alive(url string) bool { return probe.Alive(url) }

// remount takes the running mount down and puts one up on dir; "" only
// takes it down. A mount that fails or vanishes leaves a standing notice
// instead of ending the service (docs/web-design.md §6.2); it is tried
// again when the settings are saved, not in the background.
func (s *Server) remount(dir string) {
	s.remountMu.Lock()
	defer s.remountMu.Unlock()
	s.mu.Lock()
	stop, done := s.mountStop, s.mountDone
	s.mountStop, s.mountDone = nil, nil
	s.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
	s.st.Clear("mount")
	if dir == "" || s.o.Mount == nil {
		return
	}
	stop, done = make(chan struct{}), make(chan struct{})
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.mountStop, s.mountDone = stop, done
	s.mu.Unlock()
	go func() {
		defer close(done)
		err := s.o.Mount(dir, s.sh, stop)
		select {
		case <-stop: // taken down on purpose
		default:
			s.st.Stand("mount", status.Notice{Kind: status.Mount, Folder: dir, Err: err})
		}
	}()
}

// titleOf is what a viewer calls an entry: its path without the extension.
func titleOf(name string) string { return strings.TrimSuffix(name, path.Ext(name)) }

// percent is where a segment sits in its entry. turbine knows no running
// time, only the position (docs/web-design.md §4).
func percent(seg, total int) int {
	if total <= 0 {
		return 0
	}
	return seg * 100 / total
}

// serveLog hands turbine.log over, so a viewer can pass it on. It sits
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
