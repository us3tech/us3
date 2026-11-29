//go:build !darwin

package desktop

func Listen(Events) error { return ErrUnsupported }
