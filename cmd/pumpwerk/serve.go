package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/api"
	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/pumpwerk/web"
	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/desktop"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
)

// confPath is -c, or pmpwrk.conf in the configuration directory both tools
// share (docs/pumpwerk-ui-design.md §3).
func confPath(flagValue string) (path string, named bool) {
	if flagValue != "" {
		return flagValue, true
	}
	dir, err := appfile.Dir()
	if err != nil {
		cli.Die("%v", err)
	}
	return filepath.Join(dir, "pmpwrk.conf"), false
}

// ensureConf writes a first file where none is and none was named; a
// named file that is missing stays an error, so a typo on a NAS does not
// create a fresh configuration next to the real one.
func ensureConf(path string, named bool) (created bool, err error) {
	_, err = os.Stat(path)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if named {
		return false, err
	}
	return true, config.Create(path, filepath.Join(filepath.Dir(path), "pmpwrk"))
}

// dial reaches s's post host over TLS and logs in, as the service posts —
// pmpwrk has no switch for plain connections.
func dial(s config.ServerConfig, timeout time.Duration) (*nntp.Conn, error) {
	c, err := nntp.Dial(s.PostHost, s.Port, true, timeout, nil)
	if err != nil {
		return nil, err
	}
	if user, pass := s.Credentials(); user != "" {
		if err := c.Auth(user, pass); err != nil {
			c.Close()
			return nil, err
		}
	}
	c.ModeReader()
	return c, nil
}

// networkOpen reports a bind address other machines can reach.
func networkOpen(bind string) bool {
	host, _, err := net.SplitHostPort(bind)
	if err != nil || host == "localhost" {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return host == "" || err != nil || !ip.IsLoopback()
}

// listenFailure words why bind cannot be listened on. Only a port in use is
// "taken": an address the machine no longer has (a NAS whose IP changed) or
// a port it may not open would send the user looking for a program that
// isn't there.
func listenFailure(bind, path string, err error) string {
	if addrInUse(err) {
		return i18n.Tf("%s is taken by another program. Choose another Api.Bind in %s.", bind, path)
	}
	return i18n.Tf("pmpwrk cannot listen on %s (%v). Check Api.Bind in %s.", bind, err, path)
}

var (
	errWebQuit  = errors.New("quit from the web interface")
	errTrayQuit = errors.New("quit from the tray")
)

// logShutdown names what ended ctx; anything but a Quit item is a signal.
func logShutdown(log *slog.Logger, ctx context.Context) {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errWebQuit):
		log.Info("quit from the web interface — running job is being paused, progress is preserved")
		return
	case errors.Is(cause, errTrayQuit):
		log.Info("quit from the tray — running job is being paused, progress is preserved")
		return
	}
	log.Info("signal received — running job is being paused, progress is preserved")
}

// newHTTPServer serves h until ctx ends. Every request inherits ctx: an
// open event stream would otherwise hold Shutdown for its whole timeout.
func newHTTPServer(ctx context.Context, h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
}

// reportStart tells what the start found. In a desktop session it goes
// through log, the file StartLog opened, one record per line to keep the
// overview aligned; a terminal gets the plain lines on w.
func reportStart(log *slog.Logger, session bool, w io.Writer, created bool, path string, cfg *config.Config) {
	first := i18n.Tf("Wrote a first %s; the web interface sets up the rest.", path)
	if !session {
		if created {
			fmt.Fprintln(w, first)
		}
		fmt.Fprint(w, cfg.String())
		return
	}
	if created {
		log.Info(first)
	}
	for _, line := range strings.Split(strings.TrimRight(cfg.String(), "\n"), "\n") {
		log.Info(line)
	}
}

// greetRunning answers a second start: the line for a terminal, the page
// for a desktop, where nobody reads stderr (docs/pumpwerk-tray-design.md §2).
func greetRunning(w io.Writer, url string, show func(string)) {
	fmt.Fprint(w, i18n.Tf("pmpwrk is already running at %s.\n", url))
	show(url)
}

// running reports the address of a pmpwrk the instance file points at,
// empty if none answers there — a crash leaves a stale file behind.
func running(instance string) string {
	url, _ := appfile.ReadInstance(instance)
	if url == "" || !web.Probe.Alive(url) {
		return ""
	}
	return url
}

// show opens url where there is a desktop; elsewhere the address on
// stderr has to do.
func show(url string) {
	if err := desktop.Browse(url); err != nil && !errors.Is(err, desktop.ErrNoBrowser) {
		slog.Warn("browser_not_opened", "err", err)
	}
}

// cmdServe runs the service. In a desktop session it adds the desktop mode
// of cmd/turbine/web.go — log file, dialogs, browser, tray; outside one it
// stays the NAS service it was (docs/pumpwerk-tray-design.md §2).
func cmdServe(args []string) {
	flags := flag.NewFlagSet("serve", flag.ExitOnError)
	conf := flags.String("c", "", i18n.T("configuration file (default: pmpwrk.conf in the user configuration directory)"))
	noBrowser := flags.Bool("no-browser", false, i18n.T("do not open the browser on start, as for a start at login"))
	trayOn := flags.Bool("tray", false, i18n.T("show the tray icon even when started from a terminal"))
	trayOff := flags.Bool("no-tray", false, i18n.T("show no tray icon"))
	flags.Parse(args)

	session := desktop.Session()
	if session {
		cli.Alert = desktop.FatalAlert("pmpwrk", desktop.Alert)
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	dir, err := appfile.Dir()
	if err != nil {
		cli.Die("%v", err)
	}
	// A second start finds the first by this file and leaves it running
	// (docs/web-design.md §2.4).
	instance := filepath.Join(dir, "pmpwrk-instance")
	// The log starts before the configuration, so its warnings reach the
	// file too. Only in a desktop session: a NAS keeps its log on stderr,
	// and the page links /log only when there is one.
	logPath := ""
	if session {
		// Before StartLog: OpenLog empties a log past 1 MB, and a second
		// double click would wipe the log of the pmpwrk still running.
		if url := running(instance); url != "" {
			greetRunning(os.Stderr, url, show)
			return
		}
		if logPath = desktop.StartLog(dir, "pmpwrk.log"); logPath != "" {
			log = slog.Default()
		}
	}

	path, named := confPath(*conf)
	created, err := ensureConf(path, named)
	if err != nil {
		cli.Die(i18n.T("configuration: %v"), err)
	}
	cfg, warnings, err := config.Load(path)
	if err != nil {
		cli.Die("%v", err)
	}
	reportStart(log, session, os.Stderr, created, path, cfg)
	for _, w := range warnings {
		log.Warn(w)
	}
	if cfg.Api.Token == "" {
		cli.Die("%s", i18n.T("Api.Token is empty — the interface controls uploads and hands out "+
			"tokens the password can be derived from"))
	}
	if cfg.StateDir == "" {
		cli.Die("%s", i18n.T("StateDir is missing — without a state directory no job survives a restart"))
	}
	if user, _ := cfg.Credentials(); user == "" {
		log.Warn(i18n.T("no server user set — posting will fail until the settings page or pmpwrk.conf names one"))
	}
	mode := desktop.Decide(session, cfg.Desktop.Tray, desktop.Force(*trayOn, *trayOff))

	if url := running(instance); url != "" {
		greetRunning(os.Stderr, url, show)
		return
	}
	ln, err := net.Listen("tcp", cfg.Api.Bind)
	if err != nil {
		if url := cli.PageAddress(cfg.Api.Bind); web.Probe.Alive(url) {
			greetRunning(os.Stderr, url, show)
			return
		}
		cli.Die("%s", listenFailure(cfg.Api.Bind, path, err))
	}
	url := cli.PageAddress(cfg.Api.Bind)

	store, err := state.NewStore(cfg.StateDir)
	if err != nil {
		cli.Die("%v", err)
	}
	// Every worker gets its own connection.
	poster := func(s config.ServerConfig) (upload.Articles, error) { return dial(s, 60*time.Second) }
	d := daemon.New(*cfg, store, poster, log)
	// Reading goes through the other host: a reading host may answer POST with 440.
	d.SetReader(func(s config.ServerConfig) (*nntp.Conn, error) {
		s.PostHost = s.ReadHost
		return dial(s, 60*time.Second)
	})
	if err := d.Resume(); err != nil {
		cli.Die(i18n.T("resume: %v"), err)
	}

	// A server restart sends SIGTERM, the settings page's Quit cancels the
	// same context. The running job is paused, its progress stays in the
	// bitmap — the next start catches up on what's missing.
	sigCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	ctx, cancelCause := context.WithCancelCause(sigCtx)
	defer cancelCause(nil)
	stop := func() { cancelCause(nil) }

	serviceDone := make(chan struct{})
	go func() {
		d.Run(ctx)
		close(serviceDone)
	}()
	go d.Watch(ctx)
	// The rounds announce what they found on their way out, so the shutdown
	// waits for them as for the service (docs/pumpwerk-aftercare-design.md §9).
	var rounds sync.WaitGroup
	rounds.Add(2)
	go func() { defer rounds.Done(); d.Aftercare(ctx) }()
	go func() { defer rounds.Done(); d.Confirm(ctx) }()

	exe, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	bundled := runtime.GOOS == "darwin" && desktop.Bundled(exe)
	// Only in a desktop session: over SSH, as a service or on a NAS nobody
	// logs in to start pmpwrk (docs/release-design.md §3.4).
	var autostart web.Autostart
	if session {
		autostart = startAtLogin(runtime.GOOS, dir, exe, bundled)
	}
	// Before the tray: the process' AppUserModelID must be set before it
	// shows anything (docs/release-design.md §3.5).
	registered := false
	if session {
		if err := desktop.Register(appID, dir); err != nil {
			log.Warn("aumid_register_failed", "err", err)
		} else {
			registered = true
		}
	}
	lang := trayLang(*cfg)
	status, tog := trayStatus(lang, d.Status(), time.Local)
	// The toggle cannot be clicked before the tray's loop runs, which is
	// long after tray is set.
	var tray *desktop.Tray
	shell := desktop.Open(desktop.Start{
		Icon: desktop.Icon{Name: "pmpwrk", Black: trayBlack, White: trayWhite},
		Mode: mode, Bundled: bundled, URL: url, NoBrowser: *noBrowser, Show: show,
		Open: i18n.TIn(lang, "Open pmpwrk"), Quit: i18n.TIn(lang, "Quit"),
		OnQuit: func() { cancelCause(errTrayQuit) },
		Status: status, Toggle: tog, OnToggle: func() { toggle(d, tray) },
	})
	tray = shell.Tray()
	if tray != nil && registered {
		tray.SetAppID(appID)
	}

	var testNotify func() error
	if tray != nil && tray.CanNotify() {
		testNotify = func() error {
			l := trayLang(d.Config())
			done := make(chan error, 1)
			go func() {
				done <- tray.TestNotify("pmpwrk", i18n.TIn(l, "Notifications from pmpwrk arrive."), url+"settings#desktop")
			}()
			select {
			case err := <-done:
				return err
			case <-time.After(8 * time.Second):
				return desktop.ErrNotifyTimeout
			}
		}
	}
	pages, err := web.New(web.Options{
		TestNotify: testNotify,
		Daemon:     d, Store: store,
		API:       api.New(d, store, func() string { return d.Config().Api.Token }, log),
		Dial:      func(s config.ServerConfig) (*nntp.Conn, error) { return dial(s, 15*time.Second) },
		Quit:      func() { cancelCause(errWebQuit) },
		ShowTray:  shell.ShowTray(),
		LogPath:   logPath,
		Autostart: autostart,
	})
	if err != nil {
		cli.Die("%v", err)
	}
	srv := newHTTPServer(ctx, pages.Handler())
	if err := appfile.WriteInstance(instance, url); err != nil {
		log.Warn("instance_file_unwritable", "error", err)
	}
	defer appfile.RemoveInstance(instance)
	if tray != nil {
		// Notify is safe from any goroutine and returns at once.
		d.SetOnRed(func(ns []daemon.Notice) { notifyRed(tray, trayLang(d.Config()), strings.TrimSuffix(url, "/"), ns) })
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		go watchTray(ctx, tray, d, ticker.C, time.Local)
	}
	go func() {
		log.Info("interface ready", "address", cfg.Api.Bind)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("interface stopped", "error", err)
			stop()
		}
	}()
	fmt.Fprint(os.Stderr, i18n.Tf("pmpwrk at %s\n", url))
	if cfg.Web.Password == "" && networkOpen(cfg.Api.Bind) {
		fmt.Fprintln(os.Stderr, i18n.T("The interface is open to the network; set a password on the settings page."))
		log.Warn("interface_open_to_network", "address", cfg.Api.Bind)
	}
	// From a terminal pmpwrk opens no browser, not even with -tray: the
	// browser at start belongs to the desktop mode (docs/pumpwerk-tray-design.md §2).
	if session && shell.BrowserAtStart() {
		show(url)
	}
	// With a tray its loop holds the main thread and this runs beside it;
	// the tray goes once it returns.
	shell.Run(func() error {
		<-ctx.Done()
		logShutdown(log, ctx)

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Error("interface didn't shut down cleanly", "error", err)
		}
		// Wait for the running article and the bitmap, and for the rounds and
		// buttons to send their notices, but not forever — a hanging
		// connection must not keep the process from ending. The server is
		// shut down by now, so no button starts another action.
		allDone := make(chan struct{})
		go func() {
			<-serviceDone
			rounds.Wait()
			d.WaitActions()
			close(allDone)
		}()
		select {
		case <-allDone:
		case <-time.After(30 * time.Second):
			log.Error("service didn't stop within 30s — progress or a red notice " +
				"may be missing since the last sync")
		}
		log.Info("stopped")
		return nil
	})
}
