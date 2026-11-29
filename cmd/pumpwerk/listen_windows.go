package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

// addrInUse: Windows reports a busy port as WSAEADDRINUSE, which
// syscall.EADDRINUSE — a value Go invents there — never matches.
func addrInUse(err error) bool { return errors.Is(err, windows.WSAEADDRINUSE) }
