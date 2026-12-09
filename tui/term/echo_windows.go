//go:build windows

package term

import "syscall"

const enableEchoInput = 0x4

var setConsoleMode = syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")

// NoEcho stops the console fd from echoing what is typed, lines still read whole; it fails when fd is not a console.
func NoEcho(fd uintptr) (func() error, error) {
	h := syscall.Handle(fd)
	var old uint32
	if err := syscall.GetConsoleMode(h, &old); err != nil {
		return nil, err
	}
	if err := setMode(h, old&^enableEchoInput); err != nil {
		return nil, err
	}
	return func() error { return setMode(h, old) }, nil
}

func setMode(h syscall.Handle, mode uint32) error {
	if r, _, err := setConsoleMode.Call(uintptr(h), uintptr(mode)); r == 0 {
		return err
	}
	return nil
}
