package nntp

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"
)

// serverReplies plays an NNTP server over an in-memory pipe. script holds the
// replies in the order they're sent: first the greeting, then one reply per
// command. A 340 is followed by the article, which is swallowed up to the
// dot line.
func serverReplies(t *testing.T, script ...string) *Conn {
	t.Helper()
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		br := bufio.NewReader(server)
		if len(script) == 0 {
			return
		}
		fmt.Fprint(server, script[0]+"\r\n") // greeting, unprompted
		expectCommand := true
		for _, reply := range script[1:] {
			if expectCommand {
				if _, err := br.ReadString('\n'); err != nil {
					return
				}
			}
			fmt.Fprint(server, reply+"\r\n")
			if len(reply) >= 3 && reply[:3] == "340" {
				// A 340 is followed by the article, not a command. It is
				// swallowed up to the dot line, and the next reply then goes
				// out unprompted — otherwise server and client wait on each
				// other.
				for {
					l, err := br.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
				}
				expectCommand = false
			} else {
				expectCommand = true
			}
		}
	}()
	c, err := newConn(client, nil)
	if err != nil {
		t.Fatalf("newConn: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	c.c.SetDeadline(time.Now().Add(5 * time.Second))
	return c
}

func TestPostReturnsResponseCode(t *testing.T) {
	c := serverReplies(t, "200 welcome", "340 go ahead", "441 Message-ID is not unique")
	_, err := c.Post("From: a\r\nMessage-ID: <x@y>\r\n\r\ntext")
	if err == nil {
		t.Fatal("Post should have failed")
	}
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("error is not *nntp.Error, but %T: %v", err, err)
	}
	if e.Code != 441 {
		t.Errorf("code %d, want 441", e.Code)
	}
	if e.Op != "POST" {
		t.Errorf("op %q, want \"POST\"", e.Op)
	}
}

func TestIsDuplicate(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"441 not unique", &Error{Op: "POST", Code: 441, Line: "Message-ID is not unique"}, true},
		{"441 uppercase", &Error{Op: "POST", Code: 441, Line: "Duplicate Message-ID"}, true},
		{"435 not wanted, in practice: already have it",
			&Error{Op: "IHAVE", Code: 435, Line: "article not wanted"}, true},
		// 437 means "we won't take it" — afterwards the article is NOT on
		// the server (RFC 3977 §6.3.2). Treated as a duplicate, it would sit
		// in the state store as posted and the upload would end up
		// incomplete without anyone noticing.
		{"437 rejected, not present",
			&Error{Op: "IHAVE", Code: 437, Line: "transfer rejected; do not retry"}, false},
		{"441 for another reason", &Error{Op: "POST", Code: 441, Line: "no Newsgroups header"}, false},
		{"440 posting not allowed", &Error{Op: "POST", Code: 440, Line: "posting not allowed"}, false},
		{"plain error", errors.New("connection lost"), false},
		{"nil", nil, false},
		{"wrapped", fmt.Errorf("segment 7: %w", &Error{Op: "POST", Code: 441, Line: "not unique"}), true},
	} {
		if got := IsDuplicate(tc.err); got != tc.want {
			t.Errorf("%s: IsDuplicate = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestPostSuccessReturnsServerID(t *testing.T) {
	c := serverReplies(t, "200 welcome", "340 go ahead", "240 Article posted <abc@def.example>")
	id, err := c.Post("From: a\r\nMessage-ID: <abc@def.example>\r\n\r\ntext")
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	if id != "<abc@def.example>" {
		t.Errorf("serverID %q, want <abc@def.example>", id)
	}
}

// The code is the difference between "the article is gone" (430) and "the
// server is having trouble" (503). Spec §8.1 hangs on it.
func TestArticleKeepsTheResponseCode(t *testing.T) {
	for _, code := range []int{430, 503} {
		c := serverReplies(t, "200 welcome", fmt.Sprintf("%d no", code))
		_, _, err := c.Article("<x@y>")
		var e *Error
		if !errors.As(err, &e) {
			t.Fatalf("%d: error is not *nntp.Error, but %T: %v", code, err, err)
		}
		if e.Code != code {
			t.Errorf("code %d, want %d", e.Code, code)
		}
		if e.Op != "ARTICLE" {
			t.Errorf("op %q, want \"ARTICLE\"", e.Op)
		}
	}
}

// A status line that doesn't parse leaves the connection out of step with
// the server; the caller must be able to tell that from an answer.
func TestGarbledStatusLineIsAProtocolError(t *testing.T) {
	for _, reply := range []string{"ok", "xyz article follows"} {
		c := serverReplies(t, "200 welcome", reply)
		_, _, err := c.Stat("<a@b>")
		var pe *ProtocolError
		if !errors.As(err, &pe) {
			t.Errorf("reply %q: error %v (%T), want *ProtocolError", reply, err, err)
		}
	}
}

func TestDialWithoutAHostSaysSo(t *testing.T) {
	if _, err := Dial("", 563, true, time.Second, nil); !errors.Is(err, ErrNoHost) {
		t.Fatalf("got %v, want ErrNoHost", err)
	}
}

func TestHeadReadsTheHeaderBlock(t *testing.T) {
	c := serverReplies(t, "200 welcome", "221 0 <a@b>\r\nFrom: x\r\nSubject: y\r\n.", "223 0 <a@b>")
	ok, _, err := c.Head("<a@b>")
	if err != nil || !ok {
		t.Fatalf("Head = %v, %v", ok, err)
	}
	if ok, _, err := c.Stat("<a@b>"); err != nil || !ok {
		t.Fatalf("command after HEAD: %v, %v (header block not consumed)", ok, err)
	}
}

func TestHeadMapsCodes(t *testing.T) {
	c := serverReplies(t, "200 welcome", "221 0 <a@b>\r\n.")
	if ok, _, err := c.Head("<a@b>"); !ok || err != nil {
		t.Errorf("221: %v, %v", ok, err)
	}
	c = serverReplies(t, "200 welcome", "430 no")
	if ok, _, err := c.Head("<a@b>"); ok || err != nil {
		t.Errorf("430: %v, %v", ok, err)
	}
	c = serverReplies(t, "200 welcome", "503 fault")
	_, _, err := c.Head("<a@b>")
	var e *Error
	if !errors.As(err, &e) || e.Code != 503 || e.Op != "HEAD" {
		t.Errorf("503: %v", err)
	}
}
