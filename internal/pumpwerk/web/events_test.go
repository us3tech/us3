package web

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/shared/webui/auth"
)

// lines reads the stream's lines into a channel until it ends.
func lines(t *testing.T, resp *http.Response) <-chan string {
	t.Helper()
	ch := make(chan string)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			ch <- sc.Text()
		}
	}()
	return ch
}

func await(t *testing.T, ch <-chan string, want string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case l, ok := <-ch:
			if !ok {
				t.Fatalf("the stream ended before %q", want)
			}
			if strings.Contains(l, want) {
				return
			}
		case <-deadline:
			t.Fatalf("no %q within 5 s", want)
		}
	}
}

// ended waits until ch closes.
func ended(t *testing.T, ch <-chan string, what string) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal(what)
		}
	}
}

func (f *fixture) noStreams() {
	f.t.Helper()
	for i := 0; i < 300; i++ {
		if f.s.streams.Load() == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("%d streams still open", f.s.streams.Load())
}

func openStream(t *testing.T, ctx context.Context, base string, cookie *http.Cookie) *http.Response {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, "GET", base+"/events", nil)
	req.Header.Set("Accept-Language", "en")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestTheStreamSendsProgressAndChanges(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	resp := openStream(t, context.Background(), f.srv.URL, nil)
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type %q", ct)
	}
	ch := lines(t, resp)
	await(t, ch, "event: progress")
	await(t, ch, `3 of`)
	f.d.Move(idHero, 0)
	await(t, ch, "event: changed")
}

// docs/pumpwerk-ui-design.md §2: the token is the key. The running job
// holds one from its start; neither it nor the API token nor the server
// password may pass through the stream.
func TestTheStreamCarriesNoSecret(t *testing.T) {
	f := newFixture(t, busy(t))
	st := f.running(3)
	if st.Current.Token == "" {
		t.Fatal("the running job has no token yet; the test proves nothing")
	}
	resp := openStream(t, context.Background(), f.srv.URL, nil)
	ch := lines(t, resp)
	var seen []string
	deadline := time.After(2500 * time.Millisecond)
	for collecting := true; collecting; {
		select {
		case l := <-ch:
			seen = append(seen, l)
		case <-deadline:
			collecting = false
		}
	}
	all := strings.Join(seen, "\n")
	if !strings.Contains(all, "event: progress") {
		t.Fatalf("no progress to look at:\n%s", all)
	}
	for _, secret := range []string{st.Current.Token, "test-api-token", "secret"} {
		if strings.Contains(all, secret) {
			t.Errorf("the stream carries %q:\n%s", secret, all)
		}
	}
}

func TestTheStreamEndsWithItsSession(t *testing.T) {
	hash, err := auth.Hash("pw")
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, scene{conf: baseConf + "Web.Password = " + hash + "\n"})
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	login, err := noFollow.PostForm(f.srv.URL+"/login", url.Values{"password": {"pw"}, "next": {"/"}})
	if err != nil {
		t.Fatal(err)
	}
	login.Body.Close()
	var cookie *http.Cookie
	for _, c := range login.Cookies() {
		if c.Name == "pmpwrk_session" {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no session")
	}
	resp := openStream(t, context.Background(), f.srv.URL, cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	ch := lines(t, resp)
	out, _ := http.NewRequest("POST", f.srv.URL+"/logout", nil)
	out.AddCookie(cookie)
	out.Header.Set("Origin", f.srv.URL)
	if r, err := noFollow.Do(out); err == nil {
		r.Body.Close()
	}
	ended(t, ch, "the stream outlives its session")
	f.noStreams()
}

func TestTheStreamEndsWithTheRequest(t *testing.T) {
	f := newFixture(t, busy(t))
	for range 5 {
		ctx, cancel := context.WithCancel(context.Background())
		resp := openStream(t, ctx, f.srv.URL, nil)
		await(t, lines(t, resp), "event: progress")
		cancel()
	}
	f.noStreams()
}

// A stream never becomes idle, so http.Server.Shutdown alone would wait
// for it: it ends with the server's base context too.
func TestTheStreamEndsWithTheServer(t *testing.T) {
	f := newFixture(t, busy(t))
	base, stop := context.WithCancel(context.Background())
	srv := httptest.NewUnstartedServer(f.h)
	srv.Config.BaseContext = func(net.Listener) context.Context { return base }
	srv.Start()
	t.Cleanup(srv.Close)
	ch := lines(t, openStream(t, context.Background(), srv.URL, nil))
	await(t, ch, "event: progress")
	stop()
	ended(t, ch, "the stream outlives the server")
	f.noStreams()
}

func TestTheStreamSendsTheStripWhileAJobRuns(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := lines(t, openStream(t, ctx, f.srv.URL, nil))
	await(t, ch, "event: strip")
	await(t, ch, `"lanes":[{"busy":true`)
}

// docs/pumpwerk-header-design.md §4: when ready, every bar lies flat. The
// last strip of a run must say so, or the page keeps the bars of its last
// running second.
func TestTheStreamSendsARestingStripWhenTheJobEnds(t *testing.T) {
	f := newFixture(t, busy(t))
	f.running(3)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := lines(t, openStream(t, ctx, f.srv.URL, nil))
	await(t, ch, `"lanes":[{"busy":true`)
	for _, id := range []string{idSpring, idHero} {
		if err := f.d.Cancel(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.d.Cancel(idTears); err != nil {
		t.Fatal(err)
	}
	f.news.ReleasePosts()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case l, ok := <-ch:
			if !ok {
				t.Fatal("the stream ended")
			}
			if !strings.Contains(l, "The queue is empty.") {
				continue
			}
			for _, want := range []string{`"busy":false`, `"conn":"0 of 1 connections active"`, `"rate":"0.0 MB/s"`} {
				if !strings.Contains(l, want) {
					t.Errorf("the resting strip lacks %s: %s", want, l)
				}
			}
			if strings.Contains(l, `"busy":true`) {
				t.Errorf("a busy lane in the resting strip: %s", l)
			}
			return
		case <-deadline:
			t.Fatal("no strip after the job ended")
		}
	}
}

// One strip at the start, for a page older than its stream, and then none
// while nothing runs.
func TestTheStreamSendsNoStripWhenReady(t *testing.T) {
	f := newFixture(t, scene{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := lines(t, openStream(t, ctx, f.srv.URL, nil))
	deadline := time.After(3500 * time.Millisecond)
	strips := 0
	for {
		select {
		case l := <-ch:
			if strings.Contains(l, "event: strip") {
				if strips++; strips > 1 {
					t.Fatal("strip events while nothing runs")
				}
			}
		case <-deadline:
			if strips != 1 {
				t.Errorf("%d strip events, want the one at the start", strips)
			}
			return
		}
	}
}

func TestPauseIsAChange(t *testing.T) {
	f := newFixture(t, scene{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := lines(t, openStream(t, ctx, f.srv.URL, nil))
	await(t, ch, ": ready")
	f.d.Pause()
	await(t, ch, "event: changed")
}

func TestASampleGoesOutOncePerNewValue(t *testing.T) {
	var last int64
	if !newSample(&last, 1) || newSample(&last, 1) || !newSample(&last, 2) {
		t.Error("a sample must go out exactly once per new value")
	}
}
