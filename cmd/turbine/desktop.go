package main

import (
	_ "embed"
	"io"
	"log/slog"

	"github.com/us3tech/us3/internal/shared/desktop"
	"github.com/us3tech/us3/internal/turbine/handler"
)

// The tray icon is turbine's wheel. Regenerate from
// internal/turbine/web/assets/static/icon.svg with (`brew install librsvg`
// first — ImageMagick's own SVG coder, and its `-density`/dpi path even with
// rsvg-convert installed, renders this icon blank):
//
//	rsvg-convert -w 176 -h 176 -o /tmp/render176.png internal/turbine/web/assets/static/icon.svg
//	magick /tmp/render176.png -resize 44x44 -fill black -colorize 100 cmd/turbine/icons/tray-black.png
//	magick cmd/turbine/icons/tray-black.png -channel RGB -negate +channel cmd/turbine/icons/tray-white.png
//
//go:embed icons/tray-black.png
var trayBlack []byte

//go:embed icons/tray-white.png
var trayWhite []byte

// appIcon is build/desktop/turbine/app-256.png, which make icons copies
// here: the icon of turbine's Windows notifications
// (docs/release-design.md §3.5).
//
//go:embed icons/app-256.png
var appIcon []byte

var appID = desktop.AppID{ID: handler.AppID, Name: "turbine", Icon: appIcon}

// registeringNotifier registers turbine's AppUserModelID before the
// notification of a turbine open: a link click may come without turbine
// ever having run in desktop mode, and a toast needs a registered sender
// (docs/release-design.md §3.5).
type registeringNotifier struct {
	handler.System
	register func() error
}

func (n registeringNotifier) Notify(title, msg string) error {
	if err := n.register(); err != nil {
		slog.Warn("aumid_register_failed", "err", err)
	}
	return n.System.Notify(title, msg)
}

// onLink takes a link macOS handed the running app (docs/desktop-design.md
// §3.2): the same path as turbine open, in process. The link carries a
// token, so the log gets the event only.
func onLink(raw, libPath, prevPath string, sys handler.System) {
	slog.Info("link_received")
	openLink(raw, libPath, prevPath, sys, io.Discard)
}

// trayNotifier shows notifications through the tray, under turbine's own
// name on macOS rather than Script Editor's (docs/desktop-design.md §3.3).
type trayNotifier struct {
	handler.System
	tray *desktop.Tray
}

func (n trayNotifier) Notify(title, msg string) error {
	n.tray.Notify(title, msg)
	return nil
}
