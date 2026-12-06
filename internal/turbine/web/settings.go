package web

import (
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/webui"
	"github.com/us3tech/us3/internal/shared/webui/auth"
	"github.com/us3tech/us3/internal/turbine/library"
	"github.com/us3tech/us3/internal/turbine/settings"
	"github.com/us3tech/us3/internal/turbine/status"
)

type settingsView struct {
	Host        string
	Port        int
	TLS         bool
	User        string
	HasPass     bool
	Connections int
	Answer      string // "" or an answer name, for data-answer
	Result      string // the sentence of the last test

	WebPort  int // as in the file
	RunPort  int // this run's
	CanMount bool
	Mount    string
	WebDAV   bool
	Lang     string

	Protected bool

	CanTray bool
	Tray    bool
	CanQuit bool

	System *SystemState // nil without Options.System
}

// Protection names what turbine's password guards: the pages and WebDAV.
func (v settingsView) Protection(lang string) webui.Protection {
	if v.Protected {
		return webui.Protection{Protected: true, Note: i18n.TIn(lang, "A password protects the interface and WebDAV. WebDAV takes it with any user name.")}
	}
	return webui.Protection{Note: i18n.TIn(lang, "Without a password anyone on the network can see the library, add links and change these settings.")}
}

// Computer is the card "This computer" with turbine's switches: links,
// start at login and the Start menu, each only where System can set it
// (docs/desktop-design.md §4). Built at render time, so a note cleared
// after a failed save stays cleared.
func (v settingsView) Computer(lang string) webui.Computer {
	c := webui.Computer{
		Show:    v.CanTray || v.CanQuit || v.System != nil,
		CanTray: v.CanTray, Tray: v.Tray, CanQuit: v.CanQuit,
	}
	if st := v.System; st != nil {
		if st.CanLinks {
			c.Switches = append(c.Switches, webui.Switch{Name: "links", On: st.Links, Note: st.Note,
				Label: i18n.TIn(lang, "Open nzblnk: links with turbine")})
		}
		if st.CanAutostart {
			c.Switches = append(c.Switches, webui.Switch{Name: "autostart", On: st.Autostart,
				Label: i18n.TIn(lang, "Start turbine when I log in")})
		}
		if st.CanStartMenu {
			c.Switches = append(c.Switches, webui.Switch{Name: "startmenu", On: st.StartMenu,
				Label: i18n.TIn(lang, "Show turbine in the Start menu")})
		}
	}
	return c
}

// view reads access and settings under mu, then — for the settings page
// only — asks Options.System for its state outside the lock: State() can
// shell out and must never run while mu is held (web.go's systemState).
func (s *Server) view(lang string) settingsView {
	s.mu.Lock()
	a, set := s.access, s.settings
	s.mu.Unlock()
	v := settingsView{
		Host: a.Host, Port: a.Port, TLS: !a.Plain, User: a.User, HasPass: a.Pass != "", Connections: a.Connections,
		WebPort: set.Port, RunPort: s.o.Port, CanMount: s.o.Mount != nil, Mount: set.Mount, WebDAV: set.WebDAV,
		Lang: set.Lang, Protected: set.Password != "",
		CanTray: s.o.ShowTray != nil, Tray: set.Tray, CanQuit: s.o.Quit != nil,
	}
	if s.o.System != nil {
		st := s.systemState(lang)
		v.System = &st
	}
	return v
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "settings")
	switch r.URL.Query().Get("done") {
	case "news":
		p.Flash = i18n.TIn(p.Lang, "Saved. New connections use the new settings.")
	case "restart":
		p.Flash = i18n.TIn(p.Lang, "Saved. The new port takes effect after a restart.")
	case "saved":
		p.Flash = i18n.TIn(p.Lang, "Saved.")
	case "password-set":
		p.Flash = i18n.TIn(p.Lang, "The password is set. The interface and WebDAV ask for it from now on.")
	case "password-removed":
		p.Flash = i18n.TIn(p.Lang, "The password is removed. Anyone on the network can reach the interface again.")
	}
	p.Data = s.view(p.Lang)
	s.render(w, http.StatusOK, "settings", p)
}

func (s *Server) settingsError(w http.ResponseWriter, p *page, v settingsView, kind, msg string) {
	p.Error, p.ErrorKind = msg, kind
	p.Data = v
	s.render(w, http.StatusUnprocessableEntity, "settings", p)
}

// news tests or saves the news server. The form never holds the stored
// password: an empty field keeps it — unless the host or the user changes,
// or whoever reaches the page could send it to a server of their own
// (docs/web-design.md §6.1).
func (s *Server) news(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "settings")
	v := s.view(p.Lang)
	port, perr := strconv.Atoi(r.PostFormValue("port"))
	conns, cerr := strconv.Atoi(r.PostFormValue("connections"))
	next := library.Access{
		Host: strings.TrimSpace(r.PostFormValue("host")), Port: port,
		User: strings.TrimSpace(r.PostFormValue("user")), Connections: conns,
		Plain: r.PostFormValue("tls") != "on",
	}
	v.Host, v.Port, v.User, v.Connections, v.TLS = next.Host, next.Port, next.User, next.Connections, !next.Plain
	test := r.PostFormValue("action") == "test"
	alone := test && webui.WantsResult(r)
	fail := func(kind, msg string) {
		if alone {
			webui.WriteResult(w, webui.TestResult{Error: kind, Text: msg})
			return
		}
		s.settingsError(w, p, v, kind, msg)
	}
	if next.Host == "" || perr != nil || port < 1 || port > 65535 {
		fail("server", i18n.TIn(p.Lang, "Enter the server's name and a port between 1 and 65535."))
		return
	}
	if cerr != nil || conns < 1 || conns > 100 {
		fail("connections", i18n.TIn(p.Lang, "Connections must be a number from 1 to 100."))
		return
	}
	if control(next.Host) || control(next.User) || control(r.PostFormValue("password")) {
		fail("control", i18n.TIn(p.Lang, "A field contains a line break or another control character. Remove it."))
		return
	}

	// The save proper — from here to publishing eff/file — must run whole
	// against a concurrent save; "test" writes nothing and stays outside
	// (Task 12 review finding 1).
	if !test {
		s.saveMu.Lock()
		defer s.saveMu.Unlock()
	}

	s.mu.Lock()
	cur, curFile := s.access, s.file
	s.mu.Unlock()
	file, eff := next, next
	file.Auth = curFile.Auth
	// Turning SSL off is as sensitive as changing the host or the user: the
	// stored password would otherwise travel to the same server in the
	// clear (docs/web-design.md §6.1).
	weakened := !cur.Plain && next.Plain
	if pass := r.PostFormValue("password"); pass != "" {
		file.Pass, eff.Pass = pass, pass
	} else {
		if !strings.EqualFold(next.Host, cur.Host) || next.User != cur.User || weakened {
			fail("password-again", i18n.TIn(p.Lang, "Enter the password again when you change the server, the user or turn SSL off."))
			return
		}
		// The user on the page is the effective one; if the environment or
		// a flag supplied it, the file's password belongs to another user
		// and saving would pair the two (final review finding 7).
		if !test && cur.User != curFile.User {
			fail("password-again", i18n.TIn(p.Lang, "The login in use is not the saved one. Enter the password to save it."))
			return
		}
		file.Pass, eff.Pass = curFile.Pass, cur.Pass
	}

	if test {
		dial := cli.Access{ReadHost: eff.Host, Port: eff.Port, User: eff.User, Pass: eff.Pass, Plain: eff.Plain, Timeout: 15 * time.Second}
		c, err := dial.DialRead()
		if err == nil {
			c.Close()
		}
		v.Answer, v.Result = webui.Classify(err), webui.ExplainHiding(p.Lang, err, eff.Pass)
		if alone {
			webui.WriteResult(w, webui.TestResult{Answer: v.Answer, Text: v.Result})
			return
		}
		p.Data = v
		s.render(w, http.StatusOK, "settings", p)
		return
	}

	if err := library.SaveAccess(s.o.AccessPath, file); err != nil {
		fail("unwritable", i18n.TfIn(p.Lang, "The settings could not be saved: %v.", err))
		return
	}
	// Swap under mu: Close sets closed under it before closing the pool, so
	// a pool is either swapped in before that and closed by Close, or not
	// at all (final review finding 6).
	s.mu.Lock()
	s.file, s.access = file, eff
	if !s.closed {
		s.conns.Swap(s.newPool(eff))
	}
	s.mu.Unlock()
	s.st.Clear("news")
	http.Redirect(w, r, "/settings?done=news", http.StatusSeeOther)
}

func (s *Server) shares(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "settings")
	v := s.view(p.Lang)
	port, err := strconv.Atoi(r.PostFormValue("webport"))
	if err != nil || port < 1 || port > 65535 {
		s.settingsError(w, p, v, "port", i18n.TIn(p.Lang, "The port must be a number from 1 to 65535."))
		return
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.Lock()
	set := s.settings
	s.mu.Unlock()
	next := set
	next.Port, next.WebDAV = port, r.PostFormValue("webdav") == "on"
	remount := false
	if s.o.Mount != nil {
		next.Mount = strings.TrimSpace(r.PostFormValue("mount"))
		if control(next.Mount) {
			v.Mount = next.Mount
			s.settingsError(w, p, v, "control", i18n.TIn(p.Lang, "A field contains a line break or another control character. Remove it."))
			return
		}
		changed := next.Mount != set.Mount
		if changed && next.Mount != "" {
			if kind, msg := checkFolder(p, next.Mount); kind != "" {
				v.Mount = next.Mount
				s.settingsError(w, p, v, kind, msg)
				return
			}
		}
		// Tried again on saving, not in the background (docs/web-design.md
		// §6.2): an unchanged folder with a standing notice counts too.
		remount = changed || s.mountStanding()
	}
	if err := settings.Save(s.o.SettingsPath, next); err != nil {
		s.settingsError(w, p, v, "unwritable", i18n.TfIn(p.Lang, "The settings could not be saved: %v.", err))
		return
	}
	s.mu.Lock()
	s.settings = next
	s.mu.Unlock()
	if remount {
		s.remount(next.Mount)
	}
	done := "saved"
	if next.Port != set.Port {
		done = "restart"
	}
	http.Redirect(w, r, "/settings?done="+done, http.StatusSeeOther)
}

// control reports a byte the line-based access and settings files cannot
// hold: a line break would start a key of its own there (final review
// finding 1).
func control(v string) bool {
	for i := 0; i < len(v); i++ {
		if c := v[i]; c < 0x20 || c == 0x7f {
			return true
		}
	}
	return false
}

func (s *Server) mountStanding() bool {
	for _, n := range s.st.Standing() {
		if n.Kind == status.Mount {
			return true
		}
	}
	return false
}

// checkFolder is what mount.Prepare will insist on, told in advance.
func checkFolder(p *page, dir string) (kind, msg string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "mount-missing", i18n.TfIn(p.Lang, "The folder %s does not exist or cannot be read.", dir)
	}
	if len(entries) > 0 {
		return "mount-notempty", i18n.TfIn(p.Lang, "The folder %s is not empty. The library needs an empty folder.", dir)
	}
	return "", ""
}

// password sets, changes or removes the interface's password. Changing and
// removing want the current one; every change ends all sessions but this
// browser's new one (docs/web-design.md §6.1).
//
// saveMu is taken before the check against the current password and before
// hashing a new one, not just around the save: the hash lives in
// settings.Settings, so a concurrent save of another card must not publish
// over the password just written (as with news, shares and language), and
// without the lock here too, a burst of "set" requests could each pass the
// same stale "no password yet" check and each cost a full, unbounded
// argon2id at once (review finding 3).
func (s *Server) password(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "settings")
	action := r.PostFormValue("action")

	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	v := s.view(p.Lang)
	if v.Protected && !s.auth.Check(r.PostFormValue("current")) {
		s.settingsError(w, p, v, "current", i18n.TIn(p.Lang, "The current password is wrong."))
		return
	}
	hash := ""
	if action != "remove" {
		next := r.PostFormValue("new")
		if next == "" {
			s.settingsError(w, p, v, "empty", i18n.TIn(p.Lang, "Enter a new password."))
			return
		}
		if next != r.PostFormValue("again") {
			s.settingsError(w, p, v, "differ", i18n.TIn(p.Lang, "The two new passwords differ."))
			return
		}
		var err error
		if hash, err = auth.Hash(next); err != nil {
			s.settingsError(w, p, v, "unwritable", i18n.TfIn(p.Lang, "The settings could not be saved: %v.", err))
			return
		}
	}

	s.mu.Lock()
	next := s.settings
	s.mu.Unlock()
	next.Password = hash
	if err := settings.Save(s.o.SettingsPath, next); err != nil {
		s.settingsError(w, p, v, "unwritable", i18n.TfIn(p.Lang, "The settings could not be saved: %v.", err))
		return
	}
	s.mu.Lock()
	s.settings = next
	s.mu.Unlock()
	s.auth.Replace(w, hash)
	s.tickets.clear() // a ticket from before must not outlive the new password (docs/playback-design.md §1.3)

	done := "password-removed"
	if hash != "" {
		done = "password-set"
	}
	http.Redirect(w, r, "/settings?done="+done, http.StatusSeeOther)
}

// desktop turns the tray icon on or off, saves the System switches, quits
// turbine, or claims the nzblnk: handler for the library page's hint —
// controls that exist only when cmd/turbine wired the matching function or
// System in (docs/desktop-design.md §2.5, §4).
func (s *Server) desktop(w http.ResponseWriter, r *http.Request) {
	switch r.PostFormValue("action") {
	case "quit":
		if s.o.Quit == nil {
			http.NotFound(w, r)
			return
		}
		s.ui.Quit(w, r)
		go s.o.Quit()
	case "save":
		if s.o.ShowTray == nil && s.o.System == nil {
			http.NotFound(w, r)
			return
		}
		p := s.newPage(r, "settings")
		s.saveMu.Lock()
		defer s.saveMu.Unlock()

		if s.o.ShowTray != nil {
			s.mu.Lock()
			next := s.settings
			s.mu.Unlock()
			next.Tray = r.PostFormValue("tray") == "on"
			if err := settings.Save(s.o.SettingsPath, next); err != nil {
				s.settingsError(w, p, s.view(p.Lang), "unwritable", i18n.TfIn(p.Lang, "The settings could not be saved: %v.", err))
				return
			}
			s.mu.Lock()
			s.settings = next
			s.mu.Unlock()
			s.o.ShowTray(next.Tray)
		}

		if s.o.System != nil {
			if err := s.applySystem(r, p.Lang); err != nil {
				// System's setters (cmd/turbine's system, implementing
				// this file's System) already return a whole, translated
				// sentence (docs/desktop-design.md §4) — wrapping it again
				// would double-translate it.
				v := s.view(p.Lang)
				// The links switch's note may already say exactly this
				// (a switch-off without a predecessor); once is enough.
				if v.System != nil && v.System.Note == err.Error() {
					v.System.Note = ""
				}
				s.settingsError(w, p, v, "system", err.Error())
				return
			}
		}
		http.Redirect(w, r, "/settings?done=saved", http.StatusSeeOther)
	case "links":
		if s.o.System == nil {
			http.NotFound(w, r)
			return
		}
		err := s.o.System.SetLinks(true, s.newPage(r, "library").Lang)
		s.clearSystemState()
		if err != nil {
			// The redirect carries only that it failed; why goes to the log.
			slog.Warn("links_claim_failed", "err", err)
			http.Redirect(w, r, "/?error=links", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/?done=links", http.StatusSeeOther)
	default:
		http.Error(w, "", http.StatusBadRequest)
	}
}

// applySystem sets every visible switch whose posted value differs from
// what System reports now, trying all three even once one has failed: a
// switch that works must not be held hostage by one that does not
// (docs/desktop-design.md §4). It reports the first error, if any. Each
// Set… call — whether it succeeds or fails, since a failed setter may still
// have changed the system partway — is followed at once by
// clearSystemState, not just once at the end: a concurrent request must
// never see the stale cache in the window between two switches.
func (s *Server) applySystem(r *http.Request, lang string) error {
	// The cache may predate a change made outside turbine; comparing
	// against it could skip a switch the viewer did change.
	s.clearSystemState()
	st := s.systemState(lang)
	switches := []struct {
		name    string
		can, on bool
		set     func(bool, string) error
	}{
		{"links", st.CanLinks, st.Links, s.o.System.SetLinks},
		{"autostart", st.CanAutostart, st.Autostart, s.o.System.SetAutostart},
		{"startmenu", st.CanStartMenu, st.StartMenu, s.o.System.SetStartMenu},
	}
	var first error
	for _, sw := range switches {
		if !sw.can {
			continue
		}
		want := r.PostFormValue(sw.name) == "on"
		if want == sw.on {
			continue
		}
		err := sw.set(want, lang)
		s.clearSystemState()
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (s *Server) language(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "settings")
	lang := r.PostFormValue("lang")
	if lang != "" && lang != "en" && lang != "de" {
		lang = ""
	}

	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.Lock()
	next := s.settings
	s.mu.Unlock()
	next.Lang = lang
	if err := settings.Save(s.o.SettingsPath, next); err != nil {
		s.settingsError(w, p, s.view(p.Lang), "unwritable", i18n.TfIn(p.Lang, "The settings could not be saved: %v.", err))
		return
	}
	s.mu.Lock()
	s.settings = next
	s.mu.Unlock()
	http.Redirect(w, r, "/settings?done=saved", http.StatusSeeOther)
}
