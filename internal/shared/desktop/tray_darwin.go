package desktop

import (
	"log/slog"
	"sync"
)

// systray v0.3.0 shows and hides the status item on the calling thread;
// AppKit off the main thread can abort the process. This queue takes
// SetVisible there the way systray takes its own menu updates:
// performSelectorOnMainThread, without waiting — the caller is an HTTP
// handler, and before Run nothing would serve a wait.
var mainQueue struct {
	once   sync.Once
	err    error
	target uintptr
	mu     sync.Mutex
	fs     []func()
}

func onMainThread(f func()) {
	q := &mainQueue
	q.once.Do(func() {
		if q.err = loadObjC(); q.err != nil {
			return
		}
		cls, err := newClass("US3MainQueue", map[string]method{
			"drain:": {"v@:@", func(self, _cmd, arg uintptr) uintptr {
				q.mu.Lock()
				fs := q.fs
				q.fs = nil
				q.mu.Unlock()
				for _, f := range fs {
					f()
				}
				return 0
			}},
		})
		if err != nil {
			q.err = err
			return
		}
		// Never released: the queue lives as long as the process.
		q.target = send(send(cls, "alloc"), "init")
	})
	if q.err != nil {
		slog.Warn("tray_switch_failed", "err", q.err)
		return
	}
	q.mu.Lock()
	q.fs = append(q.fs, f)
	q.mu.Unlock()
	send(q.target, "performSelectorOnMainThread:withObject:waitUntilDone:", sel("drain:"), 0, 0)
}
