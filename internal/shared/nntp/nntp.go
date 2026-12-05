package nntp

import (
	"bufio"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// Conn is a minimal NNTP client — just as much as the spike needs.
type Conn struct {
	c              net.Conn
	r              *bufio.Reader
	w              *bufio.Writer
	Log            func(dir, line string)
	Caps           []string
	PostingAllowed bool
}

// Error is a response the server rejected. The code carries the meaning;
// formatting it into a string would throw that away.
type Error struct {
	Op   string // "POST", "STAT", "ARTICLE"
	Code int
	Line string
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %d %s", e.Op, e.Code, e.Line) }

// ProtocolError is a reply that doesn't parse. Unlike *Error it is no
// answer: the connection is out of step with the server and must not be
// reused.
type ProtocolError struct{ Msg string }

func (e *ProtocolError) Error() string { return e.Msg }

// IsDuplicate reports whether the server rejected an article because it
// already has it. When resuming after a crash that counts as success: the
// article is where it belongs. Servers report it inconsistently — 441 with
// a hint in the text line, or 435 from the IHAVE family.
//
// 437 explicitly does **not** belong here. RFC 3977 §6.3.2 separates the
// two: 435 "article not wanted" usually means the server already has the
// article; 437 "transfer rejected; do not retry" means it won't take it —
// too old, bad headers, a filter. Afterwards the article is NOT on the
// server. Treating it as success here would let the caller record the
// article as posted, and the upload would end up incomplete without anyone
// noticing.
func IsDuplicate(err error) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	switch e.Code {
	case 435:
		return true
	case 441:
		l := strings.ToLower(e.Line)
		return strings.Contains(l, "not unique") ||
			strings.Contains(l, "duplicate") ||
			strings.Contains(l, "already have")
	}
	return false
}

// ModeReader switches from transit to reader mode. Many servers only allow
// posting afterwards, and report "no posting" before it.
func (c *Conn) ModeReader() (int, string, error) {
	code, line, err := c.Cmd("MODE READER")
	if err == nil && code == 200 {
		c.PostingAllowed = true
	}
	return code, line, err
}

// ErrNoHost: no news server is configured. Its text is translated when
// shown, not when the package loads.
var ErrNoHost error = noHost{}

type noHost struct{}

func (noHost) Error() string { return i18n.T("no news server is set") }

func Dial(host string, port int, useTLS bool, timeout time.Duration, log func(string, string)) (*Conn, error) {
	return DialSNI(host, "", port, useTLS, timeout, log)
}

// DialSNI allows dialing an IP while still checking the right certificate
// name — needed to test individual servers behind a round-robin name
// without falling back to unencrypted.
func DialSNI(host, sni string, port int, useTLS bool, timeout time.Duration, log func(string, string)) (*Conn, error) {
	if host == "" {
		return nil, ErrNoHost
	}
	if log == nil {
		log = func(string, string) {}
	}
	if sni == "" {
		sni = host
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	var raw net.Conn
	var err error
	d := &net.Dialer{Timeout: timeout}
	if useTLS {
		raw, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{ServerName: sni})
	} else {
		raw, err = d.Dial("tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	raw.SetDeadline(time.Now().Add(timeout))
	return newConn(raw, log)
}

// newConn takes over an existing connection and reads the greeting. Dial
// uses it; the test drives it over net.Pipe so response handling is
// checkable without a network.
func newConn(raw net.Conn, log func(string, string)) (*Conn, error) {
	if log == nil {
		log = func(string, string) {}
	}
	c := &Conn{c: raw, r: bufio.NewReaderSize(raw, 64<<10), w: bufio.NewWriter(raw), Log: log}

	code, line, err := c.readStatus()
	if err != nil {
		return nil, err
	}
	if code != 200 && code != 201 {
		return nil, &Error{Op: "GREETING", Code: code, Line: line}
	}
	c.PostingAllowed = code == 200
	if code == 201 {
		c.Log("!", i18n.T("greeting 201 — posting not (yet) allowed on this connection"))
	}
	return c, nil
}

func (c *Conn) Close() error { return c.c.Close() }

func (c *Conn) deadline(d time.Duration) { c.c.SetDeadline(time.Now().Add(d)) }

func (c *Conn) readStatus() (int, string, error) {
	line, err := c.r.ReadString('\n')
	if err != nil {
		return 0, "", err
	}
	line = strings.TrimRight(line, "\r\n")
	c.Log("<", line)
	if len(line) < 3 {
		return 0, line, &ProtocolError{i18n.Tf("response too short: %q", line)}
	}
	code, err := strconv.Atoi(line[:3])
	if err != nil {
		return 0, line, &ProtocolError{i18n.Tf("not a status code: %q", line)}
	}
	return code, strings.TrimSpace(line[3:]), nil
}

// Cmd sends a command and reads the status line. Passwords are masked in the
// log so they don't end up in a transcript.
func (c *Conn) Cmd(format string, args ...any) (int, string, error) {
	line := fmt.Sprintf(format, args...)
	shown := line
	if strings.HasPrefix(strings.ToUpper(line), "AUTHINFO PASS") {
		shown = "AUTHINFO PASS ***"
	}
	c.Log(">", shown)
	if _, err := c.w.WriteString(line + "\r\n"); err != nil {
		return 0, "", err
	}
	if err := c.w.Flush(); err != nil {
		return 0, "", err
	}
	return c.readStatus()
}

// readBlock reads a multi-line block up to the lone dot and undoes
// dot-stuffing.
func (c *Conn) readBlock() ([]string, error) {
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

func (c *Conn) Auth(user, pass string) error {
	code, line, err := c.Cmd("AUTHINFO USER %s", user)
	if err != nil {
		return err
	}
	if code == 281 {
		return nil // some servers need no password
	}
	if code != 381 {
		return &Error{Op: "AUTHINFO USER", Code: code, Line: line}
	}
	code, line, err = c.Cmd("AUTHINFO PASS %s", pass)
	if err != nil {
		return err
	}
	if code != 281 {
		return &Error{Op: "AUTHINFO PASS", Code: code, Line: line}
	}
	return nil
}

func (c *Conn) Capabilities() ([]string, error) {
	code, _, err := c.Cmd("CAPABILITIES")
	if err != nil || code != 101 {
		return nil, err
	}
	caps, err := c.readBlock()
	c.Caps = caps
	return caps, err
}

// Post sends a finished article. It returns the message ID the server names
// in the 240 response, which can differ from the one that was sent — that
// difference is exactly what this spike is about.
func (c *Conn) Post(article string) (serverID string, err error) {
	c.deadline(2 * time.Minute)
	code, line, err := c.Cmd("POST")
	if err != nil {
		return "", err
	}
	if code != 340 {
		return "", &Error{Op: "POST", Code: code, Line: line}
	}

	for _, l := range strings.Split(article, "\r\n") {
		if strings.HasPrefix(l, ".") {
			l = "." + l // Dot-Stuffing
		}
		if _, err := c.w.WriteString(l + "\r\n"); err != nil {
			return "", err
		}
	}
	c.Log(">", i18n.Tf("[article, %d bytes]", len(article)))
	if _, err := c.w.WriteString(".\r\n"); err != nil {
		return "", err
	}
	if err := c.w.Flush(); err != nil {
		return "", err
	}

	code, line, err = c.readStatus()
	if err != nil {
		return "", err
	}
	if code != 240 {
		return "", &Error{Op: "POST", Code: code, Line: line}
	}
	// Many servers append the assigned message ID to the 240 response.
	if i := strings.Index(line, "<"); i >= 0 {
		if j := strings.Index(line[i:], ">"); j > 0 {
			serverID = line[i : i+j+1]
		}
	}
	return serverID, nil
}

func (c *Conn) Stat(msgID string) (bool, string, error) {
	c.deadline(60 * time.Second)
	code, line, err := c.Cmd("STAT %s", msgID)
	if err != nil {
		return false, line, err
	}
	switch code {
	case 223:
		return true, line, nil
	case 430:
		return false, line, nil
	default:
		return false, line, &Error{Op: "STAT", Code: code, Line: line}
	}
}

// Head asks for the header block only. Unlike STAT it is answered from the
// article store rather than the index (Spec §7.7).
func (c *Conn) Head(msgID string) (bool, string, error) {
	c.deadline(60 * time.Second)
	code, line, err := c.Cmd("HEAD %s", msgID)
	if err != nil {
		return false, line, err
	}
	switch code {
	case 221:
		if _, err := c.readBlock(); err != nil {
			return false, line, err
		}
		return true, line, nil
	case 430:
		return false, line, nil
	default:
		return false, line, &Error{Op: "HEAD", Code: code, Line: line}
	}
}

// Article fetches the article and returns header and body separately.
func (c *Conn) Article(msgID string) (header, body []string, err error) {
	c.deadline(2 * time.Minute)
	code, line, err := c.Cmd("ARTICLE %s", msgID)
	if err != nil {
		return nil, nil, err
	}
	if code != 220 {
		// The code carries the meaning: 430 is a missing article, anything
		// else is a fault. Spec §8.1 separates the two.
		return nil, nil, &Error{Op: "ARTICLE", Code: code, Line: line}
	}
	lines, err := c.readBlock()
	if err != nil {
		return nil, nil, err
	}
	for i, l := range lines {
		if l == "" {
			return lines[:i], lines[i+1:], nil
		}
	}
	return lines, nil, nil
}

var _ = io.Discard
