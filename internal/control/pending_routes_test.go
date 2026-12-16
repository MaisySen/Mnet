package control

import (
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// A router that joins without a key waits for approval and keeps at most 8
// of the routes it offers while it waits. Once approved it does not join
// again: it only polls its join status and then reads maps. Approval must
// therefore give it every route it offered, or it keeps 8 until it next
// restarts.
func TestARouterApprovedAfterWaitingKeepsEveryRouteItOffered(t *testing.T) {
	_, st, _ := fileServer(t)
	var routes []string
	for i := 0; i < 12; i++ {
		routes = append(routes, randomRoute())
	}
	waiting, err := st.Join(netmap.JoinRequest{Network: "home", Name: "router", PubKey: fixturePubKey(1), Routes: routes})
	if err != nil || waiting.Approved {
		t.Fatalf("join: %+v %v", waiting, err)
	}
	routesOf := func() []string {
		for _, n := range st.Snapshot().Nodes {
			if n.ID == waiting.NodeID {
				return n.Routes
			}
		}
		t.Fatal("router not found")
		return nil
	}
	if got := routesOf(); len(got) != maxPendingRoutes {
		t.Fatalf("waiting router kept %d routes", len(got))
	}
	// The device now polls only its status; the owner approves it.
	if _, err := st.JoinStatus(waiting.NodeID, waiting.NodeToken); err != nil {
		t.Fatal(err)
	}
	if err := st.ApproveNode(waiting.NodeID); err != nil {
		t.Fatal(err)
	}
	got := routesOf()
	if len(got) != len(routes) {
		t.Fatalf("approved router offers %d routes, want all %d it asked for", len(got), len(routes))
	}
	for i := range routes {
		if got[i] != routes[i] {
			t.Fatalf("route %d = %q, want %q", i, got[i], routes[i])
		}
	}
}
