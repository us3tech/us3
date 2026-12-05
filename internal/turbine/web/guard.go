package web

import (
	"net/http"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/webui/auth"
)

const sessionCookie = "turbine_session"

// authConfig is turbine's half of the guard (docs/web-design.md §6.1):
// /play/ carries its own ticket (docs/playback-design.md §1.3), WebDAV
// clients send the password as Basic Auth, and the status stream gets a
// 401 it can stop on rather than a login page. /logout is public because it
// only drops the session id the request already carries; the cross-origin
// check still covers it. Bare "/dav" gets the Basic challenge too: a WebDAV
// client that starts there needs the challenge, not a login page.
func (s *Server) authConfig() auth.Config {
	return auth.Config{
		Cookie:       sessionCookie,
		Realm:        "turbine",
		Public:       []string{"/_turbine", "/login", "/logout", "/static/"},
		Ticketed:     []string{"/play/"},
		Basic:        []string{"/dav", "/dav/"},
		NoRedirect:   []string{"/status/events"},
		LoginFailed:  s.ui.LoginFailed,
		TrustAnyName: s.o.TrustAnyName,
	}
}

// misdirected refuses a name a home network does not use while no
// password is set (docs/web-design.md §6.1).
func (s *Server) misdirected(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "")
	http.Error(w, i18n.TIn(p.Lang, "Open turbine by this machine's address or its name in the home network, or set a password in the settings."), http.StatusMisdirectedRequest)
}
