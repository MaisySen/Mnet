package bootclock

import (
	"sync/atomic"
	"time"
)

var (
	started, startedBoot = time.Now(), Elapsed()
	skipped              atomic.Int64
)

// Running is how long this process has been running, the time the device was
// asleep included where the system tells it. Nobody can set it.
func Running() time.Duration {
	// The longer of the two: one stops while the phone sleeps.
	return max(time.Since(started), Elapsed()-startedBoot) + time.Duration(skipped.Load())
}

// Skip moves Running on by d. For tests only.
func Skip(d time.Duration) { skipped.Add(int64(d)) }
