package desktop

import "os"

// Autostart is the LaunchAgent ~/Library/LaunchAgents/<label>.plist.
func Autostart(name, label string) (Switch, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return launchAgentSwitch{path: launchAgentPath(home, label), label: label}, nil
}
