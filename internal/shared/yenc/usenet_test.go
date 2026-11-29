package yenc

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/base32"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Without a local yEnc tool, the only real counter-check is the path
// through the real infrastructure: post an article, fetch it back through
// the read server, decode it, and compare with the original.
//
// That catches exactly the risks a pure in-memory roundtrip can't see:
// dot-stuffing, rewritten line endings, stripped whitespace, length
// limits.
//
// Runs only with US3_TEST_ACCESS (user:password), US3_TEST_POST_HOST and
// US3_TEST_READ_HOST in the environment.
func TestUsenetRoundtrip(t *testing.T) {
	user, pass := splitAccess(os.Getenv("US3_TEST_ACCESS"))
	postHost, readHost := os.Getenv("US3_TEST_POST_HOST"), os.Getenv("US3_TEST_READ_HOST")
	if user == "" || postHost == "" || readHost == "" {
		t.Skip("US3_TEST_ACCESS, US3_TEST_POST_HOST or US3_TEST_READ_HOST not set — skipping the Usenet counter-check")
	}
	if testing.Short() {
		t.Skip("short run")
	}

	// Deliberately hostile payload: every byte at every line position,
	// plus clusters of the critical values.
	var payload []byte
	for v := 0; v < 256; v++ {
		for pad := 0; pad < 3; pad++ {
			payload = append(payload, bytes.Repeat([]byte{0xD6}, pad)...) // 0xD6+42 = NUL
			payload = append(payload, byte(v))
		}
	}
	payload = append(payload, deterministic(20_000, 77)...)

	body, err := EncodeToBytes(payload, Part{
		Name: randomName(t), Number: 1, Total: 1,
		TotalSize: int64(len(payload)), Begin: 1, End: int64(len(payload)),
	})
	if err != nil {
		t.Fatal(err)
	}
	msgID := randomMessageID(t)
	t.Logf("payload %d bytes -> article %d bytes (+%.1f %%), %s",
		len(payload), len(body),
		100*float64(len(body)-len(payload))/float64(len(payload)), msgID)

	article := fmt.Sprintf("From: us3 probe <probe@example.invalid>\r\n"+
		"Newsgroups: alt.test\r\nSubject: %s\r\nMessage-ID: %s\r\n"+
		"Date: %s\r\n\r\n%s",
		randomName(t), msgID, time.Now().UTC().Format(time.RFC1123Z), body)

	// Post to the write server.
	pc := dial(t, postHost, user, pass)
	defer pc.Close()
	if code, line := pc.cmd("POST"); code != 340 {
		t.Fatalf("POST: %d %s", code, line)
	}
	for _, l := range strings.Split(article, "\r\n") {
		if strings.HasPrefix(l, ".") {
			l = "." + l // transport dot-stuffing
		}
		fmt.Fprintf(pc.w, "%s\r\n", l)
	}
	fmt.Fprint(pc.w, ".\r\n")
	pc.w.Flush()
	if code, line := pc.status(); code != 240 {
		t.Fatalf("posting rejected: %d %s", code, line)
	}
	t.Logf("posted")

	// Fetch it back through the read server.
	rc := dial(t, readHost, user, pass)
	defer rc.Close()

	var got []byte
	for i := 0; i < 8; i++ {
		time.Sleep(3 * time.Second)
		code, line := rc.cmd("ARTICLE %s", msgID)
		if code == 430 {
			continue
		}
		if code != 220 {
			t.Fatalf("ARTICLE: %d %s", code, line)
		}
		lines, err := rc.readBlock()
		if err != nil {
			t.Fatal(err)
		}
		// Split header from body.
		for j, l := range lines {
			if l == "" {
				got = []byte(strings.Join(lines[j+1:], "\r\n"))
				break
			}
		}
		break
	}
	if got == nil {
		t.Fatal("article was not retrievable")
	}
	t.Logf("fetched back: %d bytes", len(got))

	decoded, p, err := Decode(got)
	if err != nil {
		t.Fatalf("decoding after transport: %v", err)
	}
	if !bytes.Equal(decoded, payload) {
		t.Fatalf("payload differs: %d bytes instead of %d", len(decoded), len(payload))
	}
	t.Logf("decoded and bit-identical (%d bytes, part=%d, size=%d) — "+
		"the transport changed nothing", len(decoded), p.Number, p.TotalSize)
}

// --- minimal NNTP client, deliberately only for this test ---

type conn struct {
	c net.Conn
	r *bufio.Reader
	w *bufio.Writer
	t *testing.T
}

func dial(t *testing.T, host, user, pass string) *conn {
	t.Helper()
	raw, err := tls.DialWithDialer(&net.Dialer{Timeout: 30 * time.Second},
		"tcp", net.JoinHostPort(host, "563"), &tls.Config{ServerName: host})
	if err != nil {
		t.Fatalf("connecting to %s: %v", host, err)
	}
	raw.SetDeadline(time.Now().Add(5 * time.Minute))
	c := &conn{c: raw, r: bufio.NewReaderSize(raw, 1<<20), w: bufio.NewWriter(raw), t: t}
	if code, line := c.status(); code != 200 && code != 201 {
		t.Fatalf("greeting from %s: %d %s", host, code, line)
	}
	if code, line := c.cmd("AUTHINFO USER %s", user); code != 381 && code != 281 {
		t.Fatalf("AUTHINFO USER: %d %s", code, line)
	}
	if code, line := c.cmd("AUTHINFO PASS %s", pass); code != 281 {
		t.Fatalf("login failed: %d %s", code, line)
	}
	c.cmd("MODE READER")
	c.cmd("GROUP alt.test")
	return c
}

func (c *conn) Close() { c.c.Close() }

func (c *conn) status() (int, string) {
	line, err := c.r.ReadString('\n')
	if err != nil {
		c.t.Fatalf("reading response: %v", err)
	}
	line = strings.TrimRight(line, "\r\n")
	if len(line) < 3 {
		c.t.Fatalf("response too short: %q", line)
	}
	code, err := strconv.Atoi(line[:3])
	if err != nil {
		c.t.Fatalf("not a status code: %q", line)
	}
	return code, strings.TrimSpace(line[3:])
}

func (c *conn) cmd(format string, args ...any) (int, string) {
	fmt.Fprintf(c.w, format+"\r\n", args...)
	c.w.Flush()
	return c.status()
}

func (c *conn) readBlock() ([]string, error) {
	var out []string
	for {
		line, err := c.r.ReadString('\n')
		if err != nil {
			return out, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "." {
			return out, nil
		}
		out = append(out, strings.TrimPrefix(line, "."))
	}
}

func splitAccess(s string) (user, pass string) {
	if s == "" {
		return "", ""
	}
	user, pass, _ = strings.Cut(s, ":")
	return user, pass
}

func randomName(t *testing.T) string {
	t.Helper()
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}

func randomMessageID(t *testing.T) string {
	return fmt.Sprintf("<%s@%s.net>", randomName(t)+randomName(t), randomName(t))
}
