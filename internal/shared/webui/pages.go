package webui

import (
	"net/http"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/webui/auth"
)

// Protection is the card's data: the app's sentence on what the password
// protects (docs/shared-webui-design.md §3).
type Protection struct {
	Protected bool
	Note      string // translated
}

type Computer struct {
	Show      bool // the card appears at all
	CanTray   bool
	Tray      bool
	CanQuit   bool
	CanNotify bool     // a button sends a test notification
	Switches  []Switch // the app's own, in order
}

type Switch struct {
	Name  string // the form field
	Label string // translated
	Note  string // translated; shown under the switch
	On    bool
}

// Saves reports whether the card holds a switch for its Save button to
// apply.
func (c Computer) Saves() bool { return c.CanTray || len(c.Switches) > 0 }

func (u *UI) LoginPage(w http.ResponseWriter, r *http.Request) {
	p := u.NewPage(r, "")
	p.Data = auth.Inside(r.URL.Query().Get("next"))
	u.Render(w, http.StatusOK, "ui-login", p)
}

// LoginFailed is auth.Config.LoginFailed: the form again, with its next.
func (u *UI) LoginFailed(w http.ResponseWriter, r *http.Request, next string) {
	p := u.NewPage(r, "")
	p.Error, p.ErrorKind, p.Data = i18n.TIn(p.Lang, "Wrong password."), "password", next
	u.Render(w, http.StatusUnauthorized, "ui-login", p)
}
