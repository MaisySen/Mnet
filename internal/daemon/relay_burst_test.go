package daemon

import (
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/relay"
	"fintex.au/mnet/internal/stun"
)

// A relayed screen keyframe, 80 KB of full packets sent at once, crosses the
// real control server's relay between two real engines whole. The hub's
// own test (TestAKeyframeBurstIsKeptWhileTheWriterIsBusy) holds the
// destination's writer to pin the queue's size; here the whole path runs.
func TestAKeyframeCrossesTheRelayWhole(t *testing.T) {
	previous := stun.DefaultServers
	stun.DefaultServers = nil // no direct path: the relay is the only way
	t.Cleanup(func() { stun.DefaultServers = previous })
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.CreateNetwork("burst")
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	server, _, err := control.NewServer(store, relay.NewHub(), "http://fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()
	var engines []*Daemon
	var tuns []*tuntest.ChannelTUN
	for _, name := range []string{"phone", "viewer"} {
		ct := tuntest.NewChannelTUN()
		d, err := New(Config{StateDir: t.TempDir(), TUN: ct.TUN()})
		if err != nil {
			t.Fatal(err)
		}
		d.interfaceAddrs = func() ([]string, error) { return nil, nil }
		if err = d.Up(ts.URL, network.Name, name, key.Key); err != nil {
			t.Fatal(err)
		}
		defer d.Down()
		engines, tuns = append(engines, d), append(tuns, ct)
	}
	ready := time.Now().Add(15 * time.Second)
	for {
		m0, m1 := engines[0].currentMap(), engines[1].currentMap()
		if m0 != nil && m1 != nil && len(m0.Peers) == 1 && len(m1.Peers) == 1 {
			break
		}
		if time.Now().After(ready) {
			t.Fatal("the engines did not see each other")
		}
		time.Sleep(50 * time.Millisecond)
	}
	self, peer := engines[0].currentMap().Self, engines[0].currentMap().Peers[0]
	src, dst := netip.MustParseAddr(self.IPv4), netip.MustParseAddr(peer.IPv4)
	var arrived atomic.Int64
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case p := <-tuns[1].Inbound:
				if len(p) == 1280 {
					arrived.Add(1)
				}
			}
		}
	}()
	// The first handshake, over the relay.
	handshake := time.Now().Add(10 * time.Second)
	for arrived.Load() == 0 {
		tuns[0].Outbound <- bigPacket(src, dst, 1280)
		if time.Now().After(handshake) {
			t.Fatal("nothing crossed the relay")
		}
		time.Sleep(200 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	arrived.Store(0)
	n := (80<<10 + 1279) / 1280
	for i := 0; i < n; i++ {
		tuns[0].Outbound <- bigPacket(src, dst, 1280)
	}
	deadline := time.Now().Add(5 * time.Second)
	for arrived.Load() < int64(n) {
		if time.Now().After(deadline) {
			t.Fatalf("%d of the keyframe's %d packets crossed the relay", arrived.Load(), n)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if s := engines[0].stats()[peer.PubKey]; s == nil || !isRelayed(s.endpoint) {
		t.Fatalf("the burst did not go through the relay: %+v", s)
	}
}

func isRelayed(endpoint string) bool { return len(endpoint) > 6 && endpoint[:6] == "relay:" }
