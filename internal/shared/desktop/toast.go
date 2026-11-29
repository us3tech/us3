package desktop

import (
	"encoding/base64"
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

// ToastScript is a PowerShell script that shows a toast under appID, which
// Register must have registered: a toast needs a registered sender
// (docs/release-design.md §3.5).
func ToastScript(appID, title, message string) string {
	return strings.Join([]string{
		"[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null",
		"$t = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)",
		"$n = $t.GetElementsByTagName('text')",
		"$n.Item(0).AppendChild($t.CreateTextNode(" + PSQuote(title) + ")) > $null",
		"$n.Item(1).AppendChild($t.CreateTextNode(" + PSQuote(message) + ")) > $null",
		"[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier(" + PSQuote(appID) + ").Show([Windows.UI.Notifications.ToastNotification]::new($t))",
	}, "\n")
}

// Toast shows a toast under appID; powershell runs without a window of its
// own, so nothing flashes.
func Toast(appID, title, message string) error {
	_, err := Run("powershell", "-NoProfile", "-NonInteractive", "-EncodedCommand", EncodePS(ToastScript(appID, title, message)))
	return err
}

// PSQuote makes a single-quoted PowerShell string. PowerShell also treats
// the typographic single quotes as quotes, so they are doubled as well.
func PSQuote(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		if strings.ContainsRune("'‘’‚‛", r) {
			b.WriteRune(r)
		}
		b.WriteRune(r)
	}
	b.WriteByte('\'')
	return b.String()
}

// EncodePS is what -EncodedCommand expects: UTF-16LE, base64.
func EncodePS(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	return base64.StdEncoding.EncodeToString(b)
}

type notifyPath int

const (
	viaSystray notifyPath = iota
	viaOsascript
	viaToast
	viaNative
)

// pathFor picks how the tray notifies. On Windows systray's balloon goes
// out under the process' AppUserModelID, set by Register — chosen over a
// toast per notification because it starts no PowerShell
// (docs/release-design.md §3.5). A hidden icon shows no balloon, so a
// registered tool sends a toast then. On macOS native means Listen has set
// the notification delegate, which it does only inside a bundle
// (docs/notifications-design.md §4.1).
func pathFor(goos string, visible bool, appID string, native bool) notifyPath {
	switch {
	case goos == "darwin" && native:
		return viaNative
	case goos == "darwin":
		return viaOsascript
	case goos == "windows" && !visible && appID != "":
		return viaToast
	}
	return viaSystray
}
