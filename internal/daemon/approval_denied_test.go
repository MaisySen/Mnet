package daemon

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/relay"
	"golang.zx2c4.com/wireguard/tun/tuntest"
)

// Dashboard deny removes the pending request, so its approval link is dead and
// every later approval poll is unauthorized. Startup must end with a diagnostic
// instead of showing waiting-approval and that dead link indefinitely.
func TestDeniedPendingApprovalEndsStartup(t *testing.T) {
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.CreateNetwork("denial")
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
	done := make(chan error, 1)
	go func() { done <- d.Up(ts.URL, network.Name, "pending", "") }()
	deadline := time.Now().Add(10 * time.Second)
	for d.Status().Status != "waiting-approval" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if d.Status().Status != "waiting-approval" || d.Status().ApprovalURL == "" {
		t.Fatal("approval wait did not start")
	}
	if err := store.DeleteNode(d.State().NodeID); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "denied or removed") {
			t.Fatalf("denied request did not report its outcome: %v", err)
		}
	case <-time.After(12 * time.Second):
		t.Fatalf("denied request still %s with a dead approval link", d.Status().Status)
	}
	if st := d.Status(); st.Status != "down" || st.ApprovalURL != "" {
		t.Fatalf("denied request left status %q and approval link %q", st.Status, st.ApprovalURL)
	}
}
