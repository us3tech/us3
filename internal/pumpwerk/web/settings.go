package web

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/desktop"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/webui"
	"github.com/us3tech/us3/internal/shared/webui/auth"
)

// field is one setting on the page: an input, or — written with ${…} in
// pmpwrk.conf — its text as the file has it (docs/pumpwerk-ui-design.md §3).
type field struct {
	Name, Label, Value, Hint string
	Num                      bool
	Locked                   bool
	Raw                      string // locked: as in the file
	Resolved                 string // locked: what it comes to; never for a secret
	Env                      bool   // locked: a name in it came from the environment
	Unset                    bool   // locked: a name in it is set nowhere and stands as written
	Held                     bool   // a host or user a locked login holds: shown, not an input
}

// secrets never show what they resolve to, only how they are written.
var secrets = map[string]bool{"Server.Pass": true, "Server.Access": true, "Second.Pass": true, "Second.Access": true,
	"Api.Token": true, "Web.Password": true}

func fieldOf(c *config.Config, key, name, lbl, hint string, num bool) field {
	f := field{Name: name, Label: lbl, Value: c.Value(key), Hint: hint, Num: num}
	if l, ok := c.Locked(key); ok {
		f.Locked, f.Raw, f.Env, f.Unset, f.Value = true, l.Raw, l.Env, l.Unset, ""
		// An unset name resolves to its own text: showing that as the
		// value would present it as one the environment supplied.
		if !secrets[key] && !l.Unset {
			f.Resolved = c.Value(key)
		}
	}
	return f
}

// lockedField is key's field when it is locked, else nil.
func lockedField(c *config.Config, key, lbl string) *field {
	if _, ok := c.Locked(key); !ok {
		return nil
	}
	f := fieldOf(c, key, "", lbl, "", false)
	return &f
}

type cardError struct{ Text, Kind string }

// loginView is a card's user and password: inputs, or the locked line.
// Login stands for both when the Access key is written with ${…};
// UserLock and PassLock for either key alone.
type loginView struct {
	Login, UserLock, PassLock *field
	User                      string
	HasPass                   bool
	HoldsHosts                bool   // a host change would be refused as login-locked
	UserName, PassName        string // input names: "user"/"password", "seconduser"/"secondpassword"
}

// loginNames are the inputs of the login under prefix.
func loginNames(prefix string) loginView {
	if prefix == "Second" {
		return loginView{UserName: "seconduser", PassName: "secondpassword"}
	}
	return loginView{UserName: "user", PassName: "password"}
}

func credentials(c *config.Config, prefix string) (user, pass string) {
	if prefix == "Second" {
		return c.Second.Server().Credentials()
	}
	return c.Server.Credentials()
}

// canType is whether the password under prefix can be typed on the page.
func canType(c *config.Config, prefix string) bool {
	_, accessLocked := c.Locked(prefix + ".Access")
	_, passLocked := c.Locked(prefix + ".Pass")
	split := c.Value(prefix+".Access") == ""
	return !accessLocked && !(split && passLocked)
}

// holdsLogin is whether the login under prefix holds its hosts and its
// user: a stored password the page cannot type again would go along to a
// new host or with a new user (docs/web-design.md §6.1). The view and
// loginOf share it.
func holdsLogin(c *config.Config, prefix string) bool {
	_, pass := credentials(c, prefix)
	return pass != "" && !canType(c, prefix)
}

// hold shows the fields named in names read-only.
func hold(fs []field, names ...string) {
	for i := range fs {
		if slices.Contains(names, fs[i].Name) {
			fs[i].Held = true
		}
	}
}

func loginViewOf(c *config.Config, lang, prefix string) loginView {
	v := loginNames(prefix)
	v.Login = lockedField(c, prefix+".Access", i18n.TIn(lang, "User name and password"))
	if c.Value(prefix+".Access") == "" {
		v.UserLock = lockedField(c, prefix+".User", label(lang, prefix+".User"))
		v.PassLock = lockedField(c, prefix+".Pass", label(lang, prefix+".Pass"))
	}
	user, pass := credentials(c, prefix)
	v.User, v.HasPass = user, pass != ""
	// loginOf refuses a host or user change then; an input would only
	// invite it.
	v.HoldsHosts = holdsLogin(c, prefix)
	if v.HoldsHosts && v.Login == nil && v.UserLock == nil {
		v.UserLock = &field{Name: v.UserName, Label: label(lang, prefix+".User"), Value: user, Held: true}
	}
	return v
}

func (v *loginView) overlay(r *http.Request) {
	if v.Login == nil && v.UserLock == nil && r.PostForm.Has(v.UserName) {
		v.User = r.PostForm.Get(v.UserName)
	}
}

type settingsView struct {
	Server         []field
	Login          loginView
	Answer, Result string

	Second                     []field
	SecondLogin                loginView
	SecondOn                   bool
	SecondOnLock               *field
	SecondAnswer, SecondResult string

	Source   []field
	Auto     bool
	ModeLock *field

	Care                   []field
	AutoRepost, AutoRescue bool
	RepostLock, RescueLock *field

	Token     field
	Lang      string
	LangLock  *field
	Protected bool
	PassWeb   *field // Web.Password written with ${…}
	CanQuit   bool
	CanNotify bool
	CanTray   bool
	Tray      bool
	CanStart  bool // Options.Autostart is set
	Start     bool // and the system says it is on

	Errors map[string]*cardError // by card id
}

func (s *Server) settings(lang string) settingsView {
	c := s.d.Config()
	v := settingsView{Errors: map[string]*cardError{}, Lang: c.Web.Language,
		Protected: c.Web.Password != "", CanQuit: s.o.Quit != nil, CanNotify: s.o.TestNotify != nil,
		CanTray: s.o.ShowTray != nil, Tray: c.Desktop.Tray}
	if s.o.Autostart != nil {
		v.CanStart, v.Start = true, s.o.Autostart.On()
	}
	v.Server = []field{
		fieldOf(&c, "Server.PostHost", "posthost", label(lang, "Server.PostHost"), i18n.TIn(lang, "Articles are posted here."), false),
		fieldOf(&c, "Server.ReadHost", "readhost", label(lang, "Server.ReadHost"), i18n.TIn(lang, "Aftercare reads from here."), false),
		fieldOf(&c, "Server.Port", "port", label(lang, "Server.Port"), "", true),
		fieldOf(&c, "Server.Connections", "connections", label(lang, "Server.Connections"), i18n.TIn(lang, "As many as your account allows at once."), true),
		fieldOf(&c, "Upload.Group", "group", label(lang, "Upload.Group"), "", false),
	}
	v.Login = loginViewOf(&c, lang, "Server")
	if v.Login.HoldsHosts {
		hold(v.Server, "posthost", "readhost")
	}

	v.Second = []field{
		fieldOf(&c, "Second.Host", "secondhost", label(lang, "Second.Host"), "", false),
		fieldOf(&c, "Second.Port", "secondport", label(lang, "Second.Port"), "", true),
		fieldOf(&c, "Second.Connections", "secondconnections", label(lang, "Second.Connections"), "", true),
		fieldOf(&c, "Second.GraceHours", "grace", label(lang, "Second.GraceHours"), i18n.TIn(lang, "How long an upload may take to arrive there."), true),
	}
	v.SecondLogin = loginViewOf(&c, lang, "Second")
	if v.SecondLogin.HoldsHosts {
		hold(v.Second, "secondhost")
	}
	v.SecondOn = c.Second.Check
	v.SecondOnLock = lockedField(&c, "Second.Check", label(lang, "Second.Check"))

	v.Source = []field{
		fieldOf(&c, "MainDir", "maindir", label(lang, "MainDir"), i18n.TIn(lang, "The directories derived from it follow at once; the state directory only after a restart."), false),
		fieldOf(&c, "InDir", "indir", label(lang, "InDir"), i18n.TIn(lang, "Applies at once: the directory is watched anew."), false),
		fieldOf(&c, "DoneDir", "donedir", label(lang, "DoneDir"), i18n.TIn(lang, "Applies at the next move."), false),
		fieldOf(&c, "Watch.SettleSeconds", "settle", label(lang, "Watch.SettleSeconds"), i18n.TIn(lang, "How long a file's size must stay unchanged before it counts as landed. Applies at once."), true),
	}
	v.ModeLock = lockedField(&c, "Watch.Mode", i18n.TIn(lang, "Enqueue new files on their own"))
	v.Auto = c.Watch.Mode != config.ModeManual

	v.Care = []field{
		fieldOf(&c, "Aftercare.IntervalHours", "interval", label(lang, "Aftercare.IntervalHours"), i18n.TIn(lang, "0 turns aftercare off."), true),
		fieldOf(&c, "Aftercare.MaxReposts", "maxreposts", label(lang, "Aftercare.MaxReposts"), i18n.TIn(lang, "Posted articles cannot be taken back; this caps them."), true),
	}
	v.AutoRepost, v.AutoRescue = c.Aftercare.AutoRepost, c.Aftercare.AutoRescue
	v.RepostLock = lockedField(&c, "Aftercare.AutoRepost", i18n.TIn(lang, "Repost what is missing automatically"))
	v.RescueLock = lockedField(&c, "Aftercare.AutoRescue", i18n.TIn(lang, "Rescue from PAR2 automatically when the source is gone"))

	v.Token = fieldOf(&c, "Api.Token", "apitoken", label(lang, "Api.Token"), "", false)
	v.LangLock = lockedField(&c, "Web.Language", label(lang, "Web.Language"))
	v.PassWeb = lockedField(&c, "Web.Password", label(lang, "Web.Password"))
	return v
}

// Protection is the shared card's sentence: pmpwrk's password guards the
// pages, never the API (docs/pumpwerk-ui-design.md §6).
func (v settingsView) Protection(lang string) webui.Protection {
	if v.Protected {
		return webui.Protection{Protected: true, Note: i18n.TIn(lang, "A password protects these pages. Scripts and pmpwrk upload use the API token instead.")}
	}
	return webui.Protection{Note: i18n.TIn(lang, "Without a password anyone on the network can add jobs, see tokens and change these settings. The API still needs its token.")}
}

// Computer is the "This computer" card: the tray switch, start at login and
// Quit, each only where the app can honour it (docs/pumpwerk-tray-design.md
// §2, docs/release-design.md §3.4).
func (v settingsView) Computer(lang string) webui.Computer {
	c := webui.Computer{Show: v.CanQuit || v.CanTray || v.CanStart || v.CanNotify, CanTray: v.CanTray, Tray: v.Tray, CanQuit: v.CanQuit, CanNotify: v.CanNotify}
	if v.CanStart {
		c.Switches = append(c.Switches, webui.Switch{Name: "autostart", On: v.Start,
			Label: i18n.TIn(lang, "Start pmpwrk when I log in")})
	}
	return c
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	p := s.newPage(r, "settings")
	switch r.URL.Query().Get("done") {
	case "saved":
		p.Flash = i18n.TIn(p.Lang, "Saved.")
	case "token":
		p.Flash = i18n.TIn(p.Lang, "A new API token is in force. pmpwrk upload reads it from pmpwrk.conf; scripts need it too.")
	case "notified":
		p.Flash = i18n.TIn(p.Lang, "A test notification is on its way.")
	case "password-set":
		p.Flash = i18n.TIn(p.Lang, "The password is set. The pages ask for it from now on; the API keeps its token.")
	case "password-removed":
		p.Flash = i18n.TIn(p.Lang, "The password is removed. Anyone on the network can reach the pages again.")
	}
	p.Data = s.settings(p.Lang)
	s.render(w, http.StatusOK, "settings", p)
}

// cardFailed renders the page again with the error at card and the form's
// values in its fields, so nothing typed is lost — but never a password.
// A test the script sent gets the error alone, and the password typed in
// the page stays where it is.
func (s *Server) cardFailed(w http.ResponseWriter, r *http.Request, card, kind, text string) {
	if r.PostFormValue("action") == "test" && webui.WantsResult(r) {
		webui.WriteResult(w, webui.TestResult{Error: kind, Text: text})
		return
	}
	p := s.newPage(r, "settings")
	v := s.settings(p.Lang)
	v.overlay(r)
	v.Errors[card] = &cardError{Text: text, Kind: kind}
	p.Data = v
	s.render(w, http.StatusUnprocessableEntity, "settings", p)
}

func (v *settingsView) overlay(r *http.Request) {
	for _, fs := range [][]field{v.Server, v.Second, v.Source, v.Care} {
		for i := range fs {
			if !fs[i].Locked && !fs[i].Held && r.PostForm.Has(fs[i].Name) {
				fs[i].Value = r.PostForm.Get(fs[i].Name)
			}
		}
	}
	v.Login.overlay(r)
	v.SecondLogin.overlay(r)
	// An unticked box is absent from the form: only the second card's own
	// form says the switch is off.
	if v.SecondOnLock == nil && r.URL.Path == "/settings/second" {
		v.SecondOn = r.PostForm.Get("secondcheck") == "on"
	}
}

// posted copies the form fields that are there into changes: a locked
// value has no input and so never reaches Save.
func posted(r *http.Request, changes map[string]string, pairs ...string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		if r.PostForm.Has(pairs[i+1]) {
			changes[pairs[i]] = strings.TrimSpace(r.PostForm.Get(pairs[i+1]))
		}
	}
}

// loginOf resolves what a card sends for the login under prefix ("Server"
// or "Second"). The form never holds the stored password: an empty field
// keeps it — unless a host or the user changes, or whoever reaches the
// page could send it to a server of their own (docs/web-design.md §6.1).
// A login written with ${…} cannot be typed again, so with one the hosts
// and the user stay as they are. hostKeys are the keys whose change asks
// for the password again. A non-empty kind is the card's failure.
func loginOf(r *http.Request, lang string, cur *config.Config, prefix string, v loginView, hostKeys []string, ch map[string]string) (user, pass string, accessLocked bool, kind, text string) {
	_, accessLocked = cur.Locked(prefix + ".Access")
	_, userLocked := cur.Locked(prefix + ".User")
	split := cur.Value(prefix+".Access") == ""
	userLocked = accessLocked || (split && userLocked)
	typeable := canType(cur, prefix)

	oldUser, oldPass := credentials(cur, prefix)
	user, pass, typed := oldUser, oldPass, ""
	// A held user has no input: absent from the form, it stays.
	if !userLocked && (r.PostForm.Has(v.UserName) || !holdsLogin(cur, prefix)) {
		user = strings.TrimSpace(r.PostFormValue(v.UserName))
	}
	if typeable {
		typed = r.PostFormValue(v.PassName)
	}
	moved := user != oldUser
	for _, key := range hostKeys {
		if next, ok := ch[key]; ok && !strings.EqualFold(next, cur.Value(key)) {
			moved = true
		}
	}
	switch {
	case typed != "":
		pass = typed
	case oldPass != "" && moved && typeable:
		return "", "", false, "password-again", i18n.TIn(lang, "Enter the password again when you change a host or the user name.")
	case oldPass != "" && moved:
		return "", "", false, "login-locked", i18n.TIn(lang, "The login is set in pmpwrk.conf, so the hosts and the user name change only there too.")
	}
	switch {
	case accessLocked:
	case !split:
		if strings.Contains(user, ":") {
			return "", "", false, "colon", i18n.TIn(lang, "The user name cannot contain a colon here.")
		}
		ch[prefix+".Access"] = user + ":" + pass
	default:
		if !userLocked {
			ch[prefix+".User"] = user
		}
		if typed != "" {
			ch[prefix+".Pass"] = typed
		}
	}
	// A password that was only tested is not kept, and a user name without
	// one would be saved silently (docs/pumpwerk-ui-design.md §3).
	if r.PostFormValue("action") != "test" && typeable && user != "" && pass == "" {
		return "", "", false, "password-missing", i18n.TIn(lang, "Enter the password as well — it is not kept from the connection test.")
	}
	return user, pass, accessLocked, "", ""
}

// or is the form's value for key if the card sent one, else the stored one.
func or(ch map[string]string, key, old string) string {
	if v, ok := ch[key]; ok {
		return v
	}
	return old
}

// saveServer tests or saves the upload server.
func (s *Server) saveServer(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	lang := s.ui.NewPage(r, "settings").Lang
	cur := s.d.Config()
	ch := map[string]string{}
	posted(r, ch, "Server.PostHost", "posthost", "Server.ReadHost", "readhost", "Server.Port", "port",
		"Server.Connections", "connections", "Upload.Group", "group")
	user, pass, accessLocked, kind, text := loginOf(r, lang, &cur, "Server", loginNames("Server"), []string{"Server.PostHost", "Server.ReadHost"}, ch)
	if kind != "" {
		s.cardFailed(w, r, "server", kind, text)
		return
	}
	if r.PostFormValue("action") == "test" {
		s.testServer(w, r, "server", cur.Server, or(ch, "Server.PostHost", cur.Server.PostHost), or(ch, "Server.Port", strconv.Itoa(cur.Server.Port)), user, pass, accessLocked)
		return
	}
	s.saveCard(w, r, "server", ch)
}

// saveSecond tests or saves the second provider
// (docs/pumpwerk-second-provider-design.md §5). Its login follows the
// upload server's rules, with its one host as the key whose change asks
// for the password again.
func (s *Server) saveSecond(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	lang := s.ui.NewPage(r, "settings").Lang
	cur := s.d.Config()
	ch := map[string]string{}
	posted(r, ch, "Second.Host", "secondhost", "Second.Port", "secondport",
		"Second.Connections", "secondconnections", "Second.GraceHours", "grace")
	on := cur.Second.Check
	if _, locked := cur.Locked("Second.Check"); !locked {
		on = r.PostFormValue("secondcheck") == "on"
		ch["Second.Check"] = appfile.YesNo(on)
	}
	test := r.PostFormValue("action") == "test"
	host := or(ch, "Second.Host", cur.Second.Host)
	// Without a host the switch would stand on and check nothing.
	if on && host == "" && !test {
		text := i18n.TIn(lang, "Enter the second provider's host to turn the check on.")
		if loginViewOf(&cur, lang, "Second").HoldsHosts {
			text = i18n.TIn(lang, "The second provider's host is not set, and its login is written in pmpwrk.conf: set the host there to turn the check on.")
		}
		s.cardFailed(w, r, "second", "host-missing", text)
		return
	}
	user, pass, accessLocked, kind, text := loginOf(r, lang, &cur, "Second", loginNames("Second"), []string{"Second.Host"}, ch)
	if kind != "" {
		s.cardFailed(w, r, "second", kind, text)
		return
	}
	if test {
		s.testServer(w, r, "second", cur.Second.Server(), host, or(ch, "Second.Port", strconv.Itoa(cur.Second.Port)), user, pass, accessLocked)
		return
	}
	s.saveCard(w, r, "second", ch)
}

// testServer dials host with what card's form holds, over TLS as the
// service posts, and writes nothing (docs/pumpwerk-ui-design.md §3).
func (s *Server) testServer(w http.ResponseWriter, r *http.Request, card string, srv config.ServerConfig, host, port, user, pass string, hideUser bool) {
	lang := s.ui.NewPage(r, "settings").Lang
	prefix := "Server"
	if card == "second" {
		prefix = "Second"
	}
	portKey := prefix + ".Port"
	if strings.TrimSpace(host) == "" {
		text := i18n.TIn(lang, "Enter the host first.")
		// A held host has no input to enter it in.
		if cur := s.d.Config(); loginViewOf(&cur, lang, prefix).HoldsHosts {
			text = i18n.TIn(lang, "No host is set, and the login is written in pmpwrk.conf: set the host there first.")
		}
		s.cardFailed(w, r, card, "host-missing", text)
		return
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		s.cardFailed(w, r, card, "invalid", invalidText(lang, &config.Invalid{Key: portKey, Reason: config.OutOfRange, Min: 1, Max: 65535}))
		return
	}
	srv.PostHost, srv.Port, srv.User, srv.Pass, srv.Access = host, n, user, pass, ""
	c, err := s.o.Dial(srv)
	if err == nil {
		c.Close()
	}
	p := s.newPage(r, "settings")
	v := s.settings(p.Lang)
	v.overlay(r)
	// The server's line is quoted as it gave it, never the credentials,
	// even when it repeats them (docs/pumpwerk-ui-design.md §7).
	hidden := []string{pass}
	if hideUser {
		hidden = append(hidden, user)
	}
	answer, result := webui.Classify(err), webui.ExplainHiding(p.Lang, err, hidden...)
	if answer == "notls" {
		// pmpwrk has no SSL switch to point at: it always posts over TLS.
		result = i18n.TIn(p.Lang, "The server does not offer TLS on this port.")
	}
	if webui.WantsResult(r) {
		webui.WriteResult(w, webui.TestResult{Answer: answer, Text: result})
		return
	}
	if card == "second" {
		v.SecondAnswer, v.SecondResult = answer, result
	} else {
		v.Answer, v.Result = answer, result
	}
	p.Data = v
	s.render(w, http.StatusOK, "settings", p)
}

func (s *Server) saveSource(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	cur := s.d.Config()
	ch := map[string]string{}
	posted(r, ch, "MainDir", "maindir", "InDir", "indir", "DoneDir", "donedir", "Watch.SettleSeconds", "settle")
	if _, locked := cur.Locked("Watch.Mode"); !locked {
		ch["Watch.Mode"] = config.ModeManual
		if r.PostFormValue("auto") == "on" {
			ch["Watch.Mode"] = config.ModeAuto
		}
	}
	s.saveCard(w, r, "source", ch)
}

func (s *Server) saveAftercare(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	cur := s.d.Config()
	ch := map[string]string{}
	posted(r, ch, "Aftercare.IntervalHours", "interval", "Aftercare.MaxReposts", "maxreposts")
	for key, name := range map[string]string{"Aftercare.AutoRepost": "autorepost", "Aftercare.AutoRescue": "autorescue"} {
		if _, locked := cur.Locked(key); !locked {
			ch[key] = appfile.YesNo(r.PostFormValue(name) == "on")
		}
	}
	s.saveCard(w, r, "aftercare", ch)
}

func (s *Server) saveCard(w http.ResponseWriter, r *http.Request, card string, ch map[string]string) {
	if _, err := s.save(ch); err != nil {
		kind, text := explainSave(s.ui.NewPage(r, "settings").Lang, err)
		s.cardFailed(w, r, card, kind, text)
		return
	}
	http.Redirect(w, r, "/settings?done=saved#"+card, http.StatusSeeOther)
}

// newToken applies at once; whoever used the old one needs the new one
// (docs/pumpwerk-ui-design.md §6).
func (s *Server) newToken(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	if _, err := s.save(map[string]string{"Api.Token": config.NewToken()}); err != nil {
		kind, text := explainSave(s.ui.NewPage(r, "settings").Lang, err)
		s.cardFailed(w, r, "token", kind, text)
		return
	}
	http.Redirect(w, r, "/settings?done=token#token", http.StatusSeeOther)
}

func (s *Server) language(w http.ResponseWriter, r *http.Request) {
	lang := r.PostFormValue("lang")
	if lang != "en" && lang != "de" {
		lang = ""
	}
	if _, err := s.save(map[string]string{"Web.Language": lang}); err != nil {
		kind, text := explainSave(s.ui.NewPage(r, "settings").Lang, err)
		s.cardFailed(w, r, "language", kind, text)
		return
	}
	http.Redirect(w, r, "/settings?done=saved", http.StatusSeeOther)
}

// password sets, changes or removes the pages' password. saveMu is taken
// before the check against the current one and before hashing, as
// turbine's (docs/web-design.md §6.1): a burst of "set" must not each pass
// the same stale "no password yet" and each cost a full argon2id.
func (s *Server) password(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	lang := s.ui.NewPage(r, "settings").Lang
	fail := func(kind, text string) { s.cardFailed(w, r, "protection", kind, text) }
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	cur := s.d.Config()
	if _, locked := cur.Locked("Web.Password"); locked {
		fail("invalid", invalidText(lang, &config.Invalid{Key: "Web.Password", Reason: config.Locked}))
		return
	}
	if cur.Web.Password != "" && !s.auth.Check(r.PostFormValue("current")) {
		fail("current", i18n.TIn(lang, "The current password is wrong."))
		return
	}
	hash := ""
	if r.PostFormValue("action") != "remove" {
		next := r.PostFormValue("new")
		if next == "" {
			fail("empty", i18n.TIn(lang, "Enter a new password."))
			return
		}
		if next != r.PostFormValue("again") {
			fail("differ", i18n.TIn(lang, "The two new passwords differ."))
			return
		}
		var err error
		if hash, err = auth.Hash(next); err != nil {
			fail("unwritable", i18n.TfIn(lang, "The settings could not be saved: %v.", err))
			return
		}
	}
	if _, err := s.saveLocked(map[string]string{"Web.Password": hash}); err != nil {
		kind, text := explainSave(lang, err)
		fail(kind, text)
		return
	}
	s.auth.Replace(w, hash)
	done := "password-removed"
	if hash != "" {
		done = "password-set"
	}
	http.Redirect(w, r, "/settings?done="+done, http.StatusSeeOther)
}

// firstLine keeps a multi-line error (PowerShell prints several) readable in
// a one-line sentence.
func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSuffix(strings.TrimSpace(s), ".")
}

// desktop saves the tray and start-at-login switches or quits pmpwrk.
func (s *Server) desktop(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.PostFormValue("action") == "save" && (s.o.ShowTray != nil || s.o.Autostart != nil):
		lang := s.ui.NewPage(r, "settings").Lang
		if s.o.ShowTray != nil {
			on := r.PostForm.Has("tray")
			if _, err := s.save(map[string]string{"Desktop.Tray": appfile.YesNo(on)}); err != nil {
				kind, text := explainSave(lang, err)
				s.cardFailed(w, r, "desktop", kind, text)
				return
			}
			s.o.ShowTray(on)
		}
		// The card posts every switch with each save: only a changed one is
		// set, so a tray-only change never rewrites or removes the entry.
		if want := r.PostForm.Has("autostart"); s.o.Autostart != nil && want != s.o.Autostart.On() {
			// The error comes from reg.exe, launchctl's plist or the
			// filesystem, never through i18n: wrapped in a whole sentence
			// it does not stand raw under a German page.
			if err := s.o.Autostart.Set(want); err != nil {
				s.cardFailed(w, r, "desktop", "unwritable",
					i18n.TfIn(lang, "This could not be changed: %v.", strings.TrimSuffix(err.Error(), ".")))
				return
			}
		}
		http.Redirect(w, r, "/settings?done=saved#desktop", http.StatusSeeOther)
	case r.PostFormValue("action") == "notify" && s.o.TestNotify != nil:
		lang := s.ui.NewPage(r, "settings").Lang
		switch err := s.o.TestNotify(); {
		case err == nil:
			http.Redirect(w, r, "/settings?done=notified#desktop", http.StatusSeeOther)
		case errors.Is(err, desktop.ErrNotifyDenied):
			s.cardFailed(w, r, "desktop", "denied",
				i18n.TfIn(lang, "macOS lets no notifications of %s through. Turn them on in System Settings under Notifications.", "pmpwrk"))
		case errors.Is(err, desktop.ErrNotifyTimeout):
			s.cardFailed(w, r, "desktop", "failed",
				i18n.TIn(lang, "The system gave no answer to the test notification within a few seconds."))
		default:
			s.cardFailed(w, r, "desktop", "failed",
				i18n.TfIn(lang, "The notification could not be sent: %v.", firstLine(err.Error())))
		}
	case r.PostFormValue("action") == "quit" && s.o.Quit != nil:
		s.ui.Quit(w, r)
		go s.o.Quit()
	default:
		http.NotFound(w, r)
	}
}
