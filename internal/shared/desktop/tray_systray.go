//go:build darwin || linux || windows

package desktop

import (
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/gogpu/systray"
)

type Tray struct {
	t       *systray.SystemTray
	black   []byte
	removed atomic.Bool
	visible atomic.Bool
	appID   atomic.Pointer[string]
	status  *systray.MenuItem // nil without a status line
	toggle  *systray.MenuItem
}

// NewTray creates the icon; hidden when visible is false. On macOS this
// finishes the app's launch, so Listen must come first (§3.2). Without a
// tray host Run still blocks until Remove: systray logs a warning for
// Linux without StatusNotifierWatcher, NewTray one for Linux without a
// session bus (DSM, systemd).
func NewTray(icon Icon, m Menu, visible bool) *Tray {
	if runtime.GOOS == "linux" && noSessionBus(os.Getenv, fileExists) {
		slog.Warn("tray_no_session_bus")
	}
	menu := systray.NewMenu()
	var status, toggle *systray.MenuItem
	if m.Status != "" {
		status = menu.Add(m.Status, nil)
		status.SetDisabled(true)
		toggle = menu.Add(m.Toggle, m.OnToggle)
		menu.AddSeparator()
	}
	menu.Add(m.Open, m.OnOpen)
	menu.AddSeparator()
	menu.Add(m.Quit, m.OnQuit)

	t := systray.New().SetAppName(icon.Name).SetTooltip(icon.Name).SetMenu(menu)
	t.OnClick(m.OnOpen).OnDoubleClick(m.OnOpen)
	switch runtime.GOOS {
	case "darwin":
		t.SetTemplateIcon(icon.Black)
	case "windows":
		t.SetIcon(icon.Black).SetDarkModeIcon(icon.White)
	default:
		// GNOME's top bar is dark whatever the theme; KDE's light panel
		// is the exception, checked by hand (docs/desktop-design.md §6).
		t.SetIcon(icon.White)
	}
	tr := &Tray{t: t, black: icon.Black, status: status, toggle: toggle}
	tr.show(visible)
	return tr
}

// SetVisible is safe from any goroutine: on macOS it runs on the main
// thread, where AppKit wants it.
func (t *Tray) SetVisible(v bool) {
	onMainThread(func() {
		if !t.removed.Load() {
			t.show(v)
		}
	})
}

// SetStatus sets the status line and the tooltip. Safe from any goroutine;
// systray does not promise the main thread for the tooltip, so it hops there
// like SetVisible.
func (t *Tray) SetStatus(text string) {
	if t.status == nil {
		return
	}
	onMainThread(func() {
		if !t.removed.Load() {
			t.status.SetLabel(text)
			t.t.SetTooltip(text)
		}
	})
}

// SetToggle relabels the toggle; safe from any goroutine.
func (t *Tray) SetToggle(label string) {
	if t.toggle == nil {
		return
	}
	onMainThread(func() {
		if !t.removed.Load() {
			t.toggle.SetLabel(label)
		}
	})
}

func (t *Tray) show(v bool) {
	t.visible.Store(v)
	if !v {
		t.t.Hide()
		return
	}
	t.t.Show()
	if runtime.GOOS == "darwin" {
		// systray's Show restores the icon as a plain image: black on a
		// dark menu bar.
		t.t.SetTemplateIcon(t.black)
	}
}

// SetAppID names the AppUserModelID Register registered, for a toast when
// the icon is hidden. Safe from any goroutine.
func (t *Tray) SetAppID(id AppID) { t.appID.Store(&id.ID) }

// Notify returns at once and is safe from any goroutine.
func (t *Tray) Notify(title, msg string) { t.NotifyPage(title, msg, "") }

// NotifyPage is Notify with the page a click opens, a full address or "".
// Only macOS' native path carries it (docs/notifications-design.md §4.4).
func (t *Tray) NotifyPage(title, msg, page string) { logNotify(t.deliver(title, msg, page, false)) }

// CanNotify reports whether the tray can send a test notification.
func (t *Tray) CanNotify() bool { return true }

// TestNotify waits for what can be known: the native path's answer, the
// toast's error. A balloon and osascript report nothing once sent.
func (t *Tray) TestNotify(title, msg, page string) error { return t.deliver(title, msg, page, true) }

func (t *Tray) deliver(title, msg, page string, wait bool) error {
	appID := ""
	if p := t.appID.Load(); p != nil {
		appID = *p
	}
	switch pathFor(runtime.GOOS, t.visible.Load(), appID, nativeReady()) {
	case viaNative:
		return inTurn(wait, func() error { return postNative(title, msg, page) })
	case viaOsascript:
		// NSUserNotification, which systray uses, is deprecated and silent on
		// current macOS; osascript delivers.
		argv := osascriptNotify(title, msg)
		cmd := exec.Command(argv[0], argv[1:]...)
		if err := cmd.Start(); err != nil {
			return err
		}
		go cmd.Wait()
	case viaToast:
		return inTurn(wait, func() error { return Toast(appID, title, msg) })
	default:
		t.t.ShowNotification(title, msg)
	}
	return nil
}

// inTurn runs f now when wait is set, else on a goroutine that logs its error.
func inTurn(wait bool, f func() error) error {
	if wait {
		return f()
	}
	go func() { logNotify(f()) }()
	return nil
}

var deniedOnce sync.Once

// logNotify: a denial is the user's setting, said once per process (§4.1).
func logNotify(err error) {
	switch {
	case err == nil:
	case errors.Is(err, ErrNotifyDenied):
		deniedOnce.Do(func() { slog.Warn("notify_denied") })
	default:
		slog.Warn("notify_failed", "err", err)
	}
}

// Run pumps the platform's event loop on the calling thread — on macOS it
// must be the main thread (the app must lock it in an init function).
func (t *Tray) Run() error { return t.t.Run() }

// Remove takes the icon down and makes Run return. Safe from any goroutine.
func (t *Tray) Remove() {
	t.removed.Store(true)
	t.t.Remove()
}
