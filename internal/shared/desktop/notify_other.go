//go:build !darwin

package desktop

func nativeReady() bool { return false }

func postNative(title, msg, url string) error { return ErrUnsupported }
