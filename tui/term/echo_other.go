//go:build !linux && !darwin && !windows

package term

// NoEcho fails with ErrUnavailable: this platform has no terminal control.
func NoEcho(uintptr) (func() error, error) { return nil, ErrUnavailable }
