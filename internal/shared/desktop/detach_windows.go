package desktop

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var kernel32 = windows.NewLazySystemDLL("kernel32.dll")

// Detach reports a start without a terminal (docs/desktop-design.md §2.4).
// Windows 11 24H2 and later give an Explorer start no console at all,
// thanks to the manifest's consoleAllocationPolicy. Before 24H2 Explorer
// makes a console just for us — we are then alone on it — and we give it
// up, after a brief flash.
func Detach() bool {
	if w, _, _ := kernel32.NewProc("GetConsoleWindow").Call(); w == 0 {
		return true
	}
	var ids [2]uint32
	n, _, _ := kernel32.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
	if n != 1 {
		return false
	}
	kernel32.NewProc("FreeConsole").Call()
	return true
}
