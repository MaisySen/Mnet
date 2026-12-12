package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// routeStore is a network with an approved gateway that advertises two
// routes and an approved viewer.
func routeStore(t *testing.T) (*Store, *netmap.Network, *netmap.JoinResponse, *netmap.JoinResponse) {
	t.Helper()
	st := pendingStore(t, PendingPolicy{})
	network := st.Network("home")
	key, err := st.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	gateway, err := st.Join(netmap.JoinRequest{Network: "home", Name: "gateway", PubKey: pendingKey(1), AuthKey: key.Key, ExitNode: true, Routes: []string{"10.9.0.0/24", "192.168.7.0/24"}})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := st.Join(netmap.JoinRequest{Network: "home", Name: "viewer", PubKey: pendingKey(2), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	return st, network, gateway, viewer
}

func peerRoutes(t *testing.T, st *Store, viewerID string) []string {
	t.Helper()
	m, err := st.Map(viewerID)
	if err != nil {
		t.Fatal(err)
	}
	var routes []string
	for _, peer := range m.Peers {
		if peer.ExitNode {
			t.Fatalf("%s is handed out as an exit", peer.Name)
		}
		routes = append(routes, peer.Routes...)
	}
	return routes
}

// A state file written before approvals existed holds routes that devices
// simply declared. After the upgrade they are offers again: no peer is told
// about them and no rule is opened by them until the owner approves each.
func TestSavedRoutesStartUnapprovedAfterUpgrade(t *testing.T) {
	st, network, gateway, viewer := routeStore(t)
	if err := st.SetACL(network.ID, &netmap.ACLPolicy{Rules: []netmap.ACLRule{{Src: "viewer", Dst: "10.9.0.0/24"}}}); err != nil {
		t.Fatal(err)
	}
	// Rewrite the file as an older build left it: no approvals recorded, and
	// routes that build accepted but this one does not.
	raw, err := os.ReadFile(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]json.RawMessage
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if _, present := saved["approved_routes"]; present {
		t.Fatal("a store with nothing approved wrote approved_routes")
	}
	var nodes map[string]*netmap.Node
	if err := json.Unmarshal(saved["nodes"], &nodes); err != nil {
		t.Fatal(err)
	}
	nodes[gateway.NodeID].Routes = []string{"10.9.0.0/24", "::/0", "192.168.7.0/24"}
	saved["nodes"], _ = json.Marshal(nodes)
	legacy, _ := json.Marshal(saved)
	if err := os.WriteFile(st.Path(), legacy, 0600); err != nil {
		t.Fatal(err)
	}

	upgraded, err := Open(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	if routes := peerRoutes(t, upgraded, viewer.NodeID); routes != nil {
		t.Fatalf("saved routes reached a peer without approval: %v", routes)
	}
	// The rule names a route nobody approved, so it opens nothing either.
	if m, _ := upgraded.Map(viewer.NodeID); len(m.Peers) != 0 {
		t.Fatalf("an unapproved saved route opened a rule: %+v", m.Peers)
	}
	if upgraded.RelayAllowed(viewer.NodeID, pendingKey(1)) {
		t.Fatal("an unapproved saved route opened the relay")
	}
	snap := upgraded.Snapshot()
	if len(snap.ApprovedRoutes) != 0 || snap.ApprovedRoutes == nil {
		t.Fatalf("upgrade approved something: %v", snap.ApprovedRoutes)
	}
	// What the old build stored is still shown to the owner, who can
	// approve only what this build would accept.
	if err := upgraded.SetRouteApproval(gateway.NodeID, "::/0", true); !errors.Is(err, ErrRouteNotOffered) {
		t.Fatalf("a saved default route could be approved: %v", err)
	}
	if err := upgraded.SetRouteApproval(gateway.NodeID, "10.9.0.0/24", true); err != nil {
		t.Fatal(err)
	}
	if routes := peerRoutes(t, upgraded, viewer.NodeID); !reflect.DeepEqual(routes, []string{"10.9.0.0/24"}) {
		t.Fatalf("approved saved route not handed out: %v", routes)
	}
	if !upgraded.RelayAllowed(viewer.NodeID, pendingKey(1)) {
		t.Fatal("an approved route did not open the relay for its rule")
	}
	// The approval is state: it survives a restart.
	again, err := Open(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	if routes := peerRoutes(t, again, viewer.NodeID); !reflect.DeepEqual(routes, []string{"10.9.0.0/24"}) {
		t.Fatalf("approval lost on restart: %v", routes)
	}
}

// Approvals in a state file are only honoured for a route the same file
// says the device offers, and that this build accepts.
func TestLoadedRouteApprovalsMustMatchAdvertisedRoutes(t *testing.T) {
	st, _, gateway, viewer := routeStore(t)
	if err := st.SetRouteApproval(gateway.NodeID, "10.9.0.0/24", true); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]json.RawMessage
	json.Unmarshal(raw, &saved)
	var nodes map[string]*netmap.Node
	json.Unmarshal(saved["nodes"], &nodes)
	nodes[gateway.NodeID].Routes = []string{"10.9.0.0/24", "0.0.0.0/0", "192.168.7.0/24"}
	saved["nodes"], _ = json.Marshal(nodes)
	saved["approved_routes"], _ = json.Marshal(map[string][]string{
		gateway.NodeID: {"10.9.0.0/24", "0.0.0.0/0", "172.16.0.0/12"},
		viewer.NodeID:  {"10.9.0.0/24"},
		"node-gone":    {"10.9.0.0/24"},
	})
	edited, _ := json.Marshal(saved)
	if err := os.WriteFile(st.Path(), edited, 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Open(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Snapshot().ApprovedRoutes; !reflect.DeepEqual(got, map[string][]string{gateway.NodeID: {"10.9.0.0/24"}}) {
		t.Fatalf("loaded approvals: %v", got)
	}
	if routes := peerRoutes(t, loaded, viewer.NodeID); !reflect.DeepEqual(routes, []string{"10.9.0.0/24"}) {
		t.Fatalf("peer handed %v", routes)
	}
}

// An approval or a stop changes every peer's map, so waiting long polls
// are woken. A request that changes nothing saves nothing and wakes nobody.
func TestRouteApprovalWakesPeersOnlyWhenItChangesSomething(t *testing.T) {
	st, network, gateway, _ := routeStore(t)
	waitFor := func(change func() error) bool {
		t.Helper()
		since := st.Version()
		woken := make(chan struct{})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() { st.WaitForChangeContext(ctx, network.ID, since, 30*time.Second); close(woken) }()
		deadline := time.Now().Add(5 * time.Second)
		for {
			st.mu.Lock()
			waiting := len(st.watchers[network.ID])
			st.mu.Unlock()
			if waiting == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("long poll never registered")
			}
			time.Sleep(time.Millisecond)
		}
		if err := change(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-woken:
			return true
		case <-time.After(200 * time.Millisecond):
			return false
		}
	}
	if !waitFor(func() error { return st.SetRouteApproval(gateway.NodeID, "10.9.0.0/24", true) }) {
		t.Fatal("approving a route did not wake the network's long polls")
	}
	info, err := os.Stat(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	if waitFor(func() error { return st.SetRouteApproval(gateway.NodeID, "10.9.0.0/24", true) }) {
		t.Fatal("approving an approved route woke the network")
	}
	if waitFor(func() error { return st.SetRouteApproval(gateway.NodeID, "192.168.7.0/24", false) }) {
		t.Fatal("stopping a route that is not shared woke the network")
	}
	if now, err := os.Stat(st.Path()); err != nil || !os.SameFile(info, now) {
		t.Fatalf("requests that changed nothing rewrote the state file: %v", err)
	}
	if !waitFor(func() error { return st.SetRouteApproval(gateway.NodeID, "10.9.0.0/24", false) }) {
		t.Fatal("stopping a shared route did not wake the network's long polls")
	}
}

// A change that could not be written is not applied: neither an approval
// nor the approvals a join would have dropped.
func TestRouteApprovalIsUnchangedWhenNotSaved(t *testing.T) {
	st, _, gateway, viewer := routeStore(t)
	if err := st.SetRouteApproval(gateway.NodeID, "10.9.0.0/24", true); err != nil {
		t.Fatal(err)
	}
	good := st.path
	// An existing regular file cannot also become the parent directory.
	st.path = filepath.Join(st.path, "not-a-directory", "state.json")
	if err := st.SetRouteApproval(gateway.NodeID, "192.168.7.0/24", true); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("approval with a failing save: %v", err)
	}
	if err := st.SetRouteApproval(gateway.NodeID, "10.9.0.0/24", false); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("stop with a failing save: %v", err)
	}
	if _, err := st.Join(netmap.JoinRequest{Network: "home", Name: "gateway", PubKey: pendingKey(1), NodeID: gateway.NodeID, NodeToken: gateway.NodeToken}); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("join with a failing save: %v", err)
	}
	if err := st.DeleteNode(gateway.NodeID); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("removal with a failing save: %v", err)
	}
	st.path = good
	if routes := peerRoutes(t, st, viewer.NodeID); !reflect.DeepEqual(routes, []string{"10.9.0.0/24"}) {
		t.Fatalf("failed saves left peers with %v", routes)
	}
	if got := st.Snapshot().ApprovedRoutes; !reflect.DeepEqual(got, map[string][]string{gateway.NodeID: {"10.9.0.0/24"}}) {
		t.Fatalf("failed saves left approvals %v", got)
	}
}

// Approvals go with the device record. Removing the device, by the owner
// or because nobody approved it in time, leaves none behind for whatever
// is stored under that ID later.
func TestRemovedDeviceLeavesNoRouteApproval(t *testing.T) {
	st, _, gateway, _ := routeStore(t)
	if err := st.SetPendingPolicy(PendingPolicy{MaxAge: time.Hour}); err != nil {
		t.Fatal(err)
	}
	waiting, err := st.Join(netmap.JoinRequest{Network: "home", Name: "waiting", PubKey: pendingKey(3), Routes: []string{"10.30.0.0/24"}})
	if err != nil || waiting.Approved {
		t.Fatalf("pending join: %+v %v", waiting, err)
	}
	// A waiting device's route can be approved ahead of the device.
	for id, route := range map[string]string{gateway.NodeID: "10.9.0.0/24", waiting.NodeID: "10.30.0.0/24"} {
		if err := st.SetRouteApproval(id, route, true); err != nil {
			t.Fatal(err)
		}
	}
	// The snapshot is a copy: changing it changes nothing stored.
	snap := st.Snapshot()
	snap.ApprovedRoutes[gateway.NodeID][0] = "changed"
	delete(snap.ApprovedRoutes, waiting.NodeID)
	if got := st.Snapshot().ApprovedRoutes; len(got) != 2 || got[gateway.NodeID][0] != "10.9.0.0/24" {
		t.Fatalf("snapshot aliases stored approvals: %v", got)
	}
	if err := st.DeleteNode(gateway.NodeID); err != nil {
		t.Fatal(err)
	}
	if expired, err := st.ExpirePending(time.Now().Add(2 * time.Hour)); err != nil || len(expired) != 1 {
		t.Fatalf("expiry: %+v %v", expired, err)
	}
	if got := st.Snapshot().ApprovedRoutes; len(got) != 0 {
		t.Fatalf("approvals outlived their devices: %v", got)
	}
	if err := st.SetRouteApproval(gateway.NodeID, "10.9.0.0/24", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("approval for a removed device: %v", err)
	}
}

// The owner's decision about a route is a change to what the network can
// reach, so each one that took effect is in the audit log, and a refused
// one is not recorded as done.
func TestRouteApprovalIsAudited(t *testing.T) {
	s, st := pendingServer(t, PendingPolicy{})
	network := st.Network("home")
	key, err := st.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	gateway, err := st.Join(netmap.JoinRequest{Network: "home", Name: "gateway", PubKey: pendingKey(1), AuthKey: key.Key, Routes: []string{"10.9.0.0/24"}})
	if err != nil {
		t.Fatal(err)
	}
	send := func(route string, approve bool) int {
		body, _ := json.Marshal(map[string]any{"node_id": gateway.NodeID, "route": route, "approve": approve})
		w := httptest.NewRecorder()
		s.handleAdminNodeRoutes(w, httptest.NewRequest("POST", "/admin/api/nodes/routes", bytes.NewReader(body)))
		return w.Code
	}
	if code := send("10.8.0.0/24", true); code != 400 {
		t.Fatalf("route not offered: %d", code)
	}
	if code := send("10.9.0.0/24", true); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	if code := send("10.9.0.0/24", false); code != 200 {
		t.Fatalf("stop: %d", code)
	}
	var got []string
	for _, event := range auditLines(t, s) {
		if event.Event == "route_approve" || event.Event == "route_stop" {
			if !event.OK || event.Actor != "admin" || event.Detail != gateway.NodeID+" 10.9.0.0/24" {
				t.Fatalf("route audit event: %+v", event)
			}
			got = append(got, event.Event)
		}
	}
	if !reflect.DeepEqual(got, []string{"route_approve", "route_stop"}) {
		t.Fatalf("route audit events: %v", got)
	}
}

// The dashboard lists what a device offers with the owner's choice beside
// it. The route text comes from the device, so it is escaped where it is
// written into the page, and its buttons are told apart from the device's
// own Approve button by a marker, never by their words.
func TestDashboardOffersRouteApproval(t *testing.T) {
	for _, want := range []string{
		"function routeLines(",
		"Wants to share <code>'+esc(route)+'</code>",
		"Sharing <code>'+esc(route)+'</code>",
		`data-route="'+esc(route)+'"`,
		"'/admin/api/nodes/routes'",
		"{node_id:id,route,approve:kind==='shareRoute'}",
		"button.dataset.route",
	} {
		if !strings.Contains(dashboardHTML, want) {
			t.Errorf("dashboard lacks %q", want)
		}
	}
	// The plain words for what approving does are in the confirmation.
	for _, want := range []string{"will be able to reach these addresses through this device", "will no longer reach these addresses through this device"} {
		if !strings.Contains(dashboardHTML, want) {
			t.Errorf("dashboard lacks the consequence %q", want)
		}
	}
}
