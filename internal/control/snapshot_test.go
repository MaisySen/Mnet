package control

import (
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

func TestMapSnapshotOwnsSlices(t *testing.T) {
	s := scaleStore(t, 2)
	s.data.Networks["scale"].ACL = &netmap.ACLPolicy{Rules: []netmap.ACLRule{{Src: "*", Dst: "*"}}}
	s.data.Nodes["node-000000"].Routes = []string{"10.0.0.0/24"}
	s.data.Nodes["node-000001"].Routes = []string{"10.1.0.0/24"}
	s.data.ApprovedRoutes = map[string][]string{"node-000001": {"10.1.0.0/24"}}
	m, err := s.Map("node-000000")
	if err != nil {
		t.Fatal(err)
	}
	m.Self.Endpoints[0] = "changed:1"
	m.Self.Routes[0] = "changed"
	m.Peers[0].Endpoints[0] = "changed:2"
	m.Peers[0].Routes[0] = "changed"
	m.Network.ACL.Rules[0].Src = "changed"
	again, err := s.Map("node-000000")
	if err != nil {
		t.Fatal(err)
	}
	if again.Self.Endpoints[0] != "192.0.2.1:12345" || again.Peers[0].Endpoints[0] != "192.0.2.1:12345" || again.Self.Routes[0] != "10.0.0.0/24" || again.Peers[0].Routes[0] != "10.1.0.0/24" || again.Network.ACL.Rules[0].Src != "*" {
		t.Fatal("returned map aliases live store data")
	}
}

func TestEndpointSetNoopAvoidsWriteAndWake(t *testing.T) {
	s := scaleStore(t, 2)
	if err := s.SetEndpoints("node-000000", []string{"192.0.2.2:12345", "192.0.2.1:12345"}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	version := s.Version()
	if err = s.SetEndpoints("node-000000", []string{"192.0.2.1:12345", "192.0.2.2:12345", "192.0.2.1:12345"}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) || s.Version() != version {
		t.Fatal("same endpoint set persisted or woke map consumers")
	}
	m, err := s.Map("node-000000")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.Self.Endpoints, []string{"192.0.2.1:12345", "192.0.2.2:12345"}) {
		t.Fatalf("uncanonical endpoints: %v", m.Self.Endpoints)
	}
	if err = s.SetEndpoints("node-000000", []string{"192.0.2.3:12345"}); err != nil {
		t.Fatal(err)
	}
	if s.Version() <= version {
		t.Fatal("changed endpoints did not publish a version")
	}
}

// The map version restarts from zero with the process. A device that kept
// polling across a control-plane restart presents a version from the earlier
// run; it must get the current map at once, not sit out the long poll while a
// change made since the restart goes unseen.
func TestMapWaitAnswersVersionFromEarlierRunImmediately(t *testing.T) {
	s := scaleStore(t, 2)
	if err := s.SetEndpoints("node-000001", []string{"192.0.2.9:40000"}); err != nil {
		t.Fatal(err)
	}
	current := s.Version()
	done := make(chan int64, 1)
	go func() { done <- s.WaitForChange("scale", current+56, 30*time.Second) }()
	select {
	case got := <-done:
		if got != current {
			t.Fatalf("version %d, want %d", got, current)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("poll with a version from an earlier run waited for the timeout")
	}
	if len(s.watchers["scale"]) != 0 {
		t.Fatal("stale poll left a watcher")
	}
}

// Map waiters are kept per network so that one network's churn costs other
// networks nothing. A device that is up to date with its own network must
// keep waiting when only a different network has changed, instead of
// re-fetching its unchanged map after every change anywhere on the server.
func TestMapWaitIgnoresChangesInOtherNetworks(t *testing.T) {
	s := scaleStore(t, 2)
	s.data.Networks["other"] = &netmap.Network{ID: "other", Name: "other"}
	s.data.Nodes["node-000001"].NetworkID = "other"
	if err := s.SetEndpoints("node-000000", []string{"192.0.2.8:40000"}); err != nil {
		t.Fatal(err)
	}
	seen := s.Version()
	if err := s.SetEndpoints("node-000001", []string{"192.0.2.9:40000"}); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if s.WaitForChange("scale", seen, 400*time.Millisecond); time.Since(started) < 400*time.Millisecond {
		t.Fatal("a change in another network ended this network's map wait")
	}
	// The other network's own devices are still told at once, and a change
	// that lands between two polls of this network is not missed.
	started = time.Now()
	if s.WaitForChange("other", seen, 30*time.Second); time.Since(started) > 5*time.Second {
		t.Fatal("changed network kept waiting")
	}
	seen = s.Version()
	if err := s.SetEndpoints("node-000000", []string{"192.0.2.8:40001"}); err != nil {
		t.Fatal(err)
	}
	started = time.Now()
	if got := s.WaitForChange("scale", seen, 30*time.Second); time.Since(started) > 5*time.Second || got != s.Version() {
		t.Fatal("own-network change between polls was missed")
	}
}

// A device that is still waiting for approval appears in nobody's map, and
// anyone who knows a network name can create one. Its endpoint reports must
// not make every approved device in the network fetch its map again.
func TestPendingDeviceEndpointsDoNotWakeTheNetwork(t *testing.T) {
	s := scaleStore(t, 2)
	s.data.Nodes["node-000001"].Approved = false
	version := s.Version()
	for port := 40000; port < 40003; port++ {
		if err := s.SetEndpoints("node-000001", []string{fmt.Sprintf("192.0.2.9:%d", port)}); err != nil {
			t.Fatal(err)
		}
	}
	if s.Version() != version {
		t.Fatalf("pending device's endpoint reports published %d map changes", s.Version()-version)
	}
	// The reports are kept, and approval publishes them with the device.
	if err := s.ApproveNode("node-000001"); err != nil {
		t.Fatal(err)
	}
	m, err := s.Map("node-000000")
	if err != nil || s.Version() == version || len(m.Peers) != 1 || !reflect.DeepEqual(m.Peers[0].Endpoints, []string{"192.0.2.9:40002"}) {
		t.Fatalf("approval did not publish the device with its endpoints: %v %+v", err, m)
	}
}
