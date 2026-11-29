//go:build !windows

package desktop

// Register has nothing to do outside Windows.
func Register(AppID, string) error { return nil }
