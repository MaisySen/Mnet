package daemon

// Coordinated hole punching between two real WireGuard engines. Each
// engine's sockets sit behind a NAT stand-in that lets a packet in only from
// an address the engine has just sent to, as port-restricted NATs and the
// stateful firewalls of mobile carriers do. Until traffic has gone both ways
// that permission lasts one second, so a direct path opens only when both
// sides probe at about the same moment.

import (
	"context"
	"encoding/binary"
	"net"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/bind"
	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
	"fintex.au/mnet/internal/session"
	"fintex.au/mnet/internal/stun"
)

const (
	// natUnreplied is how long an address the device sent to may answer
	// before anything came back from it.
	natUnreplied = time.Second
	// natAssured is how long a path that carried traffic both ways stays open.
	natAssured = time.Minute
)

type natEntry struct {
	last    time.Time
	assured bool
}

// natConn filters what reaches one socket.
type natConn struct {
	bind.PacketConn
	mu   sync.Mutex
	open map[netip.AddrPort]*natEntry
	// drop, when set, loses packets the device sends to these addresses.
	drop func(to netip.AddrPort) bool
}

func (c *natConn) WriteToUDPAddrPort(b []byte, to netip.AddrPort) (int, error) {
	c.mu.Lock()
	e := c.open[to]
	if e == nil {
		e = &natEntry{}
		c.open[to] = e
	}
	e.last = time.Now()
	drop := c.drop != nil && c.drop(to)
	c.mu.Unlock()
	if drop {
		return len(b), nil
	}
	return c.PacketConn.WriteToUDPAddrPort(b, to)
}

func (c *natConn) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	for {
		n, from, err := c.PacketConn.ReadFromUDPAddrPort(b)
		if err != nil {
			return n, from, err
		}
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		c.mu.Lock()
		e := c.open[from]
		now := time.Now()
		window := natUnreplied
		if e != nil && e.assured {
			window = natAssured
		}
		allowed := e != nil && now.Sub(e.last) < window
		if allowed {
			e.assured, e.last = true, now
		}
		c.mu.Unlock()
		if allowed {
			return n, from, nil
		}
	}
}

// behindNAT puts every socket of a device behind its own natConn. families
// says which ones; a family left out is silent.
func behindNAT(families ...string) bind.ListenFunc {
	return func(network string, port uint16) (bind.PacketConn, error) {
		c, err := bind.ListenUDP(network, port)
		if err != nil {
			return c, err
		}
		for _, f := range families {
			if f == network {
				return &natConn{PacketConn: c, open: map[netip.AddrPort]*natEntry{}}, nil
			}
		}
		return silentConn{c}, nil
	}
}

// punchBoth gives both devices the word to punch, as the control plane does.
func punchBoth(a, b *relayNode) {
	ctx := context.Background()
	go a.d.startPunches(ctx, []netmap.Punch{{Peer: b.pub, ID: 1}})
	go b.d.startPunches(ctx, []netmap.Punch{{Peer: a.pub, ID: 1}})
}

func waitDirect(t *testing.T, n *relayNode, peer, want string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		got := endpointOf(t, n, peer)
		if got != "" && !strings.HasPrefix(got, bind.RelayPrefix) && (want == "" || got == want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no direct path within %v; the peer is at %q", within, got)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestAPunchOpensAPathThatOneSidedProbesCannot(t *testing.T) {
	a, b := newRelayNodeWith(t, "100.64.0.1", behindNAT("udp4")), newRelayNodeWith(t, "100.64.0.2", behindNAT("udp4"))
	joinByRelay(a, b)
	meet(a, b, listenAddress(b), listenAddress(a))
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	afterTheHandshake()
	// One side alone, as the probe windows of two devices mostly are: b's
	// NAT refuses a's handshake, because b has not sent to a.
	if !a.d.selectPaths(a.d.stats(), time.Now().Add(firstContactWait+time.Second)) {
		t.Fatal("no direct probe")
	}
	a.d.refreshPaths()
	time.Sleep(1500 * time.Millisecond)
	if got := endpointOf(t, a, b.pub); got != bind.RelayPrefix+b.pub {
		t.Fatalf("a one-sided probe got through the stand-in to %q: it does not need both sides", got)
	}
	punchBoth(a, b)
	waitDirect(t, a, b.pub, listenAddress(b), 5*time.Second)
	waitDirect(t, b, a.pub, listenAddress(a), 5*time.Second)
	if !delivered(a, b, 2*time.Second) || !delivered(b, a, 2*time.Second) {
		t.Fatal("no traffic on the punched path")
	}
}

// answerWith is a map that keeps peer where it is and asks for punches to it.
func answerWith(peer *relayNode, direct string, punches int) *netmap.Map {
	m := &netmap.Map{Version: 1, Self: netmap.Node{Approved: true}, Peers: []netmap.Node{{PubKey: peer.pub, IPv4: peer.ip, Endpoints: []string{direct}}}}
	for i := range punches {
		m.Punch = append(m.Punch, netmap.Punch{Peer: peer.pub, ID: int64(i + 1)})
	}
	return m
}

// The poll loop takes an answer to both devices' polls. The punch in it opens
// the direct path, and a screen session between the two, held to the relay's
// allowance until then, is not held any more.
func TestAnAnswerStartsThePunchItAsksFor(t *testing.T) {
	a, b := newRelayNodeWith(t, "100.64.0.1", behindNAT("udp4")), newRelayNodeWith(t, "100.64.0.2", behindNAT("udp4"))
	joinByRelay(a, b)
	meet(a, b, listenAddress(b), listenAddress(a))
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	afterTheHandshake()
	now := time.Now()
	viewer := &net.TCPAddr{IP: net.ParseIP(b.ip), Port: 4000}
	rate := session.RelayLimit(func() bool { return ReachedDirectly(a.d.PeerStatuses(), viewer) }, func() time.Time { return now })
	answer := func(punches int) {
		sent := bootclock.Running()
		go b.d.takeAnswer(context.Background(), answerWith(a, listenAddress(a), punches), sent, false)
		a.d.takeAnswer(context.Background(), answerWith(b, listenAddress(b), punches), sent, false)
	}
	answer(0)
	time.Sleep(time.Second)
	if got := endpointOf(t, a, b.pub); got != bind.RelayPrefix+b.pub {
		t.Fatalf("the path opened to %q without a punch", got)
	}
	if got := rate(); got != session.RelayedScreenBytesPerSecond {
		t.Fatalf("relayed: the screen is held to %d", got)
	}
	answer(1)
	waitDirect(t, a, b.pub, listenAddress(b), 5*time.Second)
	waitDirect(t, b, a.pub, listenAddress(a), 5*time.Second)
	now = now.Add(session.PathCheckEvery)
	if got := rate(); got != 0 {
		t.Fatalf("direct: the screen is still held to %d", got)
	}
}

// One answer starts one punch for a peer, and another answer none while that
// one runs: the peer's address gets each round once.
func TestOneAnswerStartsOnePunch(t *testing.T) {
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { silent.Close() })
	var probes atomic.Int64
	go func() {
		for buf := make([]byte, 2048); ; probes.Add(1) {
			if _, _, err := silent.ReadFrom(buf); err != nil {
				return
			}
		}
	}()
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	meet(a, b, silent.LocalAddr().String(), deadAddress(t))
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	before := probes.Load()
	for range 2 {
		a.d.takeAnswer(context.Background(), answerWith(b, silent.LocalAddr().String(), 2), bootclock.Running(), false)
	}
	a.d.loops.Wait() // until the punch is over
	time.Sleep(200 * time.Millisecond)
	if got := probes.Load() - before; got != int64(len(punchRounds)) {
		t.Fatalf("%d probes, want the %d rounds of one punch", got, len(punchRounds))
	}
}

// Carriers that give phones global IPv6 addresses filter what comes in as a
// stateful firewall does. A punch gets through it the same way.
func TestAPunchOpensAnIPv6PathThroughACarrierFirewall(t *testing.T) {
	needIPv6(t)
	a, b := newRelayNodeWith(t, "100.64.0.1", behindNAT("udp6")), newRelayNodeWith(t, "100.64.0.2", behindNAT("udp6"))
	joinByRelay(a, b)
	meet(a, b, ipv6Address(b), ipv6Address(a))
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	afterTheHandshake()
	punchBoth(a, b)
	waitDirect(t, a, b.pub, ipv6Address(b), 5*time.Second)
	waitDirect(t, b, a.pub, ipv6Address(a), 5*time.Second)
	if !delivered(a, b, 2*time.Second) || !delivered(b, a, 2*time.Second) {
		t.Fatal("no traffic on the punched IPv6 path")
	}
}

// A path can work one way only: a's handshake reaches b directly, and b's
// answer, sent back the same way, is lost. WireGuard moves b to the address
// a's handshake came from at once, so b sends into nothing until a's next
// packet comes over the relay and moves it back. In a live session a sends
// all the time, so each round of the punch costs b a moment, never the
// session.
func TestAOneWayPathDoesNotCutALiveSession(t *testing.T) {
	a := newRelayNode(t, "100.64.0.1")
	aDirect := listenAddress(a)
	b := newRelayNodeWith(t, "100.64.0.2", func(network string, port uint16) (bind.PacketConn, error) {
		c, err := bind.ListenUDP(network, port)
		if err != nil {
			return c, err
		}
		return &natConn{PacketConn: c, open: map[netip.AddrPort]*natEntry{}, drop: func(to netip.AddrPort) bool { return to.String() == aDirect }}, nil
	})
	joinByRelay(a, b)
	meet(a, b, listenAddress(b), aDirect)
	if !delivered(a, b, 5*time.Second) || !delivered(b, a, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	afterTheHandshake()
	// The live session: a sends every 50 milliseconds, as a viewer's
	// acknowledgements do, and b's side reads it.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				a.tun.Outbound <- tuntest.Ping(netip.MustParseAddr(b.ip), netip.MustParseAddr(a.ip))
			case <-b.tun.Inbound:
			}
		}
	}()
	punchBoth(a, b)
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if !delivered(b, a, time.Second) {
			t.Fatal("b's traffic did not reach a for a second: the one-way path cut the session")
		}
	}
	if got := endpointOf(t, a, b.pub); got != bind.RelayPrefix+b.pub {
		t.Fatalf("a moved to %q, a path b cannot answer on", got)
	}
}

// A punch for a device the map does not list is not acted on.
func TestAPunchForAnUnknownPeerDoesNothing(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	a.d.startPunches(context.Background(), []netmap.Punch{{Peer: b.pub, ID: 1}, {Peer: "not a key", ID: 2}})
	a.d.peersMu.Lock()
	defer a.d.peersMu.Unlock()
	if len(a.d.peers) != 0 {
		t.Fatalf("a punch made %d peers", len(a.d.peers))
	}
}

// bigPacket is an IPv4 datagram of size bytes from src to dst.
func bigPacket(src, dst netip.Addr, size int) []byte {
	p := make([]byte, size)
	p[0] = 0x45
	binary.BigEndian.PutUint16(p[2:], uint16(size))
	p[8], p[9] = 64, 17
	s, d := src.As4(), dst.As4()
	copy(p[12:], s[:])
	copy(p[16:], d[:])
	var sum uint32
	for i := 0; i < 20; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(p[i:]))
	}
	for sum > 0xffff {
		sum = sum&0xffff + sum>>16
	}
	binary.BigEndian.PutUint16(p[10:], ^uint16(sum))
	return p
}

// The whole of it: a real control server and relay, and two engines behind
// NAT stand-ins that found their addresses with STUN. Screen-sized traffic
// goes through the relay; the control server asks both engines to punch,
// and both move to the direct path. The two start 2.5 seconds apart, so the
// probe windows of their own path selection never meet inside a second:
// only the punch can open this path.
func TestTwoEnginesMoveOffTheRelayWhenItCarriesTheirTraffic(t *testing.T) {
	needIPv6(t)
	previous := stun.DefaultServers
	stun.DefaultServers = []string{stunServer(t, "udp4", "127.0.0.1:0"), stunServer(t, "udp6", "[::1]:0")}
	t.Cleanup(func() { stun.DefaultServers = previous })
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.CreateNetwork("punch")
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
	type engine struct {
		d   *Daemon
		tun *tuntest.ChannelTUN
	}
	var engines []engine
	for i, name := range []string{"phone", "tablet"} {
		if i == 1 {
			time.Sleep(2500 * time.Millisecond)
		}
		ct := tuntest.NewChannelTUN()
		d, err := New(Config{StateDir: t.TempDir(), TUN: ct.TUN()})
		if err != nil {
			t.Fatal(err)
		}
		d.listen = behindNAT("udp4", "udp6")
		d.interfaceAddrs = func() ([]string, error) { return nil, nil }
		if err = d.Up(ts.URL, network.Name, name, key.Key); err != nil {
			t.Fatal(err)
		}
		defer d.Down()
		engines = append(engines, engine{d, ct})
	}
	ready := time.Now().Add(15 * time.Second)
	for {
		m0, m1 := engines[0].d.currentMap(), engines[1].d.currentMap()
		if m0 != nil && m1 != nil && len(m0.Peers) == 1 && len(m1.Peers) == 1 && len(m0.Peers[0].Endpoints) >= 2 && len(m1.Peers[0].Endpoints) >= 2 {
			break
		}
		if time.Now().After(ready) {
			t.Fatal("the engines did not learn each other's STUN endpoints")
		}
		time.Sleep(100 * time.Millisecond)
	}
	self, peer := engines[0].d.currentMap().Self, engines[0].d.currentMap().Peers[0]
	src, dst := netip.MustParseAddr(self.IPv4), netip.MustParseAddr(peer.IPv4)
	moved := time.Now().Add(10 * time.Second)
	for {
		for i := 0; i < 10; i++ {
			engines[0].tun.Outbound <- bigPacket(src, dst, 1200)
		}
		s0, s1 := engines[0].d.stats()[peer.PubKey], engines[1].d.stats()[self.PubKey]
		if s0 != nil && s1 != nil && isDirect(s0.endpoint) && isDirect(s1.endpoint) {
			break
		}
		if time.Now().After(moved) {
			t.Fatalf("still relayed: phone sends to %+v, tablet to %+v", s0, s1)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// The direct path carries the traffic.
	drain(engines[1].tun)
	engines[0].tun.Outbound <- bigPacket(src, dst, 1200)
	select {
	case <-engines[1].tun.Inbound:
	case <-time.After(2 * time.Second):
		t.Fatal("nothing arrives over the punched path")
	}
}

func isDirect(endpoint string) bool {
	if endpoint == "" || strings.HasPrefix(endpoint, bind.RelayPrefix) {
		return false
	}
	_, err := netip.ParseAddrPort(endpoint)
	return err == nil
}

func drain(tun *tuntest.ChannelTUN) {
	for {
		select {
		case <-tun.Inbound:
		case <-time.After(200 * time.Millisecond):
			return
		}
	}
}
