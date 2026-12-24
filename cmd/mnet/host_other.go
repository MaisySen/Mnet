//go:build !windows && !linux

package main

import "errors"

func runSessionHost(hostOptions) error {
	return errors.New("mnet session host is not supported on this system: sharing this computer's screen works on Windows only")
}
