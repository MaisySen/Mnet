//go:build linux

package daemon

import (
	"time"

	"golang.org/x/sys/unix"
)

// bootClock is the time since boot, including time asleep (CLOCK_BOOTTIME,
// which Android also uses for elapsedRealtime). Nobody can set it. Zero if it
// cannot be read.
func bootClock() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0
	}
	return time.Duration(ts.Nano())
}
