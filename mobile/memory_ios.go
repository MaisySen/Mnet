package mobile

import "runtime/debug"

// iOS ends a packet tunnel extension that uses more than about 50 MB. Go
// otherwise lets the heap double before it collects. This keeps the engine
// well under the limit at the cost of a little more work per megabyte.
func init() {
	debug.SetGCPercent(20)
	debug.SetMemoryLimit(32 << 20)
}
