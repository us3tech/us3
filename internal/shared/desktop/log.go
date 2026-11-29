package desktop

import "os"

const logLimit = 1 << 20

// OpenLog opens the log file at path for appending. A file past 1 MB starts empty,
// so it holds about the last run (docs/desktop-design.md §3.5) — someone
// passes it on when something is wrong, and a year of runs helps nobody.
func OpenLog(path string) (*os.File, error) {
	flag := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if fi, err := os.Stat(path); err == nil && fi.Size() > logLimit {
		flag |= os.O_TRUNC
	}
	return os.OpenFile(path, flag, 0o600)
}
