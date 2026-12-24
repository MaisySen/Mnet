package daemon

// A pair that has a working direct path ends on it. The real WireGuard
// devices of relay_first_test.go, with a relay and a direct path that each
// take a while, as they do between two places.

import (
	"encoding/binary"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/bind"
	"fintex.au/mnet/internal/netmap"
)

// later returns a function that runs what it is given after delay, in order.
func later(t *testing.T, delay time.Duration) func(func()) {
	t.Helper()
	type item struct {
		at  time.Time
		run func()
	}
	line := make(chan item, 4096)
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		for {
			select {
			case <-stop:
				return
			case i := <-line:
				time.Sleep(time.Until(i.at))
				i.run()
			}
		}
	}()
	return func(run func()) {
		select {
		case line <- item{time.Now().Add(delay), run}:
		default: // full: dropped, as a network would
		}
	}
}

// joinBySlowRelay is joinByRelay with a relay that takes delay each way.
func joinBySlowRelay(t *testing.T, a, b *relayNode, delay time.Duration) {
	t.Helper()
	for _, pair := range [][2]*relayNode{{a, b}, {b, a}} {
		from, to, after := pair[0], pair[1], later(t, delay)
		from.d.bind.SetRelaySender(func(dst string, pkt []byte) error {
			copied := append([]byte(nil), pkt...)
			after(func() { to.d.bind.Inject(from.pub, copied) })
			return nil
		})
	}
}

// directLink is a direct path between the nodes that takes delay each way. It
// returns the address a reaches b at and the one b reaches a at; what comes
// from the other side comes from that same address.
func directLink(t *testing.T, a, b *relayNode, delay time.Duration) (toB, toA string) {
	t.Helper()
	var socks [2]*net.UDPConn
	for i := range socks {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		socks[i] = c
	}
	pump := func(in, out *net.UDPConn, to *relayNode) {
		after := later(t, delay)
		target := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(to.d.bind.Port())}
		go func() {
			buf := make([]byte, 2048)
			for {
				n, _, err := in.ReadFromUDP(buf)
				if err != nil {
					return
				}
				copied := append([]byte(nil), buf[:n]...)
				after(func() { out.WriteToUDP(copied, target) })
			}
		}()
	}
	pump(socks[0], socks[1], b)
	pump(socks[1], socks[0], a)
	return socks[0].LocalAddr().String(), socks[1].LocalAddr().String()
}

// talk sends a packet of 1200 bytes each way every gap until the test ends,
// and takes what arrives.
func talk(t *testing.T, a, b *relayNode, gap time.Duration) {
	t.Helper()
	talkTo(t, a, b, gap)
	talkTo(t, b, a, gap)
}

// talkTo is one side of talk.
func talkTo(t *testing.T, from, to *relayNode, gap time.Duration) {
	t.Helper()
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	const size = 1200
	pkt := tuntest.Ping(netip.MustParseAddr(to.ip), netip.MustParseAddr(from.ip))
	pkt = append(pkt, make([]byte, size-len(pkt))...)
	binary.BigEndian.PutUint16(pkt[2:], size)
	go func() {
		tick := time.NewTicker(gap)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-from.tun.Inbound:
			case <-tick.C:
				select {
				case from.tun.Outbound <- append([]byte(nil), pkt...):
				default:
				}
			}
		}
	}()
}

func bothDirect(t *testing.T, a, b *relayNode) bool {
	t.Helper()
	for _, pair := range [][2]*relayNode{{a, b}, {b, a}} {
		if ep := endpointOf(t, pair[0], pair[1].pub); ep == "" || strings.HasPrefix(ep, bind.RelayPrefix) {
			return false
		}
	}
	return true
}

// tickPaths is what pathLoop does at a tick.
func (n *relayNode) tickPaths(at time.Time) {
	if n.d.selectPaths(n.d.stats(), at) {
		n.d.refreshPaths()
	}
}

// The relay is the longer way, so what was on it when a probe was answered
// arrives after the answer. WireGuard sends to where the last packet came
// from: each side was moved back to the relay, and pulled the other back with
// what it then sent there. A pair with a working direct path stayed on the
// relay for as long as it had something to say.
func TestTrafficStillOnTheRelayDoesNotUndoAnAnsweredProbe(t *testing.T) {
	for _, tt := range []struct {
		name          string
		relay, direct time.Duration
		gap           time.Duration
	}{
		{"light traffic between two places", 60 * time.Millisecond, 15 * time.Millisecond, 100 * time.Millisecond},
		{"heavy traffic over a slow relay", 150 * time.Millisecond, 15 * time.Millisecond, 2 * time.Millisecond},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
			joinBySlowRelay(t, a, b, tt.relay)
			toB, toA := directLink(t, a, b, tt.direct)
			meet(a, b, toB, toA)
			if !delivered(a, b, 5*time.Second) {
				t.Fatal("relay setup failed")
			}
			talk(t, a, b, tt.gap)
			time.Sleep(500 * time.Millisecond)
			// Only a probes: nothing can cross with it. It does so as often
			// as a window has it probe, for a machine too busy to answer.
			at := time.Now().Add(firstContactWait + time.Second)
			for try := 0; try < 5; try++ {
				a.tickPaths(at.Add(time.Duration(try) * 5 * time.Second))
				time.Sleep(time.Second)
			}
			for i := 0; i < 20; i++ {
				if !bothDirect(t, a, b) {
					t.Fatalf("the direct path answered, but a sends to %.12s and b to %.12s", endpointOf(t, a, b.pub), endpointOf(t, b, a.pub))
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

// startLikeUp gives a node its map before its relay connects, as Up does: the
// first handshake finds no way out, and WireGuard tries again five seconds
// later at the earliest.
func startLikeUp(n, peer *relayNode, reachedAt string) {
	n.d.applyMap(&netmap.Map{Version: 1, Peers: []netmap.Node{{PubKey: peer.pub, IPv4: peer.ip, Endpoints: []string{reachedAt}}}})
}

// Without a session, writing the configuration at a tick has WireGuard send
// the handshake it has been waiting to send, over the relay. A probe in the
// same moment replaced that handshake, so the answer to it was refused, and
// the peer refused the probe as one initiation too many: neither path came up,
// at this tick or, five seconds later, at the next.
func TestAProbeLeavesTheHandshakeOverTheRelayAlone(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	toB, toA := directLink(t, a, b, 2*time.Millisecond)
	startLikeUp(a, b, toB)
	started := time.Now()
	a.tun.Outbound <- tuntest.Ping(netip.MustParseAddr(b.ip), netip.MustParseAddr(a.ip)) // waits for a session
	time.Sleep(time.Second)                                                              // b's own handshake must not come to the rescue
	startLikeUp(b, a, toA)
	joinByRelay(a, b)
	time.Sleep(time.Until(started.Add(5*time.Second + 5*time.Millisecond)))
	a.tickPaths(time.Now().Add(firstContactWait)) // as if up for longer
	// Spoiled, WireGuard tries again only after another five seconds.
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s := a.d.stats()[b.pub]; s != nil && s.handshake > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the probe spoiled the handshake over the relay, and was not answered itself")
		}
	}
	// WireGuard's own second try comes at a random moment, and just before the
	// tick it leaves no room for a probe there. The next tick has it.
	for try := 1; ; try++ {
		a.d.sendHeldProbes()
		time.Sleep(500 * time.Millisecond)
		if bothDirect(t, a, b) {
			return
		}
		if try == 3 {
			t.Fatal("no direct path from the probe that waited for the handshake")
		}
		a.tickPaths(time.Now().Add(firstContactWait + time.Duration(try)*5*time.Second))
	}
}

// A peer that restarted reaches this device over the relay, and WireGuard has
// moved it there. It is probed like any peer on the relay. Before, its data
// was sent to its old or untried address, and the handshake that was to prove
// that address was not sent at all when this device had just answered one:
// WireGuard starts none within five seconds of that.
func TestAPeerThatCameBackOverTheRelayIsProbedFromThere(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	toB, toA := directLink(t, a, b, 2*time.Millisecond)
	meet(a, b, toB, toA)
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed") // b has just answered a's handshake
	}
	afterTheHandshake()
	b.d.peersMu.Lock()
	st := b.d.peers[a.pub]
	st.onRelay = false // as after a direct path that worked
	b.d.peersMu.Unlock()
	b.tickPaths(time.Now().Add(firstContactWait + time.Second))
	if got := endpointOf(t, b, a.pub); got != bind.RelayPrefix+a.pub && got != toA {
		t.Fatalf("b's data went to %q", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !bothDirect(t, a, b) {
		if time.Now().After(deadline) {
			t.Fatalf("b never tried the direct address: a sends to %.12s and b to %.12s", endpointOf(t, a, b.pub), endpointOf(t, b, a.pub))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Two devices started together would look at their paths at the same moment
// for as long as they run.
func TestPathTicksDoNotKeepStep(t *testing.T) {
	seen := map[time.Duration]bool{}
	for i := 0; i < 50; i++ {
		wait := pathWait()
		if wait < 5*time.Second || wait >= 5*time.Second+pathSpread {
			t.Fatalf("the next look at the paths is in %v", wait)
		}
		seen[wait.Round(50*time.Millisecond)] = true
	}
	if len(seen) < 5 {
		t.Fatalf("fifty waits had only %d lengths", len(seen))
	}
}

// Down and Up make a new device with a new port. That a peer was on a direct
// path, and the time of its last probe, belong to the one before: kept, they
// had this device send to a port that was gone, and then rest from probing for
// up to 90 seconds.
func TestANewDeviceStartsItsPathsAnew(t *testing.T) {
	d, err := New(Config{StateDir: t.TempDir(), TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.state.EnsureKey(d.cfg.StateDir); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	node := netmap.Node{Endpoints: []string{"127.0.0.1:9"}}
	d.peers["was direct"] = &peerTrack{node: node, lastDirectTry: now, lastSwitch: now}
	d.peers["was relayed"] = &peerTrack{node: node, onRelay: true, lastDirectTry: now, lastSwitch: now}
	if err := d.startDevice(); err != nil {
		t.Fatal(err)
	}
	defer d.stopDevice()
	d.peersMu.Lock()
	for name, st := range d.peers {
		if !st.onRelay || !st.lastDirectTry.IsZero() || !st.lastSwitch.IsZero() {
			t.Errorf("the peer that %s starts with %+v", name, *st)
		}
		if st.probe != (name == "was direct") {
			t.Errorf("the peer that %s: probed at once is %v", name, st.probe)
		}
	}
	d.peersMu.Unlock()
}

// b hears a on the direct path but its answers do not get through, as behind
// some firewalls. A probe must not cost the pair the relay, which works.
func TestAPathThatWorksOneWayDoesNotTakeThePairOffTheRelay(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinBySlowRelay(t, a, b, 20*time.Millisecond)
	// What b sends to the address a's packets come from goes nowhere.
	oneWay, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer oneWay.Close()
	out, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(b.d.bind.Port())})
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	heard := make(chan struct{}, 64)
	go func() {
		buf := make([]byte, 2048)
		for {
			n, _, err := oneWay.ReadFromUDP(buf)
			if err != nil {
				return
			}
			out.Write(buf[:n])
			select {
			case heard <- struct{}{}:
			default:
			}
		}
	}()
	meet(a, b, oneWay.LocalAddr().String(), deadAddress(t))
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	at := time.Now().Add(firstContactWait + time.Second)
	for try := 0; try < 3; try++ {
		afterTheHandshake()
		a.tickPaths(at.Add(time.Duration(try) * 5 * time.Second))
		select {
		case <-heard:
		case <-time.After(time.Second):
			t.Fatal("a did not probe")
		}
		if !delivered(a, b, 2*time.Second) || !delivered(b, a, 2*time.Second) {
			t.Fatalf("try %d: the pair lost the relay to a path that works one way", try)
		}
		if got := endpointOf(t, a, b.pub); got != bind.RelayPrefix+b.pub {
			t.Fatalf("try %d: a sends to %q", try, got)
		}
	}
}

// Anybody can send a UDP packet, and whoever sees the pair's packets knows
// their indexes. An answer made of those, which WireGuard refuses, must not
// take the pair off the relay.
func TestAForgedAnswerToAProbeDoesNotCutThePairOff(t *testing.T) {
	for _, from := range []string{"the probed address", "elsewhere"} {
		t.Run("from "+from, func(t *testing.T) {
			t.Parallel()
			a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
			joinByRelay(a, b)
			var inUse atomic.Uint32 // the session a sends to b in
			a.d.bind.SetRelaySender(func(_ string, pkt []byte) error {
				if pkt[0] == device.MessageTransportType {
					inUse.Store(binary.LittleEndian.Uint32(pkt[4:]))
				}
				b.d.bind.Inject(a.pub, pkt)
				return nil
			})
			probed, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer probed.Close()
			forger := probed
			if from == "elsewhere" {
				if forger, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}); err != nil {
					t.Fatal(err)
				}
				defer forger.Close()
			}
			meet(a, b, probed.LocalAddr().String(), deadAddress(t))
			if !delivered(a, b, 5*time.Second) {
				t.Fatal("relay setup failed")
			}
			afterTheHandshake()
			a.tickPaths(time.Now().Add(firstContactWait + time.Second))
			probe := make([]byte, 2048)
			probed.SetReadDeadline(time.Now().Add(5 * time.Second))
			if n, _, err := probed.ReadFromUDP(probe); err != nil || n != device.MessageInitiationSize {
				t.Fatalf("a did not probe: %d bytes, %v", n, err)
			}
			forged := make([]byte, device.MessageResponseSize)
			forged[0] = device.MessageResponseType
			binary.LittleEndian.PutUint32(forged[4:], inUse.Load())
			copy(forged[8:], probe[4:8])
			if _, err := forger.WriteToUDP(forged, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(a.d.bind.Port())}); err != nil {
				t.Fatal(err)
			}
			time.Sleep(200 * time.Millisecond)
			for i := 0; i < 3; i++ {
				if !delivered(a, b, 2*time.Second) {
					t.Fatalf("round %d: a sends to %q", i, endpointOf(t, a, b.pub))
				}
				if !delivered(b, a, 2*time.Second) {
					t.Fatalf("round %d: nothing from b reaches a", i)
				}
			}
		})
	}
}

// b answers a's probe, and a moment later it restarts where only the relay
// reaches it. a must not be held to the address b had.
func TestAPeerThatRestartsRightAfterAProbeIsReachedOverTheRelay(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	toB, toA := directLink(t, a, b, 2*time.Millisecond)
	meet(a, b, toB, toA)
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	afterTheHandshake()
	a.tickPaths(time.Now().Add(firstContactWait + time.Second))
	for deadline := time.Now().Add(2 * time.Second); !bothDirect(t, a, b); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no direct path")
		}
	}
	b.d.dev.Close()
	afterTheHandshake()
	again := relayNodeWith(t, b.ip, b.key, nil)
	joinByRelay(a, again)
	again.d.applyMap(&netmap.Map{Version: 1, Peers: []netmap.Node{{PubKey: a.pub, IPv4: a.ip, Endpoints: []string{deadAddress(t)}}}})
	if !delivered(again, a, 2*time.Second) {
		t.Fatal("b's restart did not reach a over the relay")
	}
	started := time.Now()
	if !delivered(a, again, 2*time.Second) {
		t.Fatalf("a still sends to %q after %v", endpointOf(t, a, b.pub), time.Since(started).Round(time.Millisecond))
	}
}
