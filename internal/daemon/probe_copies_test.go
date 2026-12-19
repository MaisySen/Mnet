package daemon

import (
	"fmt"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// A probe sends one handshake initiation to every address of a peer, and
// several of them can reach the same device: its LAN address, its public
// one, its IPv6 one, or, as here, eight loopback addresses of one socket.
// wireguard-go checks an initiation for a replay and records it in two
// steps, on as many goroutines as the machine has CPUs, so two copies that
// arrive together can both be taken. The receiver then answers twice and
// keeps the keys of the second answer, while the sender took the first:
// what the sender sends is refused until a new handshake, and a session
// that tries to start in that time cannot, as the mobile rig's direct
// sessions could not under load. Copies must not arrive together.
func TestCopiesOfOneProbeDoNotBreakTheSession(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	port := b.d.bind.Port()
	var copies []string
	for i := 1; i <= 8; i++ {
		copies = append(copies, fmt.Sprintf("127.0.0.%d:%d", i, port))
	}
	b.d.applyMap(&netmap.Map{Version: 1, Peers: []netmap.Node{{PubKey: a.pub, IPv4: a.ip, Endpoints: []string{listenAddress(a)}}}})
	time.Sleep(200 * time.Millisecond)
	a.d.applyMap(&netmap.Map{Version: 1, Peers: []netmap.Node{{PubKey: b.pub, IPv4: b.ip, Endpoints: copies}}})
	if !delivered(a, b, 5*time.Second) || !delivered(b, a, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	key := noiseKey(t, b.pub)
	for round := 0; round < 12; round++ {
		afterTheHandshake()
		a.d.deviceMu.RLock()
		a.d.probeDirect(directProbe{key: key, to: copies})
		a.d.deviceMu.RUnlock()
		time.Sleep(300 * time.Millisecond)
		if !delivered(a, b, 2*time.Second) {
			t.Fatalf("after probe %d what a sends no longer reaches b", round)
		}
		if !delivered(b, a, 2*time.Second) {
			t.Fatalf("after probe %d what b sends no longer reaches a", round)
		}
	}
}
