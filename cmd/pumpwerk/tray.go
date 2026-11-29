package main

import (
	"context"
	_ "embed"
	"log/slog"
	"net/url"
	"path/filepath"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/config"
	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/shared/desktop"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// The tray icon is the PMPWRK lettering of the page's icon, as a one-colour
// mark: the white letters and bars become the opaque part, the black tile
// the transparent one (the tile itself, colourised as it stands, would be a
// solid square). Regenerate from internal/pumpwerk/web/assets/static/icon.svg
// with (`brew install librsvg` first; ImageMagick's own SVG coder renders it
// blank):
//
//	rsvg-convert -w 176 -h 176 -o /tmp/render176.png internal/pumpwerk/web/assets/static/icon.svg
//	magick /tmp/render176.png -background black -alpha remove -colorspace Gray -level 15%,50% -resize 44x44 /tmp/mask.png
//	magick -size 44x44 xc:black /tmp/mask.png -alpha off -compose CopyOpacity -composite cmd/pumpwerk/icons/tray-black.png
//	magick cmd/pumpwerk/icons/tray-black.png -channel RGB -negate +channel cmd/pumpwerk/icons/tray-white.png
//
//go:embed icons/tray-black.png
var trayBlack []byte

//go:embed icons/tray-white.png
var trayWhite []byte

// appIcon is build/desktop/pmpwrk/app-256.png, which make icons copies here:
// the icon of pmpwrk's Windows notifications (docs/release-design.md §3.5).
//
//go:embed icons/app-256.png
var appIcon []byte

var appID = desktop.AppID{ID: "us3.pmpwrk", Name: "pmpwrk", Icon: appIcon}

// trayView is the part of *desktop.Tray the logic drives.
type trayView interface {
	SetStatus(text string)
	SetToggle(label string)
	Notify(title, msg string)
	NotifyPage(title, msg, page string)
}

// trayService is the part of *daemon.Service the logic reads and switches,
// small so it can be tested without a daemon.
type trayService interface {
	Status() daemon.Status
	Changed() <-chan struct{}
	Config() config.Config
	Pause() error
	Continue() error
	Paused() (bool, time.Time)
}

// trayLang is the language the page uses: the configured one, else the
// environment's.
func trayLang(c config.Config) string {
	if c.Web.Language != "" {
		return c.Web.Language
	}
	return i18n.Lang()
}

// notifyRed tells the tray of the uploads that turned red in one event or
// round: one notification, whatever their number (docs/pumpwerk-aftercare-design.md §4),
// opening the aftercare page; base is the page address without a trailing slash.
func notifyRed(v trayView, lang, base string, ns []daemon.Notice) {
	switch len(ns) {
	case 0:
	case 1:
		v.NotifyPage("pmpwrk", i18n.TfIn(lang, "%s needs you — %s", ns[0].Name, ns[0].Sentence), base+"/aftercare/"+url.PathEscape(ns[0].ID))
	default:
		v.NotifyPage("pmpwrk", i18n.TfIn(lang, "%d uploads need you.", len(ns)), base+"/aftercare")
	}
}

func percent(posted, total int) int {
	if total <= 0 {
		return 0
	}
	return posted * 100 / total
}

// trayStatus words the menu's status line and the toggle's label; the states
// are the header strip's (docs/pumpwerk-tray-design.md §1).
func trayStatus(lang string, st daemon.Status, loc *time.Location) (status, toggle string) {
	name, pct, held := "", 0, false
	switch {
	case st.Current != nil:
		name, pct, held = filepath.Base(st.Current.Source), percent(st.Posted, st.Total), true
	case st.Repost != nil:
		name, pct, held = st.Repost.Name, percent(st.Repost.Posted, st.Repost.Total), true
	}
	switch {
	case st.Paused:
		since := st.PausedSince.In(loc).Format("15:04")
		if held {
			status = i18n.TfIn(lang, "Paused since %s · %s at %d %%", since, name, pct)
		} else {
			status = i18n.TfIn(lang, "Paused since %s", since)
		}
		return status, i18n.TIn(lang, "Continue")
	case st.Current != nil:
		status = i18n.TfIn(lang, "Uploading · %s · %d %%", name, pct)
	case st.Repost != nil:
		status = i18n.TfIn(lang, "Reposting · %s", name)
	default:
		status = i18n.TIn(lang, "Ready")
	}
	return status, i18n.TIn(lang, "Pause")
}

// toggle pauses or continues, as the daemon stands. A pause file that cannot
// be written still leaves the state switched, so the line shows the truth and
// the notification tells the rest.
func toggle(d trayService, v trayView) {
	lang := trayLang(d.Config())
	if paused, _ := d.Paused(); paused {
		if err := d.Continue(); err != nil {
			slog.Warn("tray_continue_failed", "err", err)
			v.Notify("pmpwrk", i18n.TIn(lang, "The upload goes on, but the saved pause could not be removed; a restart would pause again."))
		}
		return
	}
	if err := d.Pause(); err != nil {
		slog.Warn("tray_pause_failed", "err", err)
		v.Notify("pmpwrk", i18n.TIn(lang, "The pause holds, but it could not be saved; a restart would forget it."))
	}
}

// watchTray keeps the menu current until ctx ends. Changed only marks the
// state dirty; each tick redraws when it is, or while an upload or repost
// runs, whose percentages report no change (docs/pumpwerk-tray-design.md §1).
// Only a text that differs from the last one is written.
func watchTray(ctx context.Context, v trayView, d trayService, tick <-chan time.Time, loc *time.Location) {
	changed := d.Changed() // before the first draw, or a change in between goes unseen
	var lastStatus, lastToggle string
	running := false
	draw := func() {
		st := d.Status()
		running = st.Current != nil || st.Repost != nil
		s, g := trayStatus(trayLang(d.Config()), st, loc)
		if s != lastStatus {
			v.SetStatus(s)
			lastStatus = s
		}
		if g != lastToggle {
			v.SetToggle(g)
			lastToggle = g
		}
	}
	draw()
	dirty := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-changed:
			changed = d.Changed()
			dirty = true
		case <-tick:
			if dirty || running {
				dirty = false
				draw()
			}
		}
	}
}
