package desktop

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

const mbIconError = 0x10

func Alert(title, msg string) error {
	t, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return err
	}
	m, err := windows.UTF16PtrFromString(msg)
	if err != nil {
		return err
	}
	windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW").
		Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbIconError)
	return nil
}
