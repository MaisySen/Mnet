package daemon

// A new peer is reached over the relay at once, and a direct path is probed
// alongside it without taking the data off the relay. Two real WireGuard
// devices, joined by an in-process relay; a "dead" direct address is a UDP
// socket that never answers.

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/netip"
	"strconv"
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

type relayNode struct {
	d   *Daemon
	tun *tuntest.ChannelTUN
	pub string
	ip  string
	key [32]byte
}

func newRelayNode(t *testing.T, ip string) *relayNode {
	t.Helper()
	return newRelayNodeWith(t, ip, nil)
}

// newRelayNodeWith opens the node's sockets with listen, nil for real ones.
func newRelayNodeWith(t *testing.T, ip string, listen bind.ListenFunc) *relayNode {
	t.Helper()
	var priv [32]byte
	rand.Read(priv[:])
	priv[0] &= 248
	priv[31] = (priv[31] & 127) | 64
	return relayNodeWith(t, ip, priv, listen)
}

// relayNodeWith is a node with a key of its own, or of one that restarts.
func relayNodeWith(t *testing.T, ip string, priv [32]byte, listen bind.ListenFunc) *relayNode {
	t.Helper()
	pub, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	tun := tuntest.NewChannelTUN()
	b := bind.New()
	if listen != nil {
		b.SetListen(listen)
	}
	dev := device.NewDevice(tun.TUN(), b, device.NewLogger(device.LogLevelSilent, ip+": "))
	if err := dev.IpcSetOperation(strings.NewReader("private_key=" + hex.EncodeToString(priv[:]) + "\nlisten_port=0\n")); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dev.Close)
	return &relayNode{
		d:   &Daemon{dev: dev, bind: b, state: &State{PublicKey: base64.StdEncoding.EncodeToString(pub)}, peers: map[string]*peerTrack{}, stunTx: map[stun.TxID]time.Time{}},
		tun: tun, pub: base64.StdEncoding.EncodeToString(pub), ip: ip, key: priv,
	}
}

// joinByRelay connects the two nodes' relay paths to each other, in process.
func joinByRelay(a, b *relayNode) {
	for _, pair := range [][2]*relayNode{{a, b}, {b, a}} {
		from, to := pair[0], pair[1]
		from.d.bind.SetRelaySender(func(dst string, pkt []byte) error {
			if dst == to.pub {
				to.d.bind.Inject(from.pub, pkt)
			}
			return nil
		})
	}
}

// deadAddress is a UDP address that takes packets and never answers.
func deadAddress(t *testing.T) string {
	t.Helper()
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c.LocalAddr().String()
}

func listenAddress(n *relayNode) string {
	return "127.0.0.1:" + strconv.Itoa(int(n.d.bind.Port()))
}

// meet gives each node a map with the other. b learns of a first, so that
// only a's first handshake can succeed: two handshakes started in the same
// instant cross, and WireGuard retries both after five seconds, which would
// time the relay rather than path selection.
func meet(a, b *relayNode, aReachesBAt, bReachesAAt string) {
	b.d.applyMap(&netmap.Map{Version: 1, Peers: []netmap.Node{{PubKey: a.pub, IPv4: a.ip, Endpoints: []string{bReachesAAt}}}})
	time.Sleep(200 * time.Millisecond)
	a.d.applyMap(&netmap.Map{Version: 1, Peers: []netmap.Node{{PubKey: b.pub, IPv4: b.ip, Endpoints: []string{aReachesBAt}}}})
}

// delivered pings from one node to the other until one arrives, or reports false after within.
func delivered(from, to *relayNode, within time.Duration) bool {
	dst, src := netip.MustParseAddr(to.ip), netip.MustParseAddr(from.ip)
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		from.tun.Outbound <- tuntest.Ping(dst, src)
		select {
		case pkt := <-to.tun.Inbound:
			if len(pkt) > 0 && pkt[0]>>4 == 4 {
				return true
			}
		case <-time.After(300 * time.Millisecond):
		}
	}
	return false
}

// afterTheHandshake lets WireGuard's handshake clock move on. A receiver
// refuses an initiation whose timestamp is not later than the last one, and
// the timestamp moves in steps of about 17 milliseconds. In use a probe comes
// at least firstContactWait after the handshake it follows.
func afterTheHandshake() { time.Sleep(100 * time.Millisecond) }

func endpointOf(t *testing.T, n *relayNode, peer string) string {
	t.Helper()
	var buf bytes.Buffer
	if err := n.d.dev.IpcGetOperation(&buf); err != nil {
		t.Fatal(err)
	}
	if s := parsePeerStats(buf.String())[peer]; s != nil {
		return s.endpoint
	}
	return ""
}

func trackOf(n *relayNode, peer string) peerTrack {
	n.d.peersMu.Lock()
	defer n.d.peersMu.Unlock()
	return *n.d.peers[peer]
}

func TestANewPeerIsReachedOverTheRelayAtOnce(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	meet(a, b, deadAddress(t), deadAddress(t))
	if got := endpointOf(t, a, b.pub); got != bind.RelayPrefix+b.pub {
		t.Fatalf("a new peer is sent to %q before any direct address has answered, not over the relay", got)
	}
	// Before, the first 30 seconds went to direct addresses that may never answer.
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("nothing reached a new peer over a working relay within 5 seconds")
	}
}

func TestANewPeerIsNotProbedBeforeItsFirstHandshakeHasHadTime(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	meet(a, b, deadAddress(t), deadAddress(t))
	now := time.Now()
	if a.d.selectPaths(nil, now.Add(time.Second)) {
		t.Fatal("a peer seen a second ago was probed while its first handshake over the relay could still be on its way")
	}
	if st := trackOf(a, b.pub); !st.onRelay || st.probe {
		t.Fatal("first contact left the relay")
	}
	if !a.d.selectPaths(nil, now.Add(firstContactWait+time.Second)) {
		t.Fatal("no direct probe once the first-contact wait was over")
	}
	if st := trackOf(a, b.pub); !st.onRelay || !st.probe {
		t.Fatal("a direct probe took the data off the relay")
	}
}

func TestAnUnansweredProbeLeavesTheDataOnTheRelay(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	meet(a, b, deadAddress(t), deadAddress(t))
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	afterTheHandshake()
	later := time.Now().Add(firstContactWait + time.Second)
	for i := 0; i < 3; i++ {
		// Each tick of a probe window tries a direct address.
		if !a.d.selectPaths(a.d.stats(), later.Add(time.Duration(i)*5*time.Second)) {
			t.Fatalf("tick %d: no probe in the window", i)
		}
		a.d.refreshPaths()
		if got := endpointOf(t, a, b.pub); got != bind.RelayPrefix+b.pub {
			t.Fatalf("tick %d: a probe moved the data to %q", i, got)
		}
		if !delivered(a, b, 2*time.Second) {
			t.Fatalf("tick %d: traffic stalled while a dead direct address was probed", i)
		}
	}
}

func TestAPathLearnedFromAProbeIsNotReplacedByAnAdvertisedAddress(t *testing.T) {
	// b reaches a only at the address a's packets come from, which b's map does
	// not carry: a behind a NAT, such as an Android emulator. a's probe teaches b
	// that address. The move off the relay must not replace it with the address
	// a advertises, which may not reach a; the android-control-acceptance run on
	// 41004f9 failed its TCP dial to the emulator at both API levels.
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	meet(a, b, listenAddress(b), deadAddress(t))
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	afterTheHandshake()
	later := time.Now().Add(firstContactWait + time.Second)
	if !a.d.selectPaths(a.d.stats(), later) {
		t.Fatal("no direct probe")
	}
	a.d.refreshPaths()
	learned := listenAddress(a)
	deadline := time.Now().Add(3 * time.Second)
	for endpointOf(t, b, a.pub) != learned {
		if time.Now().After(deadline) {
			t.Fatalf("b did not learn a's address from the probe; it sends to %q", endpointOf(t, b, a.pub))
		}
		time.Sleep(50 * time.Millisecond)
	}
	b.d.selectPaths(b.d.stats(), later.Add(5*time.Second))
	b.d.refreshPaths()
	if got := endpointOf(t, b, a.pub); got != learned {
		t.Fatalf("b's learned path to a was replaced by %q", got)
	}
	if !delivered(b, a, 3*time.Second) {
		t.Fatal("b cannot reach a after moving off the relay")
	}
}

func TestAProbeThatIsAnsweredMovesThePeerToTheDirectPath(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	direct := listenAddress(b)
	meet(a, b, direct, deadAddress(t))
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	afterTheHandshake()
	later := time.Now().Add(firstContactWait + time.Second)
	if !a.d.selectPaths(a.d.stats(), later) {
		t.Fatal("no direct probe")
	}
	a.d.refreshPaths()
	deadline := time.Now().Add(3 * time.Second)
	for endpointOf(t, a, b.pub) != direct {
		if time.Now().After(deadline) {
			t.Fatalf("the direct address answered, but the peer stayed at %q", endpointOf(t, a, b.pub))
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Path selection now sees a healthy direct path and keeps it.
	a.d.selectPaths(a.d.stats(), later.Add(5*time.Second))
	if trackOf(a, b.pub).onRelay {
		t.Fatal("a healthy direct path was not taken")
	}
	a.d.refreshPaths()
	if got := endpointOf(t, a, b.pub); got != direct {
		t.Fatalf("the next map application moved the peer to %q", got)
	}
	if !delivered(a, b, 2*time.Second) {
		t.Fatal("no traffic on the direct path")
	}
}
