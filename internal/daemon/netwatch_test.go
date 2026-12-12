//go:build linux

package daemon

import (
	"context"
	"testing"
	"time"
)

func TestNetlinkWatcherEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- watchNetlink(ctx, func() {}) }()
	select {
	case fed := <-done:
		cancel()
		if !fed {
			t.Skip("rtnetlink unavailable in this environment")
		}
		t.Fatal("the watcher ended before its context")
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	select {
	case fed := <-done:
		if !fed {
			t.Fatal("an ended context was reported as a broken feed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the watcher did not end with its context")
	}
}
