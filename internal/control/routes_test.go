package control_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// routeEnv is one network, signed-in operator headers and a join helper
// that approves each device (never its routes).
func routeEnv(t *testing.T, network string) (base string, auth map[string]string, join func(netmap.JoinRequest, map[string]string) netmap.JoinResponse) {
	t.Helper()
	ts, pw := testEnv(t)
	base = ts.URL
	auth = map[string]string{"Cookie": adminLogin(t, base, pw).String()}
	if code, body := post(t, base+"/admin/api/networks", map[string]string{"name": network}, auth); code != 200 {
		t.Fatalf("create network: %d %s", code, body)
	}
	join = func(req netmap.JoinRequest, credential map[string]string) netmap.JoinResponse {
		t.Helper()
		req.Network = network
		code, body := post(t, base+"/api/join", req, credential)
		if code != 200 {
			t.Fatalf("join %s: %d %s", req.Name, code, body)
		}
		var jr netmap.JoinResponse
		json.Unmarshal(body, &jr)
		if code, body := post(t, base+"/admin/api/nodes/approve", map[string]string{"node_id": jr.NodeID}, auth); code != 200 {
			t.Fatalf("approve %s: %d %s", req.Name, code, body)
		}
		return jr
	}
	return
}

func nodeHeaders(j netmap.JoinResponse) map[string]string {
	return map[string]string{"X-Node-ID": j.NodeID, "X-Node-Token": j.NodeToken}
}

func setRoute(t *testing.T, base string, auth map[string]string, nodeID, route string, approve bool) (int, string) {
	t.Helper()
	code, body := post(t, base+"/admin/api/nodes/routes", map[string]any{"node_id": nodeID, "route": route, "approve": approve}, auth)
	return code, string(body)
}

// adminRoutes reads what the operator's state shows for one device: the
// routes it advertises and the ones approved.
func adminRoutes(t *testing.T, base string, auth map[string]string, nodeID string) (advertised, approved []string, exit bool) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, base+"/admin/api/state", nil)
	req.Header.Set("Cookie", auth["Cookie"])
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var state struct {
		Nodes          []netmap.Node       `json:"nodes"`
		ApprovedRoutes map[string][]string `json:"approved_routes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&state); err != nil || resp.StatusCode != 200 {
		t.Fatalf("state: %d %v", resp.StatusCode, err)
	}
	if state.ApprovedRoutes == nil {
		t.Fatal("state has no approved_routes object")
	}
	for _, node := range state.Nodes {
		if node.ID == nodeID {
			return node.Routes, state.ApprovedRoutes[nodeID], node.ExitNode
		}
	}
	t.Fatalf("device %s is not in the state", nodeID)
	return
}

func peerNamed(t *testing.T, base string, viewer netmap.JoinResponse, name string) netmap.Node {
	t.Helper()
	code, m := getMap(t, base, viewer, nodeHeaders(viewer))
	if code != 200 {
		t.Fatalf("map: %d", code)
	}
	for _, p := range m.Peers {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("%s is not among the peers: %+v", name, m.Peers)
	return netmap.Node{}
}

// A device says which subnets it offers to carry. That is a request, not a
// fact: until the owner approves a route no other device is told about it,
// and an offer to carry internet traffic is never passed on at all.
func TestJoinRoutesReachPeersOnlyOnceApproved(t *testing.T) {
	base, auth, join := routeEnv(t, "routes")
	gw := join(netmap.JoinRequest{
		Name: "gateway", PubKey: fakePubKey(0x01),
		ExitNode: true, Routes: []string{"10.9.0.0/24", "not-a-cidr", "10.9.0.0/24", "192.168.7.0/24"},
	}, nil)
	cl := join(netmap.JoinRequest{Name: "client", PubKey: fakePubKey(0x02)}, nil)

	// The operator sees what was asked for, with nothing approved yet.
	advertised, approved, exit := adminRoutes(t, base, auth, gw.NodeID)
	if !reflect.DeepEqual(advertised, []string{"10.9.0.0/24", "192.168.7.0/24"}) || len(approved) != 0 || !exit {
		t.Fatalf("state shows advertised %v approved %v exit %v", advertised, approved, exit)
	}
	if p := peerNamed(t, base, cl, "gateway"); len(p.Routes) != 0 || p.ExitNode {
		t.Fatalf("a peer was handed unapproved routes or an exit offer: %+v", p)
	}
	// The device itself still sees what it advertises.
	if _, own := getMap(t, base, gw, nodeHeaders(gw)); !reflect.DeepEqual(own.Self.Routes, []string{"10.9.0.0/24", "192.168.7.0/24"}) {
		t.Fatalf("the device's own record lost its advertised routes: %v", own.Self.Routes)
	}

	if code, body := setRoute(t, base, auth, gw.NodeID, "192.168.7.0/24", true); code != 200 {
		t.Fatalf("approve route: %d %s", code, body)
	}
	if p := peerNamed(t, base, cl, "gateway"); !reflect.DeepEqual(p.Routes, []string{"192.168.7.0/24"}) || p.ExitNode {
		t.Fatalf("after approving one route a peer sees %+v", p)
	}
	if _, approved, _ = adminRoutes(t, base, auth, gw.NodeID); !reflect.DeepEqual(approved, []string{"192.168.7.0/24"}) {
		t.Fatalf("state shows approved %v", approved)
	}
	// Approving again changes nothing; approving the other keeps the device's order.
	for _, route := range []string{"192.168.7.0/24", "10.9.0.0/24"} {
		if code, body := setRoute(t, base, auth, gw.NodeID, route, true); code != 200 {
			t.Fatalf("approve %s: %d %s", route, code, body)
		}
	}
	if p := peerNamed(t, base, cl, "gateway"); !reflect.DeepEqual(p.Routes, []string{"10.9.0.0/24", "192.168.7.0/24"}) {
		t.Fatalf("with both approved a peer sees %v", p.Routes)
	}
	// Stop takes one away again and leaves the other.
	if code, body := setRoute(t, base, auth, gw.NodeID, "10.9.0.0/24", false); code != 200 {
		t.Fatalf("stop route: %d %s", code, body)
	}
	if p := peerNamed(t, base, cl, "gateway"); !reflect.DeepEqual(p.Routes, []string{"192.168.7.0/24"}) {
		t.Fatalf("after stopping one route a peer sees %v", p.Routes)
	}
	if code, body := setRoute(t, base, auth, gw.NodeID, "10.9.0.0/24", false); code != 200 {
		t.Fatalf("stopping a route that is not shared: %d %s", code, body)
	}

	// An approval belongs to the route the device offers. When the device
	// joins again without it the approval is gone, and offering it again
	// later asks the owner again.
	join(netmap.JoinRequest{Name: "gateway", PubKey: fakePubKey(0x01), Routes: []string{"192.168.7.0/24", "10.20.0.0/16"}}, nodeHeaders(gw))
	if p := peerNamed(t, base, cl, "gateway"); !reflect.DeepEqual(p.Routes, []string{"192.168.7.0/24"}) {
		t.Fatalf("a join that kept an approved route and added one: peer sees %v", p.Routes)
	}
	join(netmap.JoinRequest{Name: "gateway", PubKey: fakePubKey(0x01), Routes: []string{"10.20.0.0/16"}}, nodeHeaders(gw))
	if p := peerNamed(t, base, cl, "gateway"); len(p.Routes) != 0 {
		t.Fatalf("a route the device stopped offering is still handed out: %v", p.Routes)
	}
	join(netmap.JoinRequest{Name: "gateway", PubKey: fakePubKey(0x01), Routes: []string{"192.168.7.0/24", "10.20.0.0/16"}}, nodeHeaders(gw))
	advertised, approved, _ = adminRoutes(t, base, auth, gw.NodeID)
	if p := peerNamed(t, base, cl, "gateway"); len(p.Routes) != 0 || len(approved) != 0 || len(advertised) != 2 {
		t.Fatalf("an old approval came back with the route: peer %v, approved %v, advertised %v", p.Routes, approved, advertised)
	}
}

// The approval route is an operator action on one named route of one device.
func TestRouteApprovalRequestsAreChecked(t *testing.T) {
	base, auth, join := routeEnv(t, "checks")
	gw := join(netmap.JoinRequest{Name: "gateway", PubKey: fakePubKey(0x21), Routes: []string{"10.9.0.0/24"}}, nil)
	cl := join(netmap.JoinRequest{Name: "client", PubKey: fakePubKey(0x22)}, nil)
	send := func(method, body string, headers map[string]string) (int, string) {
		req, _ := http.NewRequest(method, base+"/admin/api/nodes/routes", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out bytes.Buffer
		out.ReadFrom(resp.Body)
		return resp.StatusCode, out.String()
	}
	good := `{"node_id":"` + gw.NodeID + `","route":"10.9.0.0/24","approve":true}`
	if code, _ := send("POST", good, nil); code != 401 {
		t.Fatalf("without a session: %d", code)
	}
	if code, _ := send("POST", good, nodeHeaders(gw)); code != 401 {
		t.Fatalf("a device approved its own route: %d", code)
	}
	if code, _ := send("GET", "", auth); code != 405 {
		t.Fatalf("GET: %d", code)
	}
	for name, body := range map[string]string{
		"approve missing":     `{"node_id":"` + gw.NodeID + `","route":"10.9.0.0/24"}`,
		"approve not boolean": `{"node_id":"` + gw.NodeID + `","route":"10.9.0.0/24","approve":"true"}`,
		"approve null":        `{"node_id":"` + gw.NodeID + `","route":"10.9.0.0/24","approve":null}`,
		"route missing":       `{"node_id":"` + gw.NodeID + `","approve":true}`,
		"route list":          `{"node_id":"` + gw.NodeID + `","route":["10.9.0.0/24"],"approve":true}`,
		"node missing":        `{"route":"10.9.0.0/24","approve":true}`,
		"unknown key":         `{"node_id":"` + gw.NodeID + `","route":"10.9.0.0/24","approve":true,"all":true}`,
		"repeated key":        `{"node_id":"` + cl.NodeID + `","node_id":"` + gw.NodeID + `","route":"10.9.0.0/24","approve":true}`,
		"trailing data":       good + good,
		"not an object":       `[` + good + `]`,
		"empty":               ``,
	} {
		if code, body := send("POST", body, auth); code != 400 {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	if code, body := setRoute(t, base, auth, "node-000000000000000000000000", "10.9.0.0/24", true); code != 404 {
		t.Errorf("unknown device: %d %s", code, body)
	}
	// Only a route this device offers can be approved for it.
	for _, route := range []string{"10.9.0.0/16", "10.9.0.0/25", "10.8.0.0/24", "0.0.0.0/0", "", "10.9.0.0/24 "} {
		if code, body := setRoute(t, base, auth, gw.NodeID, route, true); code != 400 {
			t.Errorf("route %q the device does not offer: %d %s", route, code, body)
		}
	}
	if code, body := setRoute(t, base, auth, cl.NodeID, "10.9.0.0/24", true); code != 400 {
		t.Errorf("another device's route: %d %s", code, body)
	}
	if p := peerNamed(t, base, cl, "gateway"); len(p.Routes) != 0 {
		t.Fatalf("a refused request approved a route: %v", p.Routes)
	}
	if code, body := send("POST", good, auth); code != 200 {
		t.Fatalf("well-formed approval: %d %s", code, body)
	}
	if p := peerNamed(t, base, cl, "gateway"); len(p.Routes) != 1 {
		t.Fatalf("approved route not handed out: %v", p.Routes)
	}
}

// A self-advertised route is copied into every peer's WireGuard allowed-IP
// set once approved. A route inside the mesh range would let one device
// claim another device's mesh address, and a default route would take all
// of a peer's traffic. Neither is kept, so neither can be approved by
// mistake, in either address family.
func TestJoinRoutesCannotClaimMeshAddresses(t *testing.T) {
	base, auth, join := routeEnv(t, "claims")
	victim := join(netmap.JoinRequest{Name: "victim", PubKey: fakePubKey(0x11)}, nil)
	_, vm := getMap(t, base, victim, nodeHeaders(victim))
	refused := []string{
		vm.Self.IPv4 + "/32", "100.64.0.0/10", "100.100.0.0/16", "64.0.0.0/2", "0.0.0.0/0", "0.0.0.0/1", "::ffff:100.64.0.1/128",
		"::/0", "::/1", "::/64", "::ffff:0:0/96", "::ffff:100.64.0.0/106", "::ffff:6440:1/128", "::ffff:1.2.3.4/0",
	}
	claimant := join(netmap.JoinRequest{Name: "claimant", PubKey: fakePubKey(0x12), Routes: append(append([]string{}, refused...), "10.9.0.0/24", "fd00:9::/64", "128.0.0.0/1", "::ffff:10.9.1.0/120")}, nil)
	viewer := join(netmap.JoinRequest{Name: "viewer", PubKey: fakePubKey(0x13)}, nil)
	kept := []string{"10.9.0.0/24", "fd00:9::/64", "128.0.0.0/1", "::ffff:10.9.1.0/120"}
	advertised, _, _ := adminRoutes(t, base, auth, claimant.NodeID)
	if !reflect.DeepEqual(advertised, kept) {
		t.Fatalf("kept routes are %v, want %v", advertised, kept)
	}
	for _, route := range refused {
		if code, body := setRoute(t, base, auth, claimant.NodeID, route, true); code != 400 {
			t.Errorf("refused route %s could be approved: %d %s", route, code, body)
		}
	}
	if p := peerNamed(t, base, viewer, "claimant"); len(p.Routes) != 0 {
		t.Fatalf("routes reached a peer map without approval: %v", p.Routes)
	}
	for _, route := range kept {
		if code, body := setRoute(t, base, auth, claimant.NodeID, route, true); code != 200 {
			t.Fatalf("approve %s: %d %s", route, code, body)
		}
	}
	if p := peerNamed(t, base, viewer, "claimant"); !reflect.DeepEqual(p.Routes, kept) {
		t.Fatalf("mesh-overlapping or default routes reached a peer map: %v", p.Routes)
	}
}
