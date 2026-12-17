package main

import (
	"net"
	"testing"
	"time"

	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/daemon"
)

// A session in a workspace network ends when the server has been silent for
// ten minutes. One in an invite network does not ask about the server.
func TestDesktopSessionNeedsAServerThatAnswers(t *testing.T) {
	var moved time.Duration
	t.Cleanup(func() { bootclock.Skip(-moved) })
	pass := func(by time.Duration) { moved += by; bootclock.Skip(by) }
	const key = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	from := &net.TCPAddr{IP: net.ParseIP("100.64.0.2"), Port: 4000}
	for _, workspace := range []bool{true, false} {
		d, err := daemon.New(daemon.Config{StateDir: t.TempDir()}) // no server ever answers it
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		peers := []daemon.SessionPeer{{Name: "viewer", IPv4: "100.64.0.2", PublicKey: key, Workspace: workspace, TheirAccess: "control"}}
		host := &sessionHost{peers: func() []daemon.SessionPeer { return peers }, trusted: d.Trusted}
		authorized := host.stillAllowed("viewer", key, from, true)
		pass(daemon.AttendedConfirmLimit - time.Minute)
		if !authorized() {
			t.Fatalf("workspace %v: ended after 9 minutes", workspace)
		}
		pass(time.Minute)
		if !authorized() {
			t.Fatalf("workspace %v: the server was given no time to answer", workspace)
		}
		pass(daemon.ConfirmWait)
		if authorized() == workspace {
			t.Fatalf("workspace %v: goes on: %v", workspace, !workspace)
		}
		if workspace {
			host.trusted = nil
			if host.stillAllowed("viewer", key, from, true)() {
				t.Fatal("goes on with nothing to ask")
			}
			continue
		}
		peers = nil
		if authorized() {
			t.Fatal("goes on without the peer")
		}
	}
}
