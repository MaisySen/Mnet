package daemon

import (
	"encoding/base64"
	"encoding/hex"
	"sort"
	"strings"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// A peer's advertised routes become WireGuard allowed IPs, and a prefix can
// belong to only one peer. A map that carries a route inside the mesh range
// (from a control plane that predates its own filter, or from state it
// persisted before that filter) must not let one peer take another peer's
// mesh address or the whole range on this device.
func TestPeerRoutesCannotTakeMeshAddresses(t *testing.T) {
	d := testDaemon(t)
	victim, claimant := pubKeyOf(t, 21), pubKeyOf(t, 22)
	d.applyMap(&netmap.Map{Peers: []netmap.Node{
		{PubKey: victim, IPv4: "100.64.0.2"},
		{PubKey: claimant, IPv4: "100.64.0.3", Routes: []string{"100.64.0.2/32", "100.64.0.0/10", "100.0.0.0/8", "0.0.0.0/0", "not-a-prefix", "10.1.0.0/24"}},
	}})
	got := allowedIPsByPeer(t, d)
	if want := []string{"100.64.0.2/32"}; !equalStrings(got[victim], want) {
		t.Errorf("victim allowed IPs %v, want %v", got[victim], want)
	}
	if want := []string{"10.1.0.0/24", "100.64.0.3/32"}; !equalStrings(got[claimant], want) {
		t.Errorf("claimant allowed IPs %v, want %v", got[claimant], want)
	}
	d.peersMu.Lock()
	kept := d.peers[claimant].node.Routes
	d.peersMu.Unlock()
	if !equalStrings(kept, []string{"10.1.0.0/24"}) {
		t.Errorf("status would still show refused routes: %v", kept)
	}
}

func allowedIPsByPeer(t *testing.T, d *Daemon) map[string][]string {
	t.Helper()
	raw, err := d.dev.IpcGet()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	var key string
	for _, line := range strings.Split(raw, "\n") {
		name, value, _ := strings.Cut(line, "=")
		switch name {
		case "public_key":
			b, err := hex.DecodeString(value)
			if err != nil {
				t.Fatal(err)
			}
			key = base64.StdEncoding.EncodeToString(b)
		case "allowed_ip":
			out[key] = append(out[key], value)
		}
	}
	for _, ips := range out {
		sort.Strings(ips)
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
