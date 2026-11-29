// Package browsertest drives a headless Chromium over the DevTools
// protocol: the foreign reference for what only a browser decides —
// forms, cookie rules, EventSource, scripts (docs/web-design.md §6.3).
// It needs nothing beyond x/net/websocket. Every test that starts a
// browser skips cleanly under -short or without one.
package browsertest

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

// Browser is one headless Chromium with one page.
type Browser struct {
	T  *testing.T // exported so a helper can call b.T.Helper()
	ws *websocket.Conn

	mu   sync.Mutex
	next int
	wait map[int]chan reply
}

type cdpError struct {
	Message string `json:"message"`
}

type reply struct {
	result json.RawMessage
	err    *cdpError
}

type message struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *cdpError       `json:"error"`
}

// Binary looks where a Chromium usually is: US3_BROWSER first, then
// the usual installations, then Playwright's cache.
func Binary() string {
	if p := os.Getenv("US3_BROWSER"); p != "" {
		return p
	}
	candidates := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
		"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "brave-browser"} {
		if p, err := exec.LookPath(name); err == nil {
			candidates = append(candidates, p)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, pattern := range []string{
			"Library/Caches/ms-playwright/chromium-*/chrome-mac*/Chromium.app/Contents/MacOS/Chromium",
			"Library/Caches/ms-playwright/chromium-*/chrome-mac*/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing",
			".cache/ms-playwright/chromium-*/chrome-linux*/chrome",
		} {
			m, _ := filepath.Glob(filepath.Join(home, pattern))
			sort.Sort(sort.Reverse(sort.StringSlice(m))) // the newest build first
			candidates = append(candidates, m...)
		}
	}
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c
		}
	}
	return ""
}

// Start launches the browser, skipping the test under -short or when none is found.
func Start(t *testing.T) *Browser {
	t.Helper()
	if testing.Short() {
		t.Skip("starts a browser")
	}
	bin := Binary()
	if bin == "" {
		t.Skip("no Chromium-based browser found; set US3_BROWSER")
	}
	// Not t.TempDir: Chrome's helper processes write into the profile
	// until they exit, and a removal that races them fails with
	// ENOTEMPTY; the cleanup below waits for them first.
	profile, err := os.MkdirTemp("", "us3-browser-")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "--headless=new", "--remote-debugging-port=0",
		"--user-data-dir="+profile, "--no-first-run", "--no-default-browser-check",
		"--disable-extensions", "--disable-crash-reporter",
		// Chromium refuses a DevTools connection whose Origin header it does
		// not recognise, to block a page from driving its own browser; this
		// process is the only client here, so every origin is allowed.
		"--remote-allow-origins=*", "about:blank")
	if err := cmd.Start(); err != nil {
		t.Skipf("the browser does not start: %v", err)
	}
	var b *Browser
	t.Cleanup(func() {
		if b != nil {
			closed := make(chan struct{})
			go func() { b.Try("Browser.close", nil, nil); close(closed) }()
			select {
			case <-closed:
			case <-time.After(3 * time.Second):
			}
			b.ws.Close()
		}
		exited := make(chan struct{})
		go func() { cmd.Wait(); close(exited) }()
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			<-exited
		}
		var err error
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if err = os.RemoveAll(profile); err == nil {
				return
			}
		}
		t.Logf("the browser profile stays behind: %v", err)
	})

	ws := dialPage(t, devToolsPort(t, profile))
	b = &Browser{T: t, ws: ws, wait: map[int]chan reply{}}
	go b.read()
	// Registered last, run first: while the page is still there.
	t.Cleanup(func() {
		if t.Failed() {
			b.Screenshot()
		}
	})
	b.Call("Page.enable", nil, nil)
	b.Call("Runtime.enable", nil, nil)
	return b
}

// devToolsPort reads the port the browser chose: with port 0 it writes it
// into the profile, which spares guessing between [::1] and 127.0.0.1.
func devToolsPort(t *testing.T, profile string) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
		if port, _, ok := strings.Cut(string(data), "\n"); err == nil && ok && port != "" {
			return port
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the browser never wrote DevToolsActivePort")
	return ""
}

// dialPage polls /json/list: right after DevToolsActivePort appears, the
// browser has sometimes not yet listed its initial about:blank page target,
// so a single read here was flaky.
func dialPage(t *testing.T, port string) *websocket.Conn {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if ws := pageTarget(t, port); ws != nil {
			return ws
		}
		if time.Now().After(deadline) {
			t.Fatal("the browser never opened a page")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// pageTarget returns a connection to the first page target /json/list
// lists, or nil if there is none yet.
func pageTarget(t *testing.T, port string) *websocket.Conn {
	t.Helper()
	resp, err := http.Get("http://127.0.0.1:" + port + "/json/list")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var targets []struct {
		Type string `json:"type"`
		WS   string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		t.Fatal(err)
	}
	for _, tg := range targets {
		if tg.Type == "page" {
			ws, err := websocket.Dial(tg.WS, "", "http://127.0.0.1/")
			if err != nil {
				t.Fatal(err)
			}
			return ws
		}
	}
	return nil
}

// read hands every answer to its waiting call; events are dropped.
func (b *Browser) read() {
	for {
		var m message
		if err := websocket.JSON.Receive(b.ws, &m); err != nil {
			return
		}
		if m.ID == 0 {
			continue
		}
		b.mu.Lock()
		ch := b.wait[m.ID]
		delete(b.wait, m.ID)
		b.mu.Unlock()
		if ch != nil {
			ch <- reply{m.Result, m.Error}
		}
	}
}

func (b *Browser) Try(method string, params, out any) error {
	if params == nil {
		params = struct{}{}
	}
	b.mu.Lock()
	b.next++
	id := b.next
	ch := make(chan reply, 1)
	b.wait[id] = ch
	b.mu.Unlock()
	if err := websocket.JSON.Send(b.ws, map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return err
	}
	select {
	case r := <-ch:
		if r.err != nil {
			return errors.New(r.err.Message)
		}
		if out != nil {
			return json.Unmarshal(r.result, out)
		}
		return nil
	case <-time.After(30 * time.Second):
		return errors.New("no answer within 30 s")
	}
}

func (b *Browser) Call(method string, params, out any) {
	b.T.Helper()
	if err := b.Try(method, params, out); err != nil {
		b.T.Fatalf("%s: %v", method, err)
	}
}

// Eval runs expression in the page, awaiting a promise, as a user gesture
// — a script's .click() does not count as the viewer's own otherwise.
func (b *Browser) Eval(expression string, out any) {
	b.T.Helper()
	var res struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	b.Call("Runtime.evaluate", map[string]any{
		"expression": expression, "awaitPromise": true, "returnByValue": true, "userGesture": true,
	}, &res)
	if res.Exception != nil {
		desc := res.Exception.Text
		if res.Exception.Exception != nil {
			desc = res.Exception.Exception.Description
		}
		b.T.Fatalf("in the page: %s\n%s", desc, expression)
	}
	if out != nil && len(res.Result.Value) > 0 {
		if err := json.Unmarshal(res.Result.Value, out); err != nil {
			b.T.Fatalf("result of %s: %v", expression, err)
		}
	}
}

func (b *Browser) Text(expression string) string {
	b.T.Helper()
	var s string
	b.Eval(expression, &s)
	return s
}

func (b *Browser) Truth(expression string) bool {
	b.T.Helper()
	var v bool
	b.Eval("!!("+expression+")", &v)
	return v
}

// WaitFor polls instead of sleeping a fixed time.
func (b *Browser) WaitFor(expression string) {
	b.T.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !b.Truth(expression) {
		if time.Now().After(deadline) {
			b.T.Fatalf("timed out waiting for %s", expression)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Navigates runs act, which leads to a new document, and waits until it
// has loaded: the marker lives on the old window and is gone on the new.
func (b *Browser) Navigates(act func()) {
	b.T.Helper()
	b.Eval(`window.__browsertestOld = true`, nil)
	act()
	b.WaitFor(`!window.__browsertestOld && document.readyState === "complete"`)
}

func (b *Browser) Open(url string) {
	b.T.Helper()
	b.Navigates(func() { b.Call("Page.navigate", map[string]any{"url": url}, nil) })
}

func (b *Browser) Click(selector string) {
	b.T.Helper()
	if !b.Truth(fmt.Sprintf(`(() => { const e = document.querySelector(%q); if (!e) return false; e.click(); return true })()`, selector)) {
		b.T.Fatalf("nothing to click at %s", selector)
	}
}

// Fill sets a field as typing would, input event included.
func (b *Browser) Fill(selector, value string) {
	b.T.Helper()
	js := fmt.Sprintf(`(() => { const e = document.querySelector(%q); if (!e) return false;
		e.value = %q; e.dispatchEvent(new Event("input", {bubbles: true})); return true })()`, selector, value)
	if !b.Truth(js) {
		b.T.Fatalf("no field at %s", selector)
	}
}

// Language makes the browser send Accept-Language: tag.
func (b *Browser) Language(tag string) {
	b.T.Helper()
	var v struct {
		UserAgent string `json:"userAgent"`
	}
	b.Call("Browser.getVersion", nil, &v)
	b.Call("Emulation.setUserAgentOverride", map[string]any{"userAgent": v.UserAgent, "acceptLanguage": tag}, nil)
}

// Platform makes the page see another system: navigator.platform and
// navigator.userAgentData.platform, both of which isMac reads.
func (b *Browser) Platform(navigatorPlatform, uaPlatform string) {
	b.T.Helper()
	var v struct {
		UserAgent string `json:"userAgent"`
	}
	b.Call("Browser.getVersion", nil, &v)
	b.Call("Emulation.setUserAgentOverride", map[string]any{
		"userAgent": v.UserAgent, "platform": navigatorPlatform,
		"userAgentMetadata": map[string]any{"platform": uaPlatform, "platformVersion": "", "architecture": "", "model": "", "mobile": false},
	}, nil)
}

// BeforeEachPage runs js in every document before its own scripts.
func (b *Browser) BeforeEachPage(js string) {
	b.T.Helper()
	b.Call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": js}, nil)
}

// Screenshot goes to the system's temp directory, not t.TempDir(): that one
// is gone by the time anyone reads the failure.
func (b *Browser) Screenshot() {
	var res struct {
		Data string `json:"data"`
	}
	if err := b.Try("Page.captureScreenshot", map[string]any{"format": "png"}, &res); err != nil {
		return
	}
	data, err := base64.StdEncoding.DecodeString(res.Data)
	if err != nil {
		return
	}
	p := filepath.Join(os.TempDir(), "us3-"+strings.ReplaceAll(b.T.Name(), "/", "_")+".png")
	if os.WriteFile(p, data, 0o600) == nil {
		b.T.Logf("screenshot: %s", p)
	}
}
