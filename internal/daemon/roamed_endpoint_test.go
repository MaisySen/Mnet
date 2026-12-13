package daemon

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/bind"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/stun"
)

// natRig is a daemon and one peer that sits behind a NAT: the address the
// peer advertises (its STUN mapping) does not reach it from this daemon,
// and the only path that works is the one WireGuard learned from the peer's
// own packets. An emulator phone seen from its host is this case, and so is
// a phone behind a carrier NAT that maps each destination differently.
type natRig struct {
	d      *Daemon
	tun    *tuntest.ChannelTUN
	self   netmap.Node
	peer   *natPeer
	mapped string // advertised by the peer; packets sent there are lost
	real   string // where the peer's packets really come from
	m      *netmap.Map
}

// natPeer is a plain WireGuard device with an in-memory tunnel.
type natPeer struct {
	pub, ip string
	tun     *tuntest.ChannelTUN
	bind    *bind.Bind
	dev     *device.Device
}

func newNATPeer(t *testing.T, ip string) *natPeer {
	t.Helper()
	var priv [32]byte
	rand.Read(priv[:])
	priv[0] &= 248
	priv[31] = (priv[31] & 127) | 64
	pub, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	p := &natPeer{pub: base64.StdEncoding.EncodeToString(pub), ip: ip, tun: tuntest.NewChannelTUN(), bind: bind.New()}
	p.dev = device.NewDevice(p.tun.TUN(), p.bind, device.NewLogger(device.LogLevelSilent, "behind-nat: "))
	if err := p.dev.IpcSetOperation(strings.NewReader("private_key=" + hex.EncodeToString(priv[:]) + "\nlisten_port=0\n")); err != nil {
		t.Fatal(err)
	}
	if err := p.dev.Up(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.dev.Close)
	return p
}

func newNATRig(t *testing.T) *natRig {
	t.Helper()
	var priv [32]byte
	rand.Read(priv[:])
	priv[0] &= 248
	priv[31] = (priv[31] & 127) | 64
	pub, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	r := &natRig{tun: tuntest.NewChannelTUN()}
	b := bind.New()
	dev := device.NewDevice(r.tun.TUN(), b, device.NewLogger(device.LogLevelSilent, "nat-rig: "))
	if err := dev.IpcSetOperation(strings.NewReader("private_key=" + hex.EncodeToString(priv[:]) + "\nlisten_port=0\n")); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dev.Close)
	r.d = &Daemon{dev: dev, bind: b, state: &State{}, peers: map[string]*peerTrack{}, stunTx: map[stun.TxID]time.Time{}}
	r.self = netmap.Node{PubKey: base64.StdEncoding.EncodeToString(pub), IPv4: "100.64.0.1"}

	// A socket nobody reads stands for the mapping that does not come back.
	hole, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hole.Close() })
	r.mapped = hole.LocalAddr().String()

	r.peer = newNATPeer(t, "100.64.0.2")
	r.real = fmt.Sprintf("127.0.0.1:%d", r.peer.bind.Port())

	r.m = &netmap.Map{Self: r.self, Peers: []netmap.Node{{PubKey: r.peer.pub, IPv4: r.peer.ip, Endpoints: []string{r.mapped}}}}
	r.d.applyMap(r.m)
	// The peer reaches the daemon and speaks first, as a device behind a
	// NAT must. WireGuard then knows where its packets come from.
	raw, _ := base64.StdEncoding.DecodeString(r.self.PubKey)
	conf := fmt.Sprintf("public_key=%s\nallowed_ip=%s/32\npersistent_keepalive_interval=25\nendpoint=127.0.0.1:%d\n", hex.EncodeToString(raw), r.self.IPv4, b.Port())
	if err := r.peer.dev.IpcSetOperation(strings.NewReader(conf)); err != nil {
		t.Fatal(err)
	}
	r.peer.tun.Outbound <- tuntest.Ping(netip.MustParseAddr(r.self.IPv4), netip.MustParseAddr(r.peer.ip))
	select {
	case <-r.tun.Inbound:
	case <-time.After(10 * time.Second):
		t.Fatal("the peer behind the NAT could not reach the daemon")
	}
	if got := r.endpoint(t); got != r.real {
		t.Fatalf("endpoint after the peer spoke = %q, want the learned %q", got, r.real)
	}
	return r
}

func (r *natRig) endpoint(t *testing.T) string {
	t.Helper()
	st := r.d.stats()[r.peer.pub]
	if st == nil {
		t.Fatal("no device entry for the peer")
	}
	return st.endpoint
}

// reaches reports whether one packet from the daemon arrives at the peer
// while the peer stays silent. A dial does not wait for the peer's next
// keepalive, which is up to 25 seconds away.
func (r *natRig) reaches(t *testing.T) bool {
	t.Helper()
	dst, _ := netip.ParseAddr(r.peer.ip)
	src, _ := netip.ParseAddr(r.self.IPv4)
	r.tun.Outbound <- tuntest.Ping(dst, src)
	select {
	case <-r.peer.tun.Inbound:
		return true
	case <-time.After(3 * time.Second):
		return false
	}
}

func TestMapUpdateKeepsThePathLearnedFromAPeerBehindNAT(t *testing.T) {
	r := newNATRig(t)
	if !r.reaches(t) {
		t.Fatal("the learned path does not carry traffic before any map update")
	}
	// Any change in the network sends every device a new map: another device
	// joining, or this very peer reporting its endpoints a second after it
	// came up.
	next := *r.m
	next.Version++
	r.d.applyMap(&next)
	if got := r.endpoint(t); got != r.real {
		t.Errorf("a map update moved the peer from the learned %q to the advertised %q", r.real, got)
	}
	if !r.reaches(t) {
		t.Fatal("after a map update the daemon cannot reach a peer it was just talking to")
	}
}

func TestPathTickKeepsThePathLearnedFromAPeerBehindNAT(t *testing.T) {
	r := newNATRig(t)
	// The first path tick after the peer appears. Its handshake is fresh and
	// its endpoint is direct, so there is nothing to select.
	if r.d.selectPaths(r.d.stats(), time.Now()) {
		r.d.refreshPaths()
	}
	if got := r.endpoint(t); got != r.real {
		t.Errorf("a path tick moved the peer from the learned %q to the advertised %q", r.real, got)
	}
	if !r.reaches(t) {
		t.Fatal("after a path tick the daemon cannot reach a peer it was just talking to")
	}
}

// A relayed peer that speaks from a direct address has shown a direct path
// that works. Selecting "direct" for it must not swap that path for an
// advertised address nobody has tested.
func TestLeavingTheRelayKeepsTheDirectPathThePeerShowed(t *testing.T) {
	r := newNATRig(t)
	r.d.peersMu.Lock()
	r.d.peers[r.peer.pub].onRelay = true
	r.d.peersMu.Unlock()
	if !r.d.selectPaths(r.d.stats(), time.Now()) {
		t.Fatal("a healthy direct endpoint did not take the peer off the relay")
	}
	r.d.refreshPaths()
	if got := r.endpoint(t); got != r.real {
		t.Errorf("leaving the relay moved the peer from the learned %q to the advertised %q", r.real, got)
	}
	if !r.reaches(t) {
		t.Fatal("after leaving the relay the daemon cannot reach the peer")
	}
}

// The learned endpoint is kept only while nothing says it is wrong. Each row
// is one thing that does say so, or one that must not.
func TestLearnedPathYieldsOnlyToEvidenceAgainstIt(t *testing.T) {
	now := time.Now()
	fresh, stale := now.Unix()-5, now.Unix()-90
	for _, tc := range []struct {
		name            string
		endpoint        string
		handshake       int64
		chosen          string
		before, current []string
		keep            bool
	}{
		{"a NAT mapping no map ever carried", "203.0.113.7:40001", fresh, "10.0.2.15:51820", []string{"10.0.2.15:51820"}, []string{"10.0.2.15:51820", "198.51.100.9:6000"}, true},
		{"a first map application", "203.0.113.7:40001", fresh, "10.0.2.15:51820", nil, []string{"10.0.2.15:51820"}, true},
		{"another port on an address still advertised", "203.0.113.7:40001", fresh, "203.0.113.7:51820", []string{"203.0.113.7:51820"}, []string{"203.0.113.7:51821"}, true},
		{"the advertised address, still advertised", "203.0.113.7:51820", fresh, "192.168.1.5:51820", []string{"192.168.1.5:51820", "203.0.113.7:51820"}, []string{"192.168.1.5:51820", "203.0.113.7:51820"}, true},
		{"the peer restarted on a new port", "203.0.113.7:51820", fresh, "203.0.113.7:40444", []string{"203.0.113.7:51820"}, []string{"203.0.113.7:40444"}, false},
		{"the peer left that network", "203.0.113.7:40001", fresh, "198.51.100.9:6000", []string{"203.0.113.7:51820"}, []string{"198.51.100.9:6000"}, false},
		{"no handshake for ninety seconds", "203.0.113.7:40001", stale, "10.0.2.15:51820", []string{"10.0.2.15:51820"}, []string{"10.0.2.15:51820"}, false},
		{"never a handshake", "203.0.113.7:40001", 0, "10.0.2.15:51820", nil, []string{"10.0.2.15:51820"}, false},
		{"the relay is not a learned direct path", bind.RelayPrefix + "key", fresh, "10.0.2.15:51820", nil, []string{"10.0.2.15:51820"}, false},
		{"already the chosen address", "10.0.2.15:51820", fresh, "10.0.2.15:51820", nil, []string{"10.0.2.15:51820"}, false},
		{"nothing learned", "", fresh, "10.0.2.15:51820", nil, []string{"10.0.2.15:51820"}, false},
		{"a learned path beats the relay chosen for want of candidates", "203.0.113.7:40001", fresh, bind.RelayPrefix + "key", nil, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := keepsLearnedPath(&peerStats{endpoint: tc.endpoint, handshake: tc.handshake}, tc.chosen, tc.before, tc.current, now)
			if got != tc.keep {
				t.Fatalf("keep = %v, want %v", got, tc.keep)
			}
		})
	}
	if keepsLearnedPath(nil, "10.0.2.15:51820", nil, nil, now) {
		t.Fatal("kept an endpoint for a peer the device does not have")
	}
}

// A stale path must still be replaced: this is what lets path selection
// repair a peer whose learned address stopped answering.
func TestProbeReplacesALearnedPathThatWentStale(t *testing.T) {
	r := newNATRig(t)
	old := time.Now().Add(-2 * time.Minute)
	stats := r.d.stats()
	stats[r.peer.pub].handshake = old.Unix()
	if !r.d.selectPaths(stats, time.Now()) {
		t.Fatal("a stale direct path was left alone")
	}
	r.d.peersMu.Lock()
	probing := r.d.peers[r.peer.pub].probe
	r.d.peersMu.Unlock()
	if !probing {
		t.Fatal("a stale direct path did not start a probe of the advertised address")
	}
	if keepsLearnedPath(stats[r.peer.pub], r.mapped, []string{r.mapped}, []string{r.mapped}, time.Now()) {
		t.Fatal("a stale learned path would have been kept over the probe")
	}
}

// When the map withdraws the very address the device learned, the peer has
// moved, and the new address is written at once rather than after the
// handshake goes stale.
func TestMapThatWithdrawsTheLearnedAddressReplacesIt(t *testing.T) {
	r := newNATRig(t)
	// The peer advertised the address it is really at, then moves.
	first := *r.m
	first.Peers = []netmap.Node{{PubKey: r.peer.pub, IPv4: r.peer.ip, Endpoints: []string{r.real}}}
	r.d.applyMap(&first)
	if got := r.endpoint(t); got != r.real {
		t.Fatalf("endpoint = %q, want %q", got, r.real)
	}
	// A new peer starts on the relay. Within one path tick a daemon sees the
	// healthy direct path it was reached on and takes the peer off the relay.
	r.d.selectPaths(r.d.stats(), time.Now())
	moved := first
	moved.Version++
	moved.Peers = []netmap.Node{{PubKey: r.peer.pub, IPv4: r.peer.ip, Endpoints: []string{r.mapped}}}
	r.d.applyMap(&moved)
	if got := r.endpoint(t); got != r.mapped {
		t.Fatalf("after the peer moved, endpoint = %q, want the new %q", got, r.mapped)
	}
}
