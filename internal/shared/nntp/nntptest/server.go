// Package nntptest serves a real NNTP server over a real socket, with a
// controllable inventory of articles.
//
// It exists because health.Check and everything above it speak to a
// *nntp.Conn — a concrete type, not an interface. A stand-in on the Go
// level would therefore have to replace the connection itself, which is
// exactly the layer whose behaviour is under test. So the stand-in sits one
// layer lower, at the protocol: the code under test dials, talks, and reads
// status codes just as it would against a real provider.
//
// Only what a check, a fetch and an upload need is implemented — greeting,
// MODE READER, AUTHINFO, STAT, ARTICLE, POST, QUIT. Everything else is
// answered with 500, so a caller that starts relying on another command
// finds out here rather than in production.
package nntptest

import (
	"bufio"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/us3tech/us3/internal/shared/nntp"
)

// Server answers STAT, HEAD and ARTICLE from the articles it holds.
type Server struct {
	ln   net.Listener
	host string
	port int

	mu        sync.Mutex
	have      map[string]string // message ID → article, empty for STAT-only
	ghosts    map[string]bool   // STAT says 223, everything else 430
	stats     []string          // every STAT asked, in order
	heads     []string          // every HEAD asked, in order
	arts      []string          // every ARTICLE asked, in order
	failAll   bool
	authCode  int
	authLine  string
	greetCode int
	greetLine string
	posted    int
	holdAfter int
	hold      *sync.Cond // on mu; signalled when the hold changes
}

// Start listens on a loopback port of the operating system's choosing. The
// caller closes it.
func Start(ids ...string) (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	host, portText, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		ln.Close()
		return nil, err
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		ln.Close()
		return nil, err
	}
	s := &Server{ln: ln, host: host, port: port, have: map[string]string{}, ghosts: map[string]bool{}}
	s.hold = sync.NewCond(&s.mu)
	s.Add(ids...)
	go s.accept()
	return s, nil
}

// Close releases held posts too, so no connection is left waiting.
func (s *Server) Close() error {
	s.ReleasePosts()
	return s.ln.Close()
}

// HoldPostsAfter makes every POST after the nth wait before its answer,
// as a slow server would; the article is stored already. A test uses it
// to keep an upload running at a known article. 0 holds nothing.
func (s *Server) HoldPostsAfter(n int) {
	s.mu.Lock()
	s.holdAfter = n
	s.mu.Unlock()
	s.hold.Broadcast()
}

func (s *Server) ReleasePosts() { s.HoldPostsAfter(0) }

// Posted counts the articles received, held ones included.
func (s *Server) Posted() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.posted
}

// Dial fits health.Options.Dial; readFrom in the daemon tests adapts it to
// daemon.Reader.
func (s *Server) Dial() (*nntp.Conn, error) {
	return nntp.Dial(s.host, s.port, false, 5*time.Second, nil)
}

// Add records message IDs that exist but carry no body — enough for STAT
// and HEAD, not for ARTICLE. This is the case in which HEAD lies too.
func (s *Server) Add(ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if _, ok := s.have[id]; !ok {
			s.have[id] = ""
		}
	}
}

// Ghost records IDs for which STAT answers 223 while HEAD and ARTICLE answer
// 430 — an article whose body is gone but whose index entry remains.
// A ghost is not held, so Has stays false.
func (s *Server) Ghost(ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		s.ghosts[id] = true
	}
}

// Put stores a complete article — header lines, a blank line, then the
// body, exactly as a server hands it out. The caller builds it; this only
// hands it back.
func (s *Server) Put(id, article string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.have[id] = article
}

// Has reports whether the server holds an article under that ID — the way
// to check that something was posted.
func (s *Server) Has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.have[id]
	return ok
}

// Article returns what the server holds under id, as Put stored it; empty
// for an ID Add recorded without a body.
func (s *Server) Article(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.have[id]
	return a, ok
}

// Remove forgets the IDs entirely, ghosts included.
func (s *Server) Remove(ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		delete(s.have, id)
		delete(s.ghosts, id)
	}
}

// RejectAuth answers AUTHINFO PASS with code — 481 for a wrong password,
// 482 for a rejected sequence. 0 accepts again.
func (s *Server) RejectAuth(code int, line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.authCode, s.authLine = code, line
}

// Greet replaces the greeting. A code from 400 on closes the connection
// after it, as a server does that refuses another connection.
func (s *Server) Greet(code int, line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.greetCode, s.greetLine = code, line
}

// HostPort is where the server listens, for code that dials by itself.
func (s *Server) HostPort() (string, int) { return s.host, s.port }

// FailAll makes every STAT answer 503. A check has to report that as an
// error rather than as a loss — a server that is unwell knows nothing about
// the articles either way.
func (s *Server) FailAll(fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failAll = fail
}

// Stats returns every message ID asked about so far. Useful for proving
// that a check looked at the parts it was supposed to.
func (s *Server) Stats() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.stats...)
}

// Heads returns every message ID a HEAD was sent for, in order.
func (s *Server) Heads() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.heads...)
}

// Fetched returns every message ID whose article was asked for, present or
// not. STAT and ARTICLE are counted apart because a reader uses ARTICLE and
// a check uses STAT.
func (s *Server) Fetched() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.arts...)
}

func (s *Server) accept() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return // the listener is closed; that is the way out
		}
		go s.serve(c)
	}
}

func (s *Server) serve(c net.Conn) {
	defer c.Close()
	s.mu.Lock()
	code, text := s.greetCode, s.greetLine
	s.mu.Unlock()
	if code == 0 {
		code, text = 200, "nntptest ready"
	}
	fmt.Fprintf(c, "%d %s\r\n", code, text)
	if code >= 400 {
		return
	}

	br := bufio.NewReader(c)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimRight(line, "\r\n")
		verb, rest, _ := strings.Cut(cmd, " ")

		switch strings.ToUpper(verb) {
		case "QUIT":
			fmt.Fprint(c, "205 bye\r\n")
			return
		case "MODE":
			fmt.Fprint(c, "200 reading allowed\r\n")
		case "AUTHINFO":
			// USER is acknowledged with 381 ("send the password"), PASS
			// completes it. Anything else would make Conn.Auth fail.
			if strings.HasPrefix(strings.ToUpper(rest), "USER") {
				fmt.Fprint(c, "381 password required\r\n")
			} else {
				s.mu.Lock()
				code, text := s.authCode, s.authLine
				s.mu.Unlock()
				if code != 0 {
					fmt.Fprintf(c, "%d %s\r\n", code, text)
				} else {
					fmt.Fprint(c, "281 authenticated\r\n")
				}
			}
		case "STAT":
			fmt.Fprint(c, s.statusFor(rest))
		case "HEAD":
			s.writeHead(c, rest)
		case "ARTICLE":
			s.writeArticle(c, rest)
		case "POST":
			fmt.Fprint(c, "340 send article\r\n")
			article, err := readArticle(br)
			if err != nil {
				return
			}
			id := messageID(article)
			s.mu.Lock()
			s.have[id] = article
			s.posted++
			for n := s.posted; s.holdAfter > 0 && n > s.holdAfter; {
				s.hold.Wait()
			}
			s.mu.Unlock()
			fmt.Fprintf(c, "240 %s article received\r\n", id)
		default:
			fmt.Fprintf(c, "500 unknown command %q\r\n", verb)
		}
	}
}

func (s *Server) statusFor(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats = append(s.stats, id)
	if s.failAll {
		return "503 internal fault\r\n"
	}
	_, held := s.have[id]
	if held || s.ghosts[id] {
		return fmt.Sprintf("223 0 %s article exists\r\n", id)
	}
	return fmt.Sprintf("430 no such article %s\r\n", id)
}

// writeHead answers 221 with the header block of a stored article, or an
// empty block for an ID added without one.
func (s *Server) writeHead(c net.Conn, id string) {
	s.mu.Lock()
	s.heads = append(s.heads, id)
	article, ok := s.have[id]
	fail := s.failAll
	s.mu.Unlock()

	switch {
	case fail:
		fmt.Fprint(c, "503 internal fault\r\n")
		return
	case !ok:
		fmt.Fprintf(c, "430 no such article %s\r\n", id)
		return
	}
	head, _, _ := strings.Cut(strings.ReplaceAll(article, "\r\n", "\n"), "\n\n")
	fmt.Fprintf(c, "221 0 %s\r\n", id)
	if article != "" {
		for _, line := range strings.Split(head, "\n") {
			if strings.HasPrefix(line, ".") {
				line = "." + line
			}
			fmt.Fprintf(c, "%s\r\n", line)
		}
	}
	fmt.Fprint(c, ".\r\n")
}

// writeArticle sends a multi-line block, dot-stuffed and dot-terminated as
// the protocol requires — a body line starting with "." would otherwise end
// the block early.
func (s *Server) writeArticle(c net.Conn, id string) {
	s.mu.Lock()
	s.arts = append(s.arts, id)
	article, ok := s.have[id]
	fail := s.failAll
	s.mu.Unlock()

	switch {
	case fail:
		fmt.Fprint(c, "503 internal fault\r\n")
		return
	case !ok || article == "":
		fmt.Fprintf(c, "430 no such article %s\r\n", id)
		return
	}

	fmt.Fprintf(c, "220 0 %s\r\n", id)
	for _, line := range strings.Split(strings.ReplaceAll(article, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, ".") {
			line = "." + line
		}
		fmt.Fprintf(c, "%s\r\n", line)
	}
	fmt.Fprint(c, ".\r\n")
}

// readArticle reads a posted article up to its lone "." and undoes the
// dot-stuffing.
func readArticle(br *bufio.Reader) (string, error) {
	var lines []string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return "", err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "." {
			return strings.Join(lines, "\r\n"), nil
		}
		lines = append(lines, strings.TrimPrefix(line, "."))
	}
}

func messageID(article string) string {
	head, _, _ := strings.Cut(article, "\r\n\r\n")
	for _, l := range strings.Split(head, "\r\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.EqualFold(k, "Message-ID") {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
