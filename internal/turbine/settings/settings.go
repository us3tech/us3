// Package settings is what turbine serve keeps between runs beside the
// access file: the interface's port and password, the mount folder, WebDAV
// on or off, the language (docs/web-design.md §2.2). The news server stays
// in the access file that turbine dav and turbine mount read as well.
package settings

import (
	"errors"
	"strconv"

	"github.com/us3tech/us3/internal/shared/appfile"
	"github.com/us3tech/us3/internal/shared/i18n"
)

type Settings struct {
	Port     int    // of the interface; takes effect after a restart
	Mount    string // Linux only; empty for no mount
	WebDAV   bool
	Lang     string // "en" or "de"; empty lets the browser decide
	Password string // argon2id, encoded; empty for no protection
	Tray     bool   // show the tray icon in desktop mode (docs/desktop-design.md §2.1)
}

func Default() Settings { return Settings{Port: 8765, WebDAV: true, Tray: true} }

// Load starts from the defaults, so a key left out keeps its default. A
// missing file is the defaults.
func Load(path string) (Settings, error) {
	s := Default()
	pairs, readErr := appfile.Read(path)
	for _, p := range pairs {
		var err error
		switch p.Key {
		case "Port":
			s.Port, err = p.Port()
		case "Mount":
			s.Mount = p.Value
		case "WebDAV":
			s.WebDAV, err = p.Bool()
		case "Tray":
			s.Tray, err = p.Bool()
		case "Language":
			if p.Value != "en" && p.Value != "de" && p.Value != "" {
				err = appfile.Problem{Line: p.Line, Err: errors.New(i18n.Tf("%s wants en or de, got %q", p.Key, p.Value))}
			}
			s.Lang = p.Value
		case "Password":
			s.Password = p.Value
		default:
			err = p.Unknown()
		}
		if err != nil {
			return s, err
		}
	}
	return s, readErr
}

// Save writes every key, so the file shows what can be set.
func Save(path string, s Settings) error {
	return appfile.Write(path, "turbine serve: settings. Changed from the interface; editable by hand.", []appfile.Pair{
		{Key: "Port", Value: strconv.Itoa(s.Port)},
		{Key: "Mount", Value: s.Mount},
		{Key: "WebDAV", Value: appfile.YesNo(s.WebDAV)},
		{Key: "Language", Value: s.Lang},
		{Key: "Password", Value: s.Password},
		{Key: "Tray", Value: appfile.YesNo(s.Tray)},
	})
}
