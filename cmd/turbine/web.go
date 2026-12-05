package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/desktop"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/turbine/handler"
	"github.com/us3tech/us3/internal/turbine/settings"
	"github.com/us3tech/us3/internal/turbine/web"
)

// cmdServe runs the interface, WebDAV and — on Linux, when set — the mount
// from one process with one pool (docs/web-design.md §2.1). A double click
// passes no flags, so nothing may depend on them (§2.2).
func cmdServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	c := addCommon(fs)
	webPort := fs.Int("web-port", 0, i18n.T("port of the web interface (default: from the settings file, 8765)"))
	settingsPath := fs.String("settings", "", i18n.T("settings file (default: in the user configuration directory)"))
	noBrowser := fs.Bool("no-browser", false, i18n.T("do not open the browser on start, as for a start at login"))
	trayOn := fs.Bool("tray", false, i18n.T("show the tray icon even when started from a terminal"))
	trayOff := fs.Bool("no-tray", false, i18n.T("show no tray icon"))
	fs.Parse(args)

	detached := desktop.Detach()
	if detached {
		cli.Alert = desktop.FatalAlert("turbine", desktop.Alert)
	}

	dir := c.paths()
	if *settingsPath == "" {
		*settingsPath = filepath.Join(dir, "settings")
	}
	instance := filepath.Join(dir, "instance")
	prevPath := filepath.Join(dir, "previous-handler")

	if url := running(instance); url != "" {
		fmt.Fprint(os.Stderr, i18n.Tf("turbine is already running at %s.\n", url))
		show(url)
		return
	}

	logPath := ""
	if detached {
		logPath = desktop.StartLog(dir, "turbine.log")
	}

	set, err := settings.Load(*settingsPath)
	if err != nil {
		cli.Die(i18n.T("settings file: %v"), err)
	}
	mode := desktop.Decide(detached, set.Tray, desktop.Force(*trayOn, *trayOff))
	port := set.Port
	if *webPort != 0 {
		port = *webPort
	}
	file, acc := c.access()

	// Every interface: the audience runs a home network and watches on
	// another device (docs/web-design.md §2.5).
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		local := fmt.Sprintf("http://127.0.0.1:%d/", port)
		if web.Alive(local) {
			fmt.Fprint(os.Stderr, i18n.Tf("turbine is already running at %s.\n", local))
			show(local)
			return
		}
		// Not another port in silence: WebDAV clients such as Plex have
		// stored this one (docs/web-design.md §6.2).
		cli.Die(i18n.T("Port %d is taken by another program. Choose another one with -web-port or with Port in %s."), port, *settingsPath)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/", port)

	httpSrv := &http.Server{
		// No WriteTimeout: a video stream and the status stream run for as
		// long as someone watches.
		ReadHeaderTimeout: 10 * time.Second,
	}
	// Menu, settings page and the first signal all end the service the
	// same way (docs/desktop-design.md §3.1).
	stop := func() { httpSrv.Close() }

	// Listen must come before NewTray (docs/desktop-design.md §3.2), yet a
	// link's notification goes through the tray: the callback reads its
	// System under a lock, and the tray takes it over once it exists.
	exe, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	bundled := runtime.GOOS == "darwin" && desktop.Bundled(exe)
	var (
		notifyMu sync.Mutex
		notify   handler.System
		link     func(string)
	)
	if mode.Loop() && bundled {
		sys, err := handler.Native()
		if err != nil {
			cli.Die("%v", err)
		}
		notify = sys
		link = func(raw string) {
			notifyMu.Lock()
			sys := notify
			notifyMu.Unlock()
			onLink(raw, c.libPath, prevPath, sys)
		}
	}
	// Before the tray: the process' AppUserModelID must be set before it
	// shows anything (docs/release-design.md §3.5).
	registered := false
	if detached {
		if err := desktop.Register(appID, dir); err != nil {
			slog.Warn("aumid_register_failed", "err", err)
		} else {
			registered = true
		}
	}
	shell := desktop.Open(desktop.Start{
		Icon: desktop.Icon{Name: "turbine", Black: trayBlack, White: trayWhite},
		Mode: mode, Bundled: bundled, URL: url, NoBrowser: *noBrowser, Show: show,
		Open: i18n.T("Open turbine"), Quit: i18n.T("Quit"), OnQuit: stop, Link: link,
	})
	if tray := shell.Tray(); tray != nil && registered {
		tray.SetAppID(appID)
	}
	if tray := shell.Tray(); tray != nil && notify != nil {
		notifyMu.Lock()
		notify = trayNotifier{System: notify, tray: tray}
		notifyMu.Unlock()
	}

	sys := newSystem(exe, handler.BundleOf(exe), i18n.Lang(), c.libPath, prevPath)
	sysOpt := sys.option()
	if mode.Detached {
		// Never on the main thread, and its failures are for the log only —
		// refresh itself takes care not to log a link (docs/desktop-design.md
		// §4.3).
		go sys.refresh()
	}

	// -no-tray is how a service manager starts turbine (DSM package, Docker):
	// the tray switch would be overruled by the flag, and stopping belongs to
	// the manager, so the settings page offers neither.
	quit, showTray := stop, shell.ShowTray()
	if *trayOff {
		quit, showTray = nil, nil
	}
	srv := web.New(web.Options{
		LibraryPath: c.libPath, AccessPath: c.accessPath, SettingsPath: *settingsPath,
		Access: acc, FileAccess: file, Settings: set, Port: port, Mount: mountFunc,
		LogPath: logPath, Quit: quit, ShowTray: showTray, System: sysOpt,
		TrustAnyName: os.Getenv("US3_TRUST_ANY_NAME") == "1",
	})
	httpSrv.Handler = srv.Handler()
	if err := appfile.WriteInstance(instance, url); err != nil {
		slog.Warn("instance_file_unwritable", "err", err)
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go desktop.OnSignals(sig, stop, instance, os.Exit)

	fmt.Fprint(os.Stderr, i18n.Tf("turbine at %s — WebDAV at %sdav/\n", url, url))
	if shell.BrowserAtStart() {
		show(url)
	}
	err = shell.Run(func() error {
		err := httpSrv.Serve(ln)
		srv.Close()
		appfile.RemoveInstance(instance)
		return err
	})
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		cli.Die("%v", err)
	}
}

// running reports the address of a turbine the instance file points at,
// empty if none answers there — a crash leaves a stale file behind.
func running(instance string) string {
	url, err := appfile.ReadInstance(instance)
	if err != nil || url == "" || !web.Alive(url) {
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
