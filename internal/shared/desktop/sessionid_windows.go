package desktop

import "golang.org/x/sys/windows"

// interactiveSession is false in session 0, where services and SSH logins
// live: they have no desktop to show a tray on.
func interactiveSession() bool {
	var id uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &id); err != nil {
		return false
	}
	return id != 0
}
