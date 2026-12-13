//go:build !windows

package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
)

// `mnetd -exit-node X` saved the selection, logged nothing useful and kept
// running with a start that could never succeed; every later `mnet up` was
// refused too. An unsupported routing flag must stop the daemon with the
// reason and leave the saved state alone.
func TestUnsupportedRoutingFlagIsRefusedAndNotSaved(t *testing.T) {
	for name, o := range map[string]options{
		"exit-node":           {useExit: "gateway"},
		"advertise-exit-node": {advExit: true, up: true},
	} {
		t.Run(name, func(t *testing.T) {
			state, err := os.MkdirTemp("", "mnet-routing-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(state)
			o.stateDir, o.ifname = state, daemon.DefaultInterfaceName()
			ready := make(chan error, 1)
			o.ready = ready
			done := make(chan error, 1)
			stop := make(chan struct{})
			go func() { done <- runDaemon(o, stop) }()
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "not supported") || !strings.Contains(err.Error(), "not saved") {
					t.Fatalf("refusal: %v", err)
				}
			case <-ready:
				close(stop)
				<-done
				t.Fatal("daemon started with an unsupported routing flag")
			case <-time.After(10 * time.Second):
				t.Fatal("daemon neither started nor refused")
			}
			saved, err := daemon.LoadState(state)
			if err != nil || saved.UseExitNode != "" || saved.ExitNode {
				t.Fatalf("refused routing flag was saved: %+v %v", saved, err)
			}
		})
	}
}
