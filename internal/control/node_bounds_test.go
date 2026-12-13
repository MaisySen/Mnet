package control

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// Routes and endpoints are self-reported and copied into every peer's map.
// Request bodies are capped at 1 MiB each, so without a per-device bound two
// approved devices could push every peer's map past the 4 MiB response limit
// the client enforces, and one could exceed the route count at which peers
// withdraw all subnet routes.
func TestSelfReportedRoutesAndEndpointsAreBounded(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	network, err := s.CreateNetwork("home")
	if err != nil {
		t.Fatal(err)
	}
	key, err := s.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	join := func(seed byte, routes []string) *netmap.JoinResponse {
		pk := make([]byte, 32)
		pk[0] = seed
		joined, err := s.Join(netmap.JoinRequest{Network: "home", Name: fmt.Sprintf("node-%d", seed), PubKey: base64.StdEncoding.EncodeToString(pk), AuthKey: key.Key, Routes: routes})
		if err != nil {
			t.Fatal(err)
		}
		return joined
	}
	var routes, endpoints []string
	for i := 0; i < 40000; i++ {
		routes = append(routes, fmt.Sprintf("10.%d.%d.0/24", i/256, i%256))
		endpoints = append(endpoints, fmt.Sprintf("198.18.%d.%d:%d", i/256%256, i%256, 1024+i%60000))
	}
	viewer := join(1, nil)
	for seed := byte(2); seed < 4; seed++ {
		noisy := join(seed, routes)
		if err := s.SetEndpoints(noisy.NodeID, append([]string{strings.Repeat("h", 4096) + ":1"}, endpoints...)); err != nil {
			t.Fatal(err)
		}
	}
	// Nothing is handed out before the owner approves it. The bound is on
	// what a device may advertise, so approving everything it kept is the
	// most a peer's map can ever carry.
	m, err := s.Map(viewer.NodeID)
	if err != nil || len(m.Peers) != 2 {
		t.Fatalf("map: %v %d peers", err, len(m.Peers))
	}
	for _, peer := range m.Peers {
		if len(peer.Routes) != 0 {
			t.Fatalf("%s hands out %d unapproved routes", peer.Name, len(peer.Routes))
		}
		advertised := s.Snapshot().ApprovedRoutes[peer.ID]
		if len(advertised) != 0 {
			t.Fatalf("%s starts with %d approved routes", peer.Name, len(advertised))
		}
		// One approval through the store; the rest are set directly, since
		// each approval saves the whole state.
		if err := s.SetRouteApproval(peer.ID, "10.0.0.0/24", true); err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		if len(s.data.Nodes[peer.ID].Routes) != maxNodeRoutes {
			t.Errorf("%s is recorded with %d advertised routes", peer.Name, len(s.data.Nodes[peer.ID].Routes))
		}
		s.data.ApprovedRoutes[peer.ID] = append([]string(nil), s.data.Nodes[peer.ID].Routes...)
		s.mu.Unlock()
	}
	if m, err = s.Map(viewer.NodeID); err != nil || len(m.Peers) != 2 {
		t.Fatalf("map: %v %d peers", err, len(m.Peers))
	}
	for _, peer := range m.Peers {
		if len(peer.Routes) != maxNodeRoutes || peer.Routes[0] != "10.0.0.0/24" {
			t.Errorf("%s advertises %d routes", peer.Name, len(peer.Routes))
		}
		if len(peer.Endpoints) != maxNodeEndpoints {
			t.Errorf("%s reports %d endpoints", peer.Name, len(peer.Endpoints))
		}
		for _, endpoint := range peer.Endpoints {
			if len(endpoint) > maxEndpointBytes {
				t.Errorf("%s reports a %d-byte endpoint", peer.Name, len(endpoint))
			}
		}
	}
	if raw, _ := json.Marshal(m); len(raw) > 64<<10 {
		t.Errorf("two devices grew a peer's map to %d bytes", len(raw))
	}
}
