package desktop

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/us3tech/us3/internal/shared/appfile"
)

var procSetAppID = windows.NewLazySystemDLL("shell32.dll").NewProc("SetCurrentProcessExplicitAppUserModelID")

// Register writes the notification icon into dir, registers id under HKCU
// and makes it this process' AppUserModelID, so the tray's notifications
// carry the tool's name and icon (docs/release-design.md §3.5). It runs at
// every desktop start: cheap, and it rewrites what a user may have removed.
// The process keeps Windows' default identity when the registration fails —
// an unregistered explicit ID would show no name at all.
func Register(id AppID, dir string) error {
	path := NotifyIconPath(id, dir)
	if err := appfile.WriteAtomic(path, id.Icon); err != nil {
		return err
	}
	for _, c := range aumidCommands(id, path) {
		if _, err := Run(c[0], c[1:]...); err != nil {
			return err
		}
	}
	return setProcessAppID(id.ID)
}

// setProcessAppID has to run before the process shows any window, the tray
// icon included.
func setProcessAppID(id string) error {
	p, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return err
	}
	if err := procSetAppID.Find(); err != nil {
		return err
	}
	if hr, _, _ := procSetAppID.Call(uintptr(unsafe.Pointer(p))); hr != 0 {
		return fmt.Errorf("SetCurrentProcessExplicitAppUserModelID: HRESULT %#x", uint32(hr))
	}
	return nil
}
