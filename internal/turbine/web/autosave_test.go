package web

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us3tech/us3/internal/turbine/settings"
)

// desktopFixture has a tray and two system switches, one of them failing
// when asked to.
func desktopFixture(t *testing.T, fail map[string]error) (*fixture, *fakeSystem, func() []bool) {
	t.Helper()
	f := newFixture(t)
	var mu sync.Mutex
	var shown []bool
	f.opts.ShowTray = func(v bool) { mu.Lock(); shown = append(shown, v); mu.Unlock() }
	sys := &fakeSystem{state: SystemState{CanLinks: true, CanAutostart: true}, fail: fail}
	f.opts.System = sys
	f.opts.Quit = func() {}
	f.start()
	return f, sys, func() []bool { mu.Lock(); defer mu.Unlock(); return slices.Clone(shown) }
}

func (s *fakeSystem) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

const visible = `.offsetParent !== null`

// docs/web-design.md §4: a switch is a decision; it applies when it flips.
func TestTheDesktopSwitchesApplyAtOnce(t *testing.T) {
	f, sys, shown := desktopFixture(t, nil)
	b := startBrowser(t)
	b.Open(f.srv.URL + "/settings")
	if b.Truth(`document.querySelector('#desktop button[value="save"]')` + visible) {
		t.Error("the desktop card still shows Save although its switches apply at once")
	}
	if !b.Truth(`document.querySelector('#desktop button[value="quit"]')` + visible) {
		t.Error("Quit is gone with Save")
	}
	// Focused and flipped as the space bar would: the focus has to survive
	// the round trip.
	b.Eval(`(() => { const e = document.querySelector('#desktop input[name="links"]'); e.focus(); e.click() })()`, nil)
	b.WaitFor(`document.querySelector("#desktop [data-status]").dataset.status === "saved"`)
	if got := sys.Calls(); !slices.Equal(got, []string{"links:true"}) {
		t.Errorf("system calls %v, want only links:true", got)
	}
	if got := b.Text(`document.activeElement.name || ""`); got != "links" {
		t.Errorf("focus went to %q after the switch, want links", got)
	}
	trayOn := b.Truth(`document.querySelector('#desktop input[name="tray"]').checked`)
	b.Eval(`document.querySelector("#desktop [data-status]").dataset.status = ""`, nil)
	b.Click(`#desktop input[name="tray"]`)
	b.WaitFor(`document.querySelector("#desktop [data-status]").dataset.status === "saved"`)
	if got := shown(); len(got) == 0 || got[len(got)-1] == trayOn {
		t.Errorf("ShowTray calls %v; the last should be %v", got, !trayOn)
	}
	if !b.Truth(`document.querySelector('#desktop input[name="links"]').checked`) {
		t.Error("the links switch does not show what the system now holds")
	}
}

// A switch the system refuses shows why and springs back to what the system
// holds.
func TestARefusedSwitchSpringsBack(t *testing.T) {
	f, _, _ := desktopFixture(t, map[string]error{"autostart": errors.New("The entry could not be written.")})
	b := startBrowser(t)
	b.Open(f.srv.URL + "/settings")
	b.Click(`#desktop input[name="autostart"]`)
	b.WaitFor(`document.querySelector("#desktop [data-status]").dataset.status === "error"`)
	if got := b.Text(`document.querySelector("#desktop [data-status]").textContent`); !strings.Contains(got, "could not be written") {
		t.Errorf("status %q does not carry the system's reason", got)
	}
	if b.Truth(`document.querySelector('#desktop input[name="autostart"]').checked`) {
		t.Error("the refused switch stays on")
	}
	if b.Text(`document.querySelector("#desktop [data-status]").getAttribute("role")`) != "alert" {
		t.Error("a refusal is not announced as an alert")
	}
	if b.Truth(`document.querySelector('#desktop input[name="autostart"]').disabled`) {
		t.Error("the switch stays disabled after the answer")
	}
}

// The WebDAV switch applies alone: a port typed but not saved stays unsaved.
func TestTheWebDAVSwitchLeavesAnUnsavedPortAlone(t *testing.T) {
	f := newFixture(t)
	before, _ := settings.Load(f.opts.SettingsPath)
	b := startBrowser(t)
	b.Open(f.srv.URL + "/settings")
	if !b.Truth(`document.querySelector('#shares button[type="submit"]')` + visible) {
		t.Error("the shares card lost the button its port still needs")
	}
	b.Fill(`#webport`, "9999")
	b.Click(`#shares input[name="webdav"]`)
	b.WaitFor(`document.querySelector("#shares [data-status]").dataset.status === "saved"`)
	after, _ := settings.Load(f.opts.SettingsPath)
	if after.WebDAV == before.WebDAV {
		t.Error("the WebDAV switch did not apply")
	}
	if after.Port != before.Port {
		t.Errorf("port saved as %d; the typed 9999 was never confirmed", after.Port)
	}
	if got := b.Text(`document.querySelector("#webport").value`); got != "9999" {
		t.Errorf("the typed port became %q", got)
	}
}

// Choosing a language applies it; the page comes back in that language.
func TestChoosingALanguageAppliesIt(t *testing.T) {
	f := newFixture(t)
	b := startBrowser(t)
	b.Open(f.srv.URL + "/settings")
	if b.Truth(`document.querySelector('#language button')` + visible) {
		t.Error("the language card still shows Save")
	}
	b.Navigates(func() {
		b.Eval(`(() => { const s = document.querySelector('#language select'); s.value = "de"; s.dispatchEvent(new Event("change", {bubbles: true})) })()`, nil)
	})
	if got := b.Text(`document.documentElement.lang`); got != "de" {
		t.Errorf("page language %q after choosing Deutsch", got)
	}
	if set, _ := settings.Load(f.opts.SettingsPath); set.Lang != "de" {
		t.Errorf("saved language %q", set.Lang)
	}
}

// From the keyboard an arrow key only moves through the list; the page
// must not reload at the first step.
func TestArrowKeysDoNotReloadTheLanguage(t *testing.T) {
	f := newFixture(t)
	b := startBrowser(t)
	b.Open(f.srv.URL + "/settings")
	b.Eval(`window.__stay = true`, nil)
	b.Eval(`(() => { const s = document.querySelector('#language select'); s.focus();
		s.dispatchEvent(new KeyboardEvent("keydown", {key: "ArrowDown", bubbles: true}));
		s.value = "en"; s.dispatchEvent(new Event("change", {bubbles: true})) })()`, nil)
	time.Sleep(300 * time.Millisecond)
	if !b.Truth(`window.__stay === true`) {
		t.Fatal("an arrow key reloaded the page")
	}
	b.Navigates(func() {
		b.Eval(`document.querySelector('#language select').dispatchEvent(new KeyboardEvent("keydown", {key: "Enter", bubbles: true}))`, nil)
	})
	if set, _ := settings.Load(f.opts.SettingsPath); set.Lang != "en" {
		t.Errorf("saved language %q after Enter, want en", set.Lang)
	}
}
