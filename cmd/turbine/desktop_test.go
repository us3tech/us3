package main

import (
	"bytes"
	"errors"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The link carries a token; the log gets only the event.
func TestALinkEventLogsNoToken(t *testing.T) {
	var buf strings.Builder
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))

	dir := t.TempDir()
	link := "nzblnk:?t=Sintel&h=us3SECRETTOKENabcdef"
	onLink(link, filepath.Join(dir, "library"), filepath.Join(dir, "previous-handler"), &fakeDesktop{})
	if strings.Contains(buf.String(), "us3SECRET") || strings.Contains(buf.String(), "nzblnk:") {
		t.Errorf("log %q carries the link", buf.String())
	}
	if !strings.Contains(buf.String(), "link_received") {
		t.Errorf("log %q, want the link_received event", buf.String())
	}
}

// A broken embed shows as an empty square in the menu bar, not as an
// error anywhere.
func TestTheTrayIconsAreSquarePNGs(t *testing.T) {
	for name, data := range map[string][]byte{"black": trayBlack, "white": trayWhite} {
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if b := img.Bounds(); b.Dx() != 44 || b.Dy() != 44 {
			t.Errorf("%s: %v, want 44×44", name, b)
		}
	}
}

// A turbine open registers the AppUserModelID before its notification, and
// a failed registration still lets the notification through
// (docs/release-design.md §3.5).
func TestOpenRegistersBeforeItNotifies(t *testing.T) {
	d := &fakeDesktop{}
	var order []string
	n := registeringNotifier{System: d, register: func() error {
		order = append(order, "register")
		if len(d.notes) != 0 {
			t.Error("registered after the notification")
		}
		return errors.New("reg failed")
	}}
	if err := n.Notify("turbine", "added"); err != nil {
		t.Fatal(err)
	}
	if len(order) != 1 || len(d.notes) != 1 || d.notes[0] != "added" {
		t.Errorf("register calls %v, notes %q", order, d.notes)
	}
}

func TestTheNotificationIconIsTheAppIcon(t *testing.T) {
	want, err := os.ReadFile("../../build/desktop/turbine/app-256.png")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(appIcon, want) {
		t.Error("cmd/turbine/icons/app-256.png differs from build/desktop/turbine/app-256.png; run make icons")
	}
	if appID.ID != "us3.turbine" || appID.Name != "turbine" {
		t.Errorf("appID %+v", appID)
	}
}
