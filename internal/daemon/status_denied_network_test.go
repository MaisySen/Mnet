package daemon

import (
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// A 401/403 withdraws authorization by applying an empty map. Status took the
// network name from that map, so `mnet status` printed a blank "network:" and
// JSON status dropped the field exactly when the user needs to know which
// network is waiting for approval.
func TestStatusKeepsSavedNetworkAfterAuthorizationWithdrawal(t *testing.T) {
	d := testDaemon(t)
	d.state.Server, d.state.Network, d.state.NodeName = "https://control.example", "net-0123", "alpha"
	d.status = "up"
	d.applyMap(&netmap.Map{Version: 3, Network: netmap.Network{Name: "home"}, Self: netmap.Node{Approved: true, IPv4: "100.64.0.1"}})
	if st := d.Status(); st.Status != "up" || st.Network != "home" || st.IPv4 != "100.64.0.1" {
		t.Fatalf("approved map status %q network %q address %q", st.Status, st.Network, st.IPv4)
	}
	d.denyMap(&netmap.Map{})
	st := d.Status()
	if st.Status != "waiting-approval" || st.IPv4 != "" {
		t.Fatalf("withdrawn authorization status %q address %q", st.Status, st.IPv4)
	}
	if st.Network != "net-0123" {
		t.Fatalf("withdrawn authorization reported network %q, want the saved join target", st.Network)
	}
}
