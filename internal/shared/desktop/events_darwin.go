package desktop

import "log/slog"

const (
	kInternetEventClass = 0x4755524C // 'GURL'
	kAEGetURL           = 0x4755524C // 'GURL'
	keyDirectObject     = 0x2D2D2D2D // '----'
)

// AppKit holds both unretained; the +1 from alloc/init, never released,
// keeps them alive for the process. The variables only name them.
var listener, appDelegate uintptr

// Listen registers the app delegate, the link handler when e.Link is set
// and the notification delegate when e.Click is set. It must run
// before NewTray: systray finishes the launch there, and an event without
// a handler is lost. Apple Event handlers for 'oapp' and 'rapp' never fire
// — AppKit takes those two and tells only the delegate
// (docs/desktop-design.md §3.2, docs/spike-systray.md).
func Listen(e Events) error {
	if err := loadObjC(); err != nil {
		return err
	}
	if e.Link != nil {
		cls, err := newClass("US3LinkListener", map[string]method{
			"handleGetURL:withReplyEvent:": {"v@:@@", func(self, _cmd, event, reply uintptr) uintptr {
				desc := send(event, "paramDescriptorForKeyword:", keyDirectObject)
				link := goString(send(send(desc, "stringValue"), "UTF8String"))
				go e.Link(link)
				return 0
			}},
		})
		if err != nil {
			return err
		}
		listener = send(send(cls, "alloc"), "init")
		mgr := send(class("NSAppleEventManager"), "sharedAppleEventManager")
		send(mgr, "setEventHandler:andSelector:forEventClass:andEventID:",
			listener, sel("handleGetURL:withReplyEvent:"), kInternetEventClass, kAEGetURL)
	}

	del, err := newClass("US3AppDelegate", map[string]method{
		"applicationDidFinishLaunching:": {"v@:@", func(self, _cmd, note uintptr) uintptr {
			v := send(send(note, "userInfo"), "objectForKey:", nsString("NSApplicationLaunchIsDefaultLaunchKey"))
			// A missing key counts as a plain start: better a browser
			// window too many than none after a double click.
			isDefault := v == 0 || send(v, "boolValue")&0xff != 0
			go e.Launched(isDefault)
			return 0
		}},
		"applicationShouldHandleReopen:hasVisibleWindows:": {"c@:@c", func(self, _cmd, app, visible uintptr) uintptr {
			go e.Reopened()
			return 0
		}},
	})
	if err != nil {
		return err
	}
	appDelegate = send(send(del, "alloc"), "init")
	send(send(class("NSApplication"), "sharedApplication"), "setDelegate:", appDelegate)
	if e.Click != nil {
		// The app runs on without it: notifications fall back to osascript.
		if err := listenNotifications(e.Click); err != nil {
			slog.Warn("notify_delegate_failed", "err", err)
		}
	}
	return nil
}
