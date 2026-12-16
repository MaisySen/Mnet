package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

// The map poll and the relay connection both learn that the control plane no
// longer knows this node, and each answered by joining again. The joins were
// serialized, not shared: one deletion produced two enrollments, the second
// replacing the identity the first had just obtained, and each one spent a
// use of the saved enrollment key.
func TestOneAuthorizationLossCausesOneRejoin(t *testing.T) {
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.CreateNetwork("rejoin")
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	hub := relay.NewHub()
	server, _, err := control.NewServer(store, hub, "http://fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	var joins, relayDials atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/join":
			joins.Add(1)
		case "/api/relay/ws":
			relayDials.Add(1)
		}
		server.Handler().ServeHTTP(w, r)
	}))
	defer ts.Close()
	noPublicStun(t)
	d, err := New(Config{StateDir: t.TempDir(), TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Up(ts.URL, network.Name, "rejoiner", key.Key); err != nil {
		t.Fatal(err)
	}
	first := d.State().NodeID
	deadline := time.Now().Add(20 * time.Second)
	for relayDials.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("relay never connected")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if joins.Load() != 1 {
		t.Fatalf("startup made %d join requests", joins.Load())
	}
	dialsBefore := relayDials.Load()
	// The admin delete route removes the device, then drops its relay socket.
	if err := store.DeleteNode(first); err != nil {
		t.Fatal(err)
	}
	hub.Detach(first)
	waitStatus(t, d, "re-join", func(st *Status) bool { return st.Status == "up" && d.State().NodeID != first })
	// Both loops must have met the new identity before the count is final:
	// the relay reconnects with it after its own short pause. Whichever
	// loop learns of the deletion first joins again; the relay may then
	// need one dial or two.
	second := d.State().NodeID
	deadline = time.Now().Add(20 * time.Second)
	for relayDials.Load() <= dialsBefore || !hub.OnlineNodes()[second] {
		if time.Now().After(deadline) {
			t.Fatal("relay did not reconnect after the re-join")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	if st := d.Status(); st.Status != "up" {
		t.Fatalf("node did not stay up after its re-join: %q", st.Status)
	}
	if got := joins.Load(); got != 2 {
		t.Fatalf("one deletion caused %d re-joins", got-1)
	}
	for _, saved := range store.Snapshot().AuthKeys {
		if saved.Key == key.Key && saved.Uses != 2 {
			t.Fatalf("enrollment key was used %d times for one start and one deletion", saved.Uses)
		}
	}
	nodes := 0
	for _, node := range store.Snapshot().Nodes {
		if node.Name == "rejoiner" {
			nodes++
		}
	}
	if nodes != 1 {
		t.Fatalf("%d devices registered for one daemon", nodes)
	}
}

// A refusal that was already in flight when the other loop finished its
// re-join is about the replaced identity. Acting on it would withdraw the
// map the new identity has just been given, and nothing would restore it
// until the next map change.
func TestStaleRefusalDoesNotWithdrawTheReplacementIdentity(t *testing.T) {
	d := testDaemon(t)
	d.status = "up"
	key := pubKeyOf(t, 0x61)
	approved := netmap.Map{Version: 4, Self: netmap.Node{Approved: true, IPv4: "100.64.0.1"}, Peers: []netmap.Node{{PubKey: key, IPv4: "100.64.0.2"}}}
	var joins atomic.Int32
	second := make(chan struct{})
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/join":
			joins.Add(1)
			http.Error(w, "unexpected join", http.StatusInternalServerError)
		case r.Header.Get("X-Node-ID") == "replaced":
			// The other loop completes its re-join and the new identity's
			// map is applied while this refusal is still on its way back.
			d.mu.Lock()
			d.cc = &controlclient.Client{Base: srv.URL, NodeID: "current", Token: "fixture"}
			d.mu.Unlock()
			d.applyMap(&approved)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			close(second)
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	d.state.Server = srv.URL
	d.cc = &controlclient.Client{Base: srv.URL, NodeID: "replaced", Token: "fixture"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); d.mapLoop(ctx) }()
	defer func() { cancel(); <-done }()
	select {
	case <-second:
	case <-time.After(10 * time.Second):
		t.Fatal("map loop did not continue with the current identity")
	}
	if len(allowedIPsOf(t, d, key)) != 1 || d.Status().Status != "up" {
		t.Fatalf("stale refusal withdrew the current map: status %q", d.Status().Status)
	}
	if joins.Load() != 0 {
		t.Fatalf("stale refusal caused %d joins", joins.Load())
	}
}
