//go:build !darwin && !linux && !windows

package desktop

import "sync"

// Tray without a systray backend (FreeBSD): no icon, but Run blocks until
// Remove as systray's does, so serve's lifecycle stays the same.
type Tray struct {
	once sync.Once
	done chan struct{}
}

func NewTray(Icon, Menu, bool) *Tray { return &Tray{done: make(chan struct{})} }

func (t *Tray) SetVisible(bool)                   {}
func (t *Tray) SetStatus(string)                  {}
func (t *Tray) SetToggle(string)                  {}
func (t *Tray) Notify(string, string)             {}
func (t *Tray) NotifyPage(string, string, string) {}
func (t *Tray) SetAppID(AppID)                    {}

func (t *Tray) CanNotify() bool { return false }

func (t *Tray) TestNotify(string, string, string) error { return ErrUnsupported }

func (t *Tray) Run() error {
	<-t.done
	return nil
}

func (t *Tray) Remove() { t.once.Do(func() { close(t.done) }) }
