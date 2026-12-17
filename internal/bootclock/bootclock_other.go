//go:build !linux

// Package bootclock reads how long the device has been running.
package bootclock

import "time"

// Elapsed has no portable reading here; the monotonic and wall clocks
// measure a map's age on their own.
func Elapsed() time.Duration { return 0 }
