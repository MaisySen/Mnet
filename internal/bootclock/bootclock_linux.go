//go:build linux

// Package bootclock reads how long the device has been running.
package bootclock

import (
	"time"

	"golang.org/x/sys/unix"
)

// Elapsed is the time since boot, including time asleep (CLOCK_BOOTTIME,
// which Android also uses for elapsedRealtime). Nobody can set it. Zero if it
// cannot be read.
func Elapsed() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0
	}
	return time.Duration(ts.Nano())
}
