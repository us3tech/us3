package desktop

import "errors"

// ErrNotifyTimeout: the system did not answer a test notification in time.
// English like ErrUnsupported; a page that shows it translates it itself.
var ErrNotifyTimeout = errors.New("the system gave no answer to the notification in time")

// ErrNotifyDenied: macOS will not show this app's notifications. English
// like ErrUnsupported; a page that shows it translates it itself.
var ErrNotifyDenied = errors.New("notifications are turned off for this app in System Settings")

type notifyAction int

const (
	notifyPost notifyAction = iota
	notifyAsk
	notifyDrop
)

// decide maps UNAuthorizationStatus to what a notification does
// (docs/notifications-design.md §4.1). An unknown status posts nothing.
func decide(status int) notifyAction {
	switch status {
	case 0: // notDetermined
		return notifyAsk
	case 2, 3, 4: // authorized, provisional, ephemeral
		return notifyPost
	}
	return notifyDrop
}
