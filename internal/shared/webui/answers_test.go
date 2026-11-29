package webui

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"

	"github.com/us3tech/us3/internal/shared/nntp"
)

func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want answer
	}{
		{nil, answerOK},
		{&nntp.Error{Op: "AUTHINFO PASS", Code: 481, Line: "Authentication failed"}, answerLogin},
		{&nntp.Error{Op: "AUTHINFO USER", Code: 482, Line: "rejected"}, answerLogin},
		{&nntp.Error{Op: "GREETING", Code: 502, Line: "Access denied"}, answerTooMany},
		{&nntp.Error{Op: "AUTHINFO PASS", Code: 481, Line: "Too many connections for your account"}, answerTooMany},
		// A real provider's server's answer to a wrong login: the same 502
		// as the connection limit, told apart only by the text.
		{&nntp.Error{Op: "AUTHINFO PASS", Code: 502, Line: "Authentication Failed"}, answerLogin},
		{fmt.Errorf("dial: %w", &net.OpError{Op: "dial", Err: errors.New("connection refused")}), answerUnreachable},
		{&net.DNSError{Err: "no such host", Name: "news.example.invalid"}, answerUnreachable},
		{tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"}, answerNoTLS},
		{&nntp.Error{Op: "AUTHINFO USER", Code: 500, Line: "what?"}, answerOther},
		// Final review finding 3: whatever answers without a news server's
		// greeting is not quoted back.
		{&nntp.Error{Op: "GREETING", Code: 400, Line: "later"}, answerNotNews},
		{&nntp.Error{Op: "GREETING", Code: 220, Line: "mail.example ESMTP"}, answerNotNews},
		{&nntp.ProtocolError{Msg: `not a status code: "SSH-2.0-OpenSSH_9.6"`}, answerNotNews},
		{io.EOF, answerNotNews},
		{errors.New("something else"), answerNotNews},
	} {
		if got := classify(tc.err); got != tc.want {
			t.Errorf("classify(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}

// Every kind has a sentence of its own in both languages.
func TestEveryAnswerHasASentence(t *testing.T) {
	errs := []error{
		&nntp.Error{Code: 481}, &nntp.Error{Code: 502},
		&net.OpError{Op: "dial", Err: errors.New("x")}, tls.RecordHeaderError{}, errors.New("x"),
		&nntp.Error{Op: "AUTHINFO USER", Code: 500},
	}
	for _, lang := range []string{"en", "de"} {
		seen := map[string]bool{}
		for _, err := range errs {
			s := Explain(lang, err)
			if s == "" || seen[s] {
				t.Errorf("%s: %v gives %q, empty or shared with another kind", lang, err, s)
			}
			seen[s] = true
		}
	}
}
