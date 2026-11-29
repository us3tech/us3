//go:build !darwin && !windows && !linux

package handler

// none is a system without a desktop: nothing to register with, nobody to
// notify.
type none struct{}

func Native() (System, error) { return none{}, nil }

func (none) Current(string) (string, error) { return "", ErrUnsupported }
func (none) Claim(string, []string) error   { return ErrUnsupported }
func (none) Forward(string, string) error   { return ErrUnsupported }
func (none) Notify(string, string) error    { return ErrUnsupported }
func (none) Own(string) bool                { return false }
func (none) Release(string, string) error   { return ErrUnsupported }
