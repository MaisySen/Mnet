//go:build windows

package mobile

import (
	"errors"
	"syscall"
)

// connectionRefused: the other system answered the dial with a reset
// (WSAECONNREFUSED). Only tests run this package on Windows.
func connectionRefused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.Errno(10061))
}
