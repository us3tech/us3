package desktop

import (
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

const (
	unAuthorizationAlertSound = 1<<2 | 1<<1 // UNAuthorizationOptionAlert | Sound
	unPresentBannerListSound  = 16 | 8 | 2  // UNNotificationPresentationOption Banner | List | Sound
	notifyWait                = 2 * time.Second
)

// authSignature is clang's encoding of void (^)(BOOL, NSError *): BOOL is
// bool on arm64 and signed char on amd64.
var authSignature = func() string {
	if runtime.GOARCH == "arm64" {
		return `v20@?0B8@"NSError"12`
	}
	return `v20@?0c8@"NSError"12`
}()

type authResult struct {
	granted bool
	err     error
}

// The completion handlers run on dispatch threads: they only hand their
// result over, never block and never touch AppKit. One global block per
// purpose carries no context, so postNative keeps one request in flight
// (notifyMu) and drains what an earlier, timed-out request left behind.
var (
	// notifyCenter is set by Listen once the delegate is in place; only
	// Listen calls currentNotificationCenter, which raises outside a bundle.
	notifyCenter   atomic.Uintptr
	notifyDelegate uintptr
	notifyMu       sync.Mutex
	notifySeq      atomic.Uint64

	settingsCh = make(chan int, 1)
	authCh     = make(chan authResult, 1)
	addCh      = make(chan error, 1)

	settingsBlock = newGlobalBlock(`v16@?0@"UNNotificationSettings"8`, func(_, settings uintptr) uintptr {
		offer(settingsCh, int(send(settings, "authorizationStatus")))
		return 0
	})
	authBlock = newGlobalBlock(authSignature, func(_, granted, nserr uintptr) uintptr {
		offer(authCh, authResult{granted&0xff != 0, nsError(nserr)})
		return 0
	})
	// Listen's request has nobody waiting: its block only logs. A denial
	// is said at the first post (notify_denied).
	startupAuthBlock = newGlobalBlock(authSignature, func(_, granted, nserr uintptr) uintptr {
		if err := nsError(nserr); err != nil {
			slog.Warn("notify_failed", "err", err)
		}
		return 0
	})
	addBlock = newGlobalBlock(`v16@?0@"NSError"8`, func(_, nserr uintptr) uintptr {
		offer(addCh, nsError(nserr))
		return 0
	})
)

func nativeReady() bool { return notifyCenter.Load() != 0 }

// listenNotifications sets the centre's delegate before the launch ends, so
// a click that starts the app cold is not lost, and asks for permission
// without waiting (docs/notifications-design.md §4.2, §4.4).
func listenNotifications(click func(url string)) error {
	if err := loadUN(); err != nil {
		return err
	}
	cls, err := newClass("US3NotificationDelegate", map[string]method{
		"userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:": {"v@:@@@?", func(self, _cmd, center, response, handler uintptr) uintptr {
			content := send(send(send(response, "notification"), "request"), "content")
			if v := send(send(content, "userInfo"), "objectForKey:", nsString("url")); v != 0 {
				if url := goString(send(v, "UTF8String")); url != "" {
					go click(url)
				}
			}
			callBlock(handler)
			return 0
		}},
		"userNotificationCenter:willPresentNotification:withCompletionHandler:": {"v@:@@@?", func(self, _cmd, center, notification, handler uintptr) uintptr {
			callBlock(handler, unPresentBannerListSound)
			return 0
		}},
	}, "UNUserNotificationCenterDelegate")
	if err != nil {
		return err
	}
	notifyDelegate = send(send(cls, "alloc"), "init")
	// currentNotificationCenter raises without a bundle identifier, and an
	// ObjC exception kills the process.
	if send(class("NSBundle"), "mainBundle") == 0 || send(send(class("NSBundle"), "mainBundle"), "bundleIdentifier") == 0 {
		return errors.New("the main bundle has no identifier")
	}
	c := send(class("UNUserNotificationCenter"), "currentNotificationCenter")
	send(c, "setDelegate:", notifyDelegate)
	send(c, "requestAuthorizationWithOptions:completionHandler:", unAuthorizationAlertSound, blockAddr(startupAuthBlock))
	notifyCenter.Store(c)
	return nil
}

// postNative posts one notification and reports what became of it:
// ErrNotifyDenied, the framework's error, or nil (§4.1, §4.3).
func postNative(title, msg, url string) (err error) {
	c := notifyCenter.Load()
	if c == 0 {
		return ErrUnsupported
	}
	notifyMu.Lock()
	defer notifyMu.Unlock()
	withAutoreleasePool(func() { err = postLocked(c, title, msg, url) })
	return err
}

func postLocked(c uintptr, title, msg, url string) error {
	drain(settingsCh)
	send(c, "getNotificationSettingsWithCompletionHandler:", blockAddr(settingsBlock))
	status, err := await(settingsCh)
	if err != nil {
		return err
	}
	switch decide(status) {
	case notifyDrop:
		return ErrNotifyDenied
	case notifyAsk:
		drain(authCh)
		send(c, "requestAuthorizationWithOptions:completionHandler:", unAuthorizationAlertSound, blockAddr(authBlock))
		r, err := await(authCh)
		switch {
		case err != nil:
			return err
		case r.err != nil:
			return r.err
		case !r.granted:
			return ErrNotifyDenied
		}
	}

	content := send(send(class("UNMutableNotificationContent"), "alloc"), "init")
	send(content, "setTitle:", nsString(title))
	send(content, "setBody:", nsString(msg))
	send(content, "setSound:", send(class("UNNotificationSound"), "defaultSound"))
	if url != "" {
		send(content, "setUserInfo:", send(class("NSDictionary"), "dictionaryWithObject:forKey:", nsString(url), nsString("url")))
	}
	id := fmt.Sprintf("us3-%d", notifySeq.Add(1))
	req := send(class("UNNotificationRequest"), "requestWithIdentifier:content:trigger:", nsString(id), content, 0)
	send(content, "release") // the request holds its own copy

	drain(addCh)
	send(c, "addNotificationRequest:withCompletionHandler:", req, blockAddr(addBlock))
	addErr, err := await(addCh)
	if err != nil {
		return err
	}
	return addErr
}

// nsError copies an NSError while the handler still holds it.
func nsError(p uintptr) error {
	if p == 0 {
		return nil
	}
	desc := goString(send(send(p, "localizedDescription"), "UTF8String"))
	domain := goString(send(send(p, "domain"), "UTF8String"))
	return fmt.Errorf("%s (%s %d)", desc, domain, int(send(p, "code")))
}

func blockAddr(b *block) uintptr { return uintptr(unsafe.Pointer(b)) }

func offer[T any](ch chan T, v T) {
	select {
	case ch <- v:
	default:
	}
}

func drain[T any](ch chan T) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func await[T any](ch chan T) (T, error) {
	select {
	case v := <-ch:
		return v, nil
	case <-time.After(notifyWait):
		var zero T
		return zero, ErrNotifyTimeout
	}
}
