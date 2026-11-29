package desktop

import "path/filepath"

// AppID is a tool's identity for Windows notifications (docs/release-design.md
// §3.5): ID is the AppUserModelID, Name what the notification shows, Icon the
// PNG it shows beside it.
type AppID struct {
	ID, Name string
	Icon     []byte
}

// aumidKey is per user: registering needs no elevation.
const aumidKey = `HKCU\Software\Classes\AppUserModelId\`

// aumidCommands registers id with the shell. IconUri takes a PNG file, not
// an .ico or an embedded resource (docs/release-design.md §3.5).
func aumidCommands(id AppID, iconPath string) [][]string {
	key := aumidKey + id.ID
	return [][]string{
		{"reg", "add", key, "/v", "DisplayName", "/t", "REG_SZ", "/d", id.Name, "/f"},
		{"reg", "add", key, "/v", "IconUri", "/t", "REG_SZ", "/d", iconPath, "/f"},
	}
}

// NotifyIconPath is where Register puts the PNG: the configuration
// directory, so a moved exe does not leave IconUri pointing at nothing.
func NotifyIconPath(id AppID, dir string) string {
	return filepath.Join(dir, id.Name+"-notify.png")
}
