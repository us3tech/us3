package desktop

import "os"

// Autostart is ~/.config/autostart/<name>.desktop, and none without a
// graphical session.
func Autostart(name, label string) (Switch, error) {
	if !Graphical() {
		return nil, ErrUnsupported
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return xdgAutostartSwitch{path: xdgAutostartPath(os.Getenv, home, name), name: name}, nil
}
