package main

import (
	"strings"
	"testing"

	"fintex.au/mnet/internal/daemon"
)

func TestLeaveSaysWhatHappenedInOneLine(t *testing.T) {
	for _, tc := range []struct {
		result daemon.LeaveResult
		want   string
	}{
		{daemon.LeaveResult{Left: true, Network: "home", ServerTold: true}, "Left home. This device is no longer on it."},
		{daemon.LeaveResult{Left: true, Network: "home"}, "Left home on this device, but the server could not be told. Remove this device in the dashboard if it is still listed."},
		{daemon.LeaveResult{}, "This device is not on a network."},
		{daemon.LeaveResult{Left: true, ServerTold: true}, "Left the network. This device is no longer on it."},
	} {
		if got := leaveLine(tc.result); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.result, got, tc.want)
		}
	}
}

func TestUsageNamesLeave(t *testing.T) {
	if !strings.Contains(usageText, "\n  mnet leave ") {
		t.Fatal("usage does not list mnet leave")
	}
}
