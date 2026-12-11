package daemon

import (
	"net/http/httptest"
	"testing"
	"time"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/relay"
	"golang.zx2c4.com/wireguard/tun/tuntest"
)

func waitStatus(t *testing.T, d *Daemon, label string, ok func(*Status) bool) *Status {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		st := d.Status()
		if ok(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: status %q approval link present=%v error %q", label, st.Status, st.ApprovalURL != "", st.LastError)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A device approved in the dashboard saves no enrollment key. When its key
// expires the control plane requires a fresh approval, which only a join
// presenting the saved node credential can request. The running daemon must
// submit that request and show its approval action; otherwise it stays
// waiting-approval with nothing to approve until a manual Down and Up.
func TestExpiredApprovedDeviceRequestsFreshApproval(t *testing.T) {
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.CreateNetwork("expiry")
	if err != nil {
		t.Fatal(err)
	}
	server, _, err := control.NewServer(store, relay.NewHub(), "http://fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()
	d, err := New(Config{StateDir: t.TempDir(), TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	up := make(chan error, 1)
	go func() { up <- d.Up(ts.URL, network.Name, "interactive", "") }()
	waitStatus(t, d, "first approval wait", func(st *Status) bool { return st.Status == "waiting-approval" && st.ApprovalURL != "" })
	nodeID := d.State().NodeID
	if err := store.ApproveNode(nodeID); err != nil {
		t.Fatal(err)
	}
	if err := <-up; err != nil {
		t.Fatal(err)
	}
	if d.State().AuthKey != "" {
		t.Fatal("fixture is not a dashboard-approved device")
	}
	waitStatus(t, d, "approved start", func(st *Status) bool { return st.Status == "up" })

	if err := store.ExpireNode(nodeID); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, d, "fresh approval request after expiry", func(st *Status) bool {
		return st.Status == "waiting-approval" && st.ApprovalURL != ""
	})
	if d.State().NodeID != nodeID {
		t.Fatal("expiry renewal replaced the known device identity")
	}
	if err := store.ApproveNode(nodeID); err != nil {
		t.Fatal(err)
	}
	st := waitStatus(t, d, "fresh approval restores the device", func(st *Status) bool { return st.Status == "up" })
	if st.ApprovalURL != "" {
		t.Fatal("restored device kept a stale approval link")
	}
}

// A request submitted by the running daemon can be denied too. It must not
// then submit another one every retry interval; the user starts again.
func TestDeniedReapprovalIsNotResubmitted(t *testing.T) {
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.CreateNetwork("removal")
	if err != nil {
		t.Fatal(err)
	}
	server, _, err := control.NewServer(store, relay.NewHub(), "http://fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()
	d, err := New(Config{StateDir: t.TempDir(), TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	up := make(chan error, 1)
	go func() { up <- d.Up(ts.URL, network.Name, "removed", "") }()
	waitStatus(t, d, "first approval wait", func(st *Status) bool { return st.Status == "waiting-approval" && st.ApprovalURL != "" })
	first := d.State().NodeID
	if err := store.ApproveNode(first); err != nil {
		t.Fatal(err)
	}
	if err := <-up; err != nil {
		t.Fatal(err)
	}
	// Removal: the device asks once for approval as a new pending request.
	if err := store.DeleteNode(first); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, d, "request after removal", func(st *Status) bool {
		return st.Status == "waiting-approval" && st.ApprovalURL != "" && d.State().NodeID != first
	})
	second := d.State().NodeID
	if err := store.DeleteNode(second); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, d, "denied request reported", func(st *Status) bool {
		return st.Status == "waiting-approval" && st.ApprovalURL == "" && st.LastError != ""
	})
	time.Sleep(4 * time.Second) // longer than the loops' unauthorized retry
	if nodes := store.Snapshot().Nodes; len(nodes) != 0 {
		t.Fatalf("denied device submitted %d further approval request(s)", len(nodes))
	}
}
