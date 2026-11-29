package web

import (
	"errors"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// save writes changes to pmpwrk.conf and puts the result in force; held
// whole under saveMu, so two saves never publish over each other
// (docs/pumpwerk-ui-design.md §3). Values equal to the ones in force are
// dropped first: an unchanged card writes nothing.
func (s *Server) save(changes map[string]string) (*config.Config, error) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	return s.saveLocked(changes)
}

func (s *Server) saveLocked(changes map[string]string) (*config.Config, error) {
	cur := s.d.Config()
	changed := map[string]string{}
	for k, v := range changes {
		if cur.Value(k) != v {
			changed[k] = v
		}
	}
	if len(changed) == 0 {
		return &cur, nil
	}
	next, err := config.Save(&cur, changed)
	if err != nil {
		return nil, err
	}
	s.d.Apply(*next)
	return next, nil
}

// explainSave words a refused save for the card that tried it, in the
// viewer's language; kind is for tests (data-error).
func explainSave(lang string, err error) (kind, text string) {
	var inv *config.Invalid
	switch {
	case errors.Is(err, config.ErrHandEdited):
		return "handedit", i18n.TIn(lang, "pmpwrk.conf was changed by hand — restart pmpwrk to use it.")
	case errors.As(err, &inv):
		return "invalid", invalidText(lang, inv)
	}
	return "unwritable", i18n.TfIn(lang, "The settings could not be saved: %v.", err)
}

// invalidText words a refused value with its field's label as subject.
func invalidText(lang string, inv *config.Invalid) string {
	return inv.Text(lang, label(lang, inv.Key))
}

// label is a key's name on the page — the subject of every sentence
// about it.
func label(lang, key string) string {
	switch key {
	case "Server.PostHost":
		return i18n.TIn(lang, "Post host")
	case "Server.ReadHost":
		return i18n.TIn(lang, "Read host")
	case "Server.Port", "Second.Port":
		return i18n.TIn(lang, "Port")
	case "Server.Connections", "Second.Connections":
		return i18n.TIn(lang, "Connections")
	case "Server.User", "Server.Access", "Second.User", "Second.Access":
		return i18n.TIn(lang, "User name")
	case "Server.Pass", "Second.Pass":
		return i18n.TIn(lang, "Password")
	case "Second.Check":
		return i18n.TIn(lang, "Check every upload at a second provider")
	case "Second.Host":
		return i18n.TIn(lang, "Host")
	case "Second.GraceHours":
		return i18n.TIn(lang, "Grace period in hours")
	case "Upload.Group":
		return i18n.TIn(lang, "Newsgroup")
	case "MainDir":
		return i18n.TIn(lang, "Main directory")
	case "InDir":
		return i18n.TIn(lang, "Source directory")
	case "DoneDir":
		return i18n.TIn(lang, "Done directory")
	case "Watch.SettleSeconds":
		return i18n.TIn(lang, "Settle time in seconds")
	case "Watch.Mode":
		return i18n.TIn(lang, "Mode")
	case "Aftercare.IntervalHours":
		return i18n.TIn(lang, "Check every n hours")
	case "Aftercare.MaxReposts":
		return i18n.TIn(lang, "Reposts per upload at most")
	case "Api.Token":
		return i18n.TIn(lang, "API token")
	case "Web.Password":
		return i18n.TIn(lang, "Password")
	case "Web.Language":
		return i18n.TIn(lang, "Language")
	}
	return key
}
