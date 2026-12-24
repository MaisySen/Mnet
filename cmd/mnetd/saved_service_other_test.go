//go:build !windows

package main

const savedServiceState = "/var/lib/mnet"

// checkSavedService is the check before this system's service is written.
func checkSavedService(o options) error { return validateSavedService("/usr/local/bin/mnetd", o) }
