package desktop

// Autostart is the value <name> under HKCU\…\Run.
func Autostart(name, label string) (Switch, error) {
	return runKeySwitch{run: Run, name: name}, nil
}
