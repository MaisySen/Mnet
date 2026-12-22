//go:build windows

package ffvideo

import (
	"fmt"
	"syscall"
)

// Only the size is asked for, nothing is captured.
func init() {
	screenSize = func() string {
		metrics := syscall.NewLazyDLL("user32.dll").NewProc("GetSystemMetrics")
		w, _, _ := metrics.Call(0) // SM_CXSCREEN
		h, _, _ := metrics.Call(1) // SM_CYSCREEN
		return fmt.Sprintf("%dx%d", w, h)
	}
}
