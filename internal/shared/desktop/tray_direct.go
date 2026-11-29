//go:build linux || windows

package desktop

func onMainThread(f func()) { f() }
