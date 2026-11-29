//go:build !darwin && !windows && !linux

package desktop

func Autostart(name, label string) (Switch, error) { return nil, ErrUnsupported }
