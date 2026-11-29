package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/pumpwerk/web"
	"github.com/us3tech/us3/internal/shared/appfile"
)

func TestWithoutAFileTheFirstStartWritesOne(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("US3_CONFIG_DIR", dir)
	path, named := confPath("")
	if named || path != filepath.Join(dir, "pmpwrk.conf") {
		t.Fatalf("%q, %v", path, named)
	}
	created, err := ensureConf(path, named)
	if err != nil || !created {
		t.Fatalf("created %v, %v", created, err)
	}
	c, _, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.MainDir != filepath.Join(dir, "pmpwrk") || c.Watch.Mode != config.ModeManual {
		t.Errorf("MainDir %q, mode %q", c.MainDir, c.Watch.Mode)
	}
	if created, err := ensureConf(path, named); err != nil || created {
		t.Errorf("a second start: created %v, %v", created, err)
	}
}

// A typo on a NAS must not create a fresh configuration next to the real
// one (docs/pumpwerk-ui-design.md §3).
func TestANamedFileThatIsMissingIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "typo.conf")
	if _, err := ensureConf(path, true); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err %v, want fs.ErrNotExist", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the named file was created")
	}
}

// An open event stream must end with the service, or Shutdown waits its
// whole timeout for it.
func TestQuitEndsAnOpenEventStreamPromptly(t *testing.T) {
	store, err := state.NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	none := func(config.ServerConfig) (upload.Articles, error) { return nil, io.EOF }
	d := daemon.New(*config.Defaults(), store, none, slog.New(slog.NewTextHandler(io.Discard, nil)))
	pages, err := web.New(web.Options{Daemon: d, Store: store, API: http.NotFoundHandler()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, quit := context.WithCancel(context.Background())
	defer quit()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := newHTTPServer(ctx, pages.Handler())
	go srv.Serve(ln)

	resp, err := http.Get("http://" + ln.Addr().String() + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if line, err := bufio.NewReader(resp.Body).ReadString('\n'); err != nil || !strings.HasPrefix(line, ": ready") {
		t.Fatalf("the stream did not open: %q, %v", line, err)
	}

	quit()
	start := time.Now()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("Shutdown took %v with an open event stream", took)
	}
}

func TestNetworkOpen(t *testing.T) {
	for bind, want := range map[string]bool{
		"127.0.0.1:8666": false, "localhost:8666": false, "[::1]:8666": false,
		"0.0.0.0:8666": true, ":8666": true, "[::]:8666": true, "192.168.1.5:8666": true, "nas.local:8666": true,
	} {
		if got := networkOpen(bind); got != want {
			t.Errorf("networkOpen(%q) = %v, want %v", bind, got, want)
		}
	}
}

// Only a port in use is "taken by another program"; any other failure
// names its cause, or the user goes looking for a program that isn't there.
func TestListenFailureNamesItsCause(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, inUse := net.Listen("tcp", ln.Addr().String())
	if inUse == nil {
		t.Fatal("a port in use could be listened on twice")
	}
	taken := listenFailure(ln.Addr().String(), "pmpwrk.conf", inUse)
	if !strings.Contains(taken, "taken by another program") {
		t.Errorf("port in use: %q", taken)
	}

	// TEST-NET-1 (RFC 5737): an address this machine does not have.
	_, notHere := net.Listen("tcp", "192.0.2.1:0")
	if notHere == nil {
		t.Skip("192.0.2.1 is an address of this machine")
	}
	msg := listenFailure("192.0.2.1:0", "pmpwrk.conf", notHere)
	if strings.Contains(msg, "taken by another program") {
		t.Errorf("an address the machine lacks reads as taken: %q", msg)
	}
	if !strings.Contains(msg, notHere.Error()) || !strings.Contains(msg, "pmpwrk.conf") {
		t.Errorf("%q names neither the cause %q nor the file", msg, notHere)
	}
}

func TestShutdownLogTellsQuitFromSignal(t *testing.T) {
	for _, c := range []struct {
		name  string
		cause error
		want  string
	}{
		{"web quit", errWebQuit, "quit from the web interface"},
		{"tray quit", errTrayQuit, "quit from the tray"},
		{"signal", context.Canceled, "signal received"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var buf strings.Builder
			log := slog.New(slog.NewTextHandler(&buf, nil))
			ctx, cancel := context.WithCancelCause(context.Background())
			cancel(c.cause)
			logShutdown(log, ctx)
			if !strings.Contains(buf.String(), c.want) {
				t.Errorf("log %q lacks %q", buf.String(), c.want)
			}
		})
	}
}

// Without a terminal nobody reads the line, so a second start opens the
// first one's page as well (docs/pumpwerk-tray-design.md §2).
func TestASecondStartOpensThePage(t *testing.T) {
	const url = "http://127.0.0.1:8666/"
	var buf strings.Builder
	var shown []string
	greetRunning(&buf, url, func(u string) { shown = append(shown, u) })
	if !strings.Contains(buf.String(), url) {
		t.Errorf("output %q lacks the address", buf.String())
	}
	if len(shown) != 1 || shown[0] != url {
		t.Errorf("show called with %q, want once with %q", shown, url)
	}
}

// A desktop start asks this before its log opens; a stale file from a crash
// must not count as a pmpwrk that runs.
func TestRunningAnswersOnlyForALivePmpwrk(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle("GET /_pmpwrk", web.Probe)
	srv := httptest.NewServer(mux)
	url := srv.URL + "/"
	instance := filepath.Join(t.TempDir(), "pmpwrk-instance")
	if got := running(instance); got != "" {
		t.Errorf("without a file: %q", got)
	}
	if err := appfile.WriteInstance(instance, url); err != nil {
		t.Fatal(err)
	}
	if got := running(instance); got != url {
		t.Errorf("live: %q, want %q", got, url)
	}
	srv.Close()
	if got := running(instance); got != "" {
		t.Errorf("stale file: %q", got)
	}
}

// In a desktop session log is the file logger; what a start reports must
// reach the file, not only a stderr nobody reads.
func TestTheStartReportReachesTheLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pmpwrk.conf")
	if err := config.Create(path, filepath.Join(filepath.Dir(path), "pmpwrk")); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var buf strings.Builder
	log := slog.New(slog.NewTextHandler(&buf, nil))
	reportStart(log, true, io.Discard, true, path, cfg)
	for _, want := range []string{"Wrote a first", "MainDir", cfg.StateDir, cfg.Api.Bind} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, buf.String())
		}
	}
	if strings.Contains(buf.String(), cfg.Api.Token) {
		t.Error("the log carries the token")
	}
	if strings.Count(buf.String(), "level=INFO") < 2 {
		t.Errorf("want one record per line:\n%s", buf.String())
	}
}

// A terminal keeps the plain overview, without log prefixes.
func TestTheStartReportInATerminalIsPlain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pmpwrk.conf")
	if err := config.Create(path, filepath.Join(filepath.Dir(path), "pmpwrk")); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var logged, out strings.Builder
	reportStart(slog.New(slog.NewTextHandler(&logged, nil)), false, &out, true, path, cfg)
	if logged.Len() != 0 {
		t.Errorf("a terminal start logged:\n%s", logged.String())
	}
	if !strings.HasPrefix(out.String(), "Wrote a first") || !strings.Contains(out.String(), cfg.String()) || strings.Contains(out.String(), "level=") {
		t.Errorf("terminal output:\n%s", out.String())
	}
}
