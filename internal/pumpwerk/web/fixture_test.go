package web

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/api"
	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/pumpwerk/upload"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/nntp/nntptest"
	"github.com/us3tech/us3/internal/shared/token"
)

// baseConf is the fixture's pmpwrk.conf; $DIR is its directory, $PORT the
// news server's. Posting goes over plain NNTP to nntptest, one connection,
// so an upload held at the nth article stands exactly there.
const baseConf = `MainDir  = $DIR
InDir    = ${MainDir}/in
DoneDir  = ${MainDir}/done
StateDir = ${MainDir}/state
Watch.Mode          = manual
Watch.SettleSeconds = 0
Server.PostHost    = 127.0.0.1
Server.ReadHost    = 127.0.0.1
Server.Port        = $PORT
Server.Connections = 1
Server.User = poster
Server.Pass = secret
Upload.Group     = alt.binaries.test
Upload.From      = us3 <us3@example.invalid>
Upload.BlockSize = 128
Upload.Recovery  = 10
Upload.Retries   = -1
Api.Bind  = 127.0.0.1:8666
Api.Token = test-api-token
Aftercare.IntervalHours = 0
`

// scene is what a fixture starts with. A job's Source may begin with
// $IN, $DONE or $DIR.
type scene struct {
	conf   string         // "" is baseConf
	jobs   []*state.Job   // written before the service starts
	queue  []string       // queue.json
	files  map[string]int // name → size, in InDir
	hold   int            // nntptest holds every POST after this many
	quit   bool
	notify func() error // TestNotify is set
	tray   bool         // ShowTray is set
	start  bool         // Autostart is set
	log    string       // LogPath holds this text; "" sets no LogPath
}

type fixture struct {
	t       *testing.T
	dir     string
	news    *nntptest.Server
	store   *state.Store
	d       *daemon.Service
	s       *Server
	h       http.Handler
	srv     *httptest.Server
	quits   atomic.Int32
	trays   []bool // what ShowTray was called with
	traysMu sync.Mutex
	start   *fakeAutostart // nil without scene.start
	port    string         // the news server's
}

func plainDial(s config.ServerConfig) (*nntp.Conn, error) {
	c, err := nntp.Dial(s.PostHost, s.Port, false, 10*time.Second, nil)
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

func newFixture(t *testing.T, sc scene) *fixture {
	t.Helper()
	news, err := nntptest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { news.Close() })
	if sc.hold > 0 {
		news.HoldPostsAfter(sc.hold)
	}
	dir := t.TempDir()
	_, port := news.HostPort()
	conf := sc.conf
	if conf == "" {
		conf = baseConf
	}
	path := filepath.Join(dir, "pmpwrk.conf")
	text := strings.NewReplacer("$DIR", dir, "$PORT", strconv.Itoa(port)).Replace(conf)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{cfg.InDir, cfg.DoneDir} {
		if d != "" {
			os.MkdirAll(d, 0o700)
		}
	}
	for name, size := range sc.files {
		if err := os.WriteFile(filepath.Join(cfg.InDir, name), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := state.NewStore(cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	places := strings.NewReplacer("$IN", cfg.InDir, "$DONE", cfg.DoneDir, "$DIR", dir)
	for _, a := range sc.jobs {
		j := *a
		j.Source = places.Replace(j.Source)
		if err := store.Write(&j); err != nil {
			t.Fatal(err)
		}
	}
	if sc.queue != nil {
		b, _ := json.Marshal(sc.queue)
		os.WriteFile(filepath.Join(cfg.StateDir, "queue.json"), b, 0o600)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := daemon.New(*cfg, store, func(s config.ServerConfig) (upload.Articles, error) { return plainDial(s) }, log)
	// The strip shows times and the rate; a stopped clock keeps the pages
	// the same from run to run.
	d.Freeze(at("2026-10-08T09:30:00Z"))
	if err := d.Resume(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); d.Run(ctx) }()
	go func() { defer wg.Done(); d.Watch(ctx) }()
	t.Cleanup(func() { cancel(); news.ReleasePosts(); wg.Wait() })

	f := &fixture{t: t, dir: dir, news: news, store: store, d: d, port: strconv.Itoa(port)}
	o := Options{
		Daemon: d, Store: store, Dial: plainDial, Location: time.UTC,
		API: api.New(d, store, func() string { return d.Config().Api.Token }, log),
	}
	if sc.quit {
		o.Quit = func() { f.quits.Add(1) }
	}
	if sc.notify != nil {
		o.TestNotify = sc.notify
	}
	if sc.tray {
		o.ShowTray = func(on bool) { f.traysMu.Lock(); f.trays = append(f.trays, on); f.traysMu.Unlock() }
	}
	if sc.start {
		f.start = &fakeAutostart{}
		o.Autostart = f.start
	}
	if sc.log != "" {
		o.LogPath = filepath.Join(dir, "pmpwrk.log")
		if err := os.WriteFile(o.LogPath, []byte(sc.log), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if f.s, err = New(o); err != nil {
		t.Fatal(err)
	}
	f.h = f.s.Handler()
	f.srv = httptest.NewServer(f.h)
	t.Cleanup(f.srv.Close)
	return f
}

// fixedHost is what every request without a network names: pages may
// print it, and a test server's port differs from run to run.
const fixedHost = "127.0.0.1:8666"

// call sends one request through h without a network. A "Host" pair in
// header sets the request's host instead of a header.
func call(t *testing.T, h http.Handler, method, target string, form url.Values, header ...string) *http.Response {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	r := httptest.NewRequest(method, "http://"+fixedHost+target, body)
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(header); i += 2 {
		if header[i] == "Host" {
			r.Host = header[i+1]
			continue
		}
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result()
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// running waits until the running job has posted n articles.
func (f *fixture) running(n int) daemon.Status {
	f.t.Helper()
	for i := 0; i < 500; i++ {
		if st := f.d.Status(); st.Current != nil && st.Posted == n {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("no job stands at article %d: %+v", n, f.d.Status())
	return daemon.Status{}
}

// settled waits until the source lists n files, none still growing.
func (f *fixture) settled(n int) []daemon.SourceFile {
	f.t.Helper()
	var files []daemon.SourceFile
	for i := 0; i < 500; i++ {
		files = f.d.Sources()
		growing := false
		for _, s := range files {
			growing = growing || s.State == daemon.FileGrowing
		}
		if len(files) == n && !growing {
			return files
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("source %+v, want %d settled files", files, n)
	return nil
}

func (f *fixture) waitStatus(id string, want state.Status) *state.Job {
	f.t.Helper()
	for i := 0; i < 500; i++ {
		if a, err := f.store.Read(id); err == nil && a.Status == want {
			return a
		}
		time.Sleep(10 * time.Millisecond)
	}
	a, _ := f.store.Read(id)
	f.t.Fatalf("job %s is %+v, want %s", id, a, want)
	return nil
}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func mustToken(t *testing.T, size uint64) string {
	t.Helper()
	tok, err := token.New(size, 375, "mkv", 10)
	if err != nil {
		t.Fatal(err)
	}
	return tok.String()
}

// The busy scene: one job uploading and held at article 3, two waiting,
// and one finished job of every kind; in the source, a file of every
// state. Fixed ids and times, so the pages are the same in every run.
const (
	idTears  = "20261008-090000-aaaaaa"
	idSpring = "20261008-090100-bbbbbb"
	idHero   = "20261008-090200-cccccc"
	idBunny  = "20261006-211400-dddddd"
	idSintel = "20260928-080200-eeeeee"
	idDream  = "20260912-174000-ffffff"
	idCosmos = "20261008-093100-111111"
	idAgent  = "20261007-120000-222222"
	idOld    = "20261001-100000-333333"
)

func busy(t *testing.T) scene {
	job := func(id, src string, size int64, st state.Status, created string) *state.Job {
		return &state.Job{ID: id, Source: src, Size: size, Status: st, Group: "alt.binaries.test",
			From: "us3 <us3@example.invalid>", Created: at(created)}
	}
	tears := job(idTears, "$IN/Tears of Steel (2012).mkv", 800_000, state.Pending, "2026-10-08T09:00:00Z")
	spring := job(idSpring, "$IN/Spring (2019).mkv", 1000, state.Pending, "2026-10-08T09:01:00Z")
	hero := job(idHero, "$IN/Hero (2018).mkv", 1000, state.Pending, "2026-10-08T09:02:00Z")
	done := func(id, name string, size int64, finished string) *state.Job {
		a := job(id, "$DONE/"+name, size, state.Done, finished)
		a.Token, a.Finished = mustToken(t, uint64(size)), at(finished)
		return a
	}
	bunny := done(idBunny, "Big Buck Bunny (2008).mkv", 3_100_000_000, "2026-10-06T21:14:00Z")
	bunny.LastCheck = at("2026-10-07T09:00:00Z")
	sintel := done(idSintel, "Sintel (2010).mkv", 4_400_000_000, "2026-09-28T08:02:00Z")
	sintel.LastCheck, sintel.SegmentsMissing, sintel.Repairable = at("2026-10-05T03:00:00Z"), 7, "source"
	sintel.NSeg, sintel.NPar2, sintel.CushionLost, sintel.CushionLeft = 40_800, 400, 7, 640
	sintel.LostSegments = state.Ranges{{From: 5_900, To: 5_903}, {From: 24_300, To: 24_302}}
	sintel.FindingsKnown = true
	dream := done(idDream, "Elephants Dream (2006).mkv", 1_800_000_000, "2026-09-12T17:40:00Z")
	cosmos := job(idCosmos, "$IN/Cosmos Laundromat (2015).mkv", 1000, state.Failed, "2026-10-08T09:31:00Z")
	cosmos.Error, cosmos.Attempts, cosmos.Finished = "AUTHINFO PASS: 502 Authentication Failed", 3, at("2026-10-08T09:31:30Z")
	agent := job(idAgent, "$IN/Agent 327 (2017).mkv", 1000, state.Stopped, "2026-10-07T12:00:00Z")
	agent.Finished = at("2026-10-07T12:05:00Z")
	old := job(idOld, "$DIR/Old Clip.ts", 1000, state.Rejected, "2026-10-01T10:00:00Z")
	old.Error, old.Finished = "no code for the extension ts", at("2026-10-01T10:00:00Z")
	return scene{
		jobs:  []*state.Job{tears, spring, hero, bunny, sintel, dream, cosmos, agent, old},
		queue: []string{idTears, idSpring, idHero},
		files: map[string]int{
			"Tears of Steel (2012).mkv": 800_000, "Spring (2019).mkv": 1000, "Hero (2018).mkv": 1000,
			"Cosmos Laundromat (2015).mkv": 1000, "Agent 327 (2017).mkv": 1000,
			"Coffee Run (2020).mkv": 1000, "Sprite Fright.ts": 1000,
		},
		hold: 3,
	}
}

// fakeAutostart is the start-at-login entry; fail makes Set fail.
type fakeAutostart struct {
	mu   sync.Mutex
	on   bool
	sets []bool
	fail error
}

func (a *fakeAutostart) On() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.on
}

func (a *fakeAutostart) Set(on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sets = append(a.sets, on)
	if a.fail != nil {
		return a.fail
	}
	a.on = on
	return nil
}

func (a *fakeAutostart) calls() []bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]bool(nil), a.sets...)
}
