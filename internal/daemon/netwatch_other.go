//go:build !linux

package daemon

import "context"

// watchNetwork has no kernel feed on this system: it compares the interface
// addresses every few seconds.
func watchNetwork(ctx context.Context, w *addressWatch, changed func()) {
	pollAddresses(ctx, addressPollInterval, w, changed)
}
