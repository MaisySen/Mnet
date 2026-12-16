//go:build !windows

package mobile

import (
	"errors"
	"syscall"
)

// connectionRefused: the other system answered the dial with a reset.
func connectionRefused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }
