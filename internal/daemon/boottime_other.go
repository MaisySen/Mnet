//go:build !linux

package daemon

import "time"

// bootClock has no portable reading here; the monotonic and wall clocks
// measure a map's age on their own.
func bootClock() time.Duration { return 0 }
