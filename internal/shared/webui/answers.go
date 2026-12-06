package webui

import (
	"crypto/tls"
	"errors"
	"net"
	"strings"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
)

// answer is what a news server's refusal means to a viewer
// (docs/web-design.md §6.2).
type answer int

const (
	answerOK answer = iota
	answerLogin
	answerTooMany
	answerUnreachable
	answerNoTLS
	answerOther
	answerNotNews
)

// Names for data-answer: tests check the kind, not the wording.
var answerNames = [...]string{"ok", "login", "toomany", "unreachable", "notls", "other", "notnews"}

func (a answer) String() string { return answerNames[a] }

// Classify names the kind of a news server's answer, for data-answer:
// tests check the kind, not the wording.
func Classify(err error) string { return classify(err).String() }

func classify(err error) answer {
	if err == nil {
		return answerOK
	}
	var ne *nntp.Error
	if errors.As(err, &ne) {
		line := strings.ToLower(ne.Line)
		// Some providers refuse an extra connection with 481 on the login,
		// saying so only in the text.
		if strings.Contains(line, "connections") {
			return answerTooMany
		}
		if ne.Code == 481 || ne.Code == 482 {
			return answerLogin
		}
		if ne.Code == 502 {
			// A real provider's server answers a wrong password on AUTHINFO
			// PASS with 502 "Authentication Failed" — the same code it
			// also uses for "Access denied" on the GREETING when too many
			// connections are open. The text is the only way to tell the
			// two apart (docs/web-design.md §6.2).
			if strings.Contains(line, "auth") {
				return answerLogin
			}
			return answerTooMany
		}
		// Only a server that greeted like a news server is quoted: any
		// other service's banner would otherwise be read out through
		// "Test connection" (final review finding 3).
		if ne.Op == "GREETING" {
			return answerNotNews
		}
		return answerOther
	}
	var rh tls.RecordHeaderError
	if errors.As(err, &rh) {
		return answerNoTLS
	}
	var neterr net.Error
	if errors.As(err, &neterr) {
		return answerUnreachable
	}
	return answerNotNews
}

func Explain(lang string, err error) string {
	switch classify(err) {
	case answerOK:
		return i18n.TIn(lang, "Connected. The server accepts user name and password.")
	case answerLogin:
		return i18n.TIn(lang, "User name or password wrong.")
	case answerTooMany:
		return i18n.TIn(lang, "The server does not allow that many connections. Set fewer.")
	case answerUnreachable:
		return i18n.TIn(lang, "The server cannot be reached. Check its name and port.")
	case answerNoTLS:
		return i18n.TIn(lang, "The server does not speak SSL on this port. Switch SSL off or choose its SSL port, usually 563.")
	case answerNotNews:
		return i18n.TIn(lang, "This does not look like a news server.")
	}
	return i18n.TfIn(lang, "The server answered: %v", err)
}

// ExplainHiding is Explain with each non-empty secret hidden where the
// server's own line is quoted: a server may repeat the credentials it was
// sent (docs/pumpwerk-ui-design.md §7). Only the quote is touched, so a
// password that is also a word of the sentence leaves the sentence whole.
func ExplainHiding(lang string, err error, secrets ...string) string {
	if classify(err) != answerOther {
		return Explain(lang, err)
	}
	quoted := err.Error()
	for _, sec := range secrets {
		if sec != "" {
			quoted = strings.ReplaceAll(quoted, sec, "********")
		}
	}
	return i18n.TfIn(lang, "The server answered: %v", quoted)
}
