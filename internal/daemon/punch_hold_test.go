package daemon

// A punch and the hold of an answered path (internal/bind/probe.go) between
// real WireGuard devices that have something to say all the while, with a
// relay that is the longer way.

import (
	"context"
	"encoding/hex"
	"math/rand/v2"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/bind"
	"fintex.au/mnet/internal/netmap"
)

// settles fails unless both nodes are on a direct path by within and stay.
func settles(t *testing.T, a, b *relayNode, within time.Duration) {
	t.Helper()
	const stay = 500 * time.Millisecond
	deadline, since := time.Now().Add(within), time.Now()
	for time.Since(since) < stay {
		time.Sleep(10 * time.Millisecond)
		if !bothDirect(t, a, b) {
			since = time.Now()
			if since.After(deadline) {
				t.Errorf("still relayed: a sends to %.12s and b to %.12s", endpointOf(t, a, b.pub), endpointOf(t, b, a.pub))
				return
			}
		}
	}
}

// The control plane's word reaches both devices at the same moment, and their
// first rounds cross: each side refuses the answer to its own handshake, for
// it has just taken the other's. The rounds after that must not cross too.
func TestAPunchUnderTrafficEndsOnTheDirectPath(t *testing.T) {
	var pairs sync.WaitGroup
	for range 8 {
		a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
		joinBySlowRelay(t, a, b, 60*time.Millisecond)
		toB, toA := directLink(t, a, b, 15*time.Millisecond)
		pairs.Add(1)
		go func() {
			defer pairs.Done()
			meet(a, b, toB, toA)
			if !delivered(a, b, 5*time.Second) {
				t.Error("relay setup failed")
				return
			}
			// Not in step: two sides that send at the same moments move each
			// other to and fro in step too, and that can end well.
			talkTo(t, a, b, 20*time.Millisecond)
			time.Sleep(rand.N(20 * time.Millisecond))
			talkTo(t, b, a, 20*time.Millisecond)
			time.Sleep(500 * time.Millisecond)
			punchBoth(a, b)
			settles(t, a, b, 5*time.Second)
		}()
	}
	pairs.Wait()
}

// One probe goes to every address of the peer. Whichever answers, in either
// family, is where the pair stays.
func TestTheAddressThatAnsweredAProbeOfManyIsKept(t *testing.T) {
	needIPv6(t)
	for _, family := range []string{"IPv4", "IPv6"} {
		t.Run(family, func(t *testing.T) {
			t.Parallel()
			a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
			joinBySlowRelay(t, a, b, 100*time.Millisecond)
			live := listenAddress(b)
			if family == "IPv6" {
				live = ipv6Address(b)
			}
			meet(a, b, live, deadAddress(t))
			a.d.applyMap(&netmap.Map{Version: 2, Peers: []netmap.Node{{PubKey: b.pub, IPv4: b.ip, Endpoints: []string{live, deadAddress(t), deadAddress(t)}}}})
			if !delivered(a, b, 5*time.Second) {
				t.Fatal("relay setup failed")
			}
			talk(t, a, b, 2*time.Millisecond)
			time.Sleep(500 * time.Millisecond)
			a.tickPaths(time.Now().Add(firstContactWait + time.Second)) // only once
			settles(t, a, b, 2*time.Second)
			if got := endpointOf(t, a, b.pub); got != live {
				t.Fatalf("a sends to %q, b answered from %q", got, live)
			}
		})
	}
}

// The answer that asks for a punch can be the one that brings the peer. The
// map sends WireGuard's first handshake over the relay, and the rounds of the
// punch, each a new handshake, must leave it the time to be answered.
func TestAPunchLeavesTheHandshakeOverTheRelayAlone(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinBySlowRelay(t, a, b, 60*time.Millisecond)
	startLikeUp(b, a, deadAddress(t))
	time.Sleep(200 * time.Millisecond)
	startLikeUp(a, b, deadAddress(t))
	started := time.Now()
	a.d.startPunches(context.Background(), []netmap.Punch{{Peer: b.pub, ID: 1}})
	a.tun.Outbound <- tuntest.Ping(netip.MustParseAddr(b.ip), netip.MustParseAddr(a.ip))
	for {
		if s := a.d.stats()[b.pub]; s != nil && s.handshake > 0 {
			return
		}
		if time.Since(started) > 3*time.Second { // WireGuard's own next try is after five
			t.Fatal("the punch spoiled the handshake over the relay")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// After two handshakes that crossed, a peer is on a direct path only until its
// next packet comes over the relay. A round that finds it there is not the end
// of the punch.
func TestAPunchOutlastsAPathThatDoesNotLast(t *testing.T) {
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	meet(a, b, silent.LocalAddr().String(), deadAddress(t))
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	moveTo := func(endpoint string) {
		t.Helper()
		key := noiseKey(t, b.pub)
		if err := a.d.dev.IpcSet("public_key=" + hex.EncodeToString(key[:]) + "\nupdate_only=true\nendpoint=" + endpoint + "\n"); err != nil {
			t.Fatal(err)
		}
	}
	// Only moveTo moves the peer: nothing more comes from b over the relay.
	b.d.bind.SetRelaySender(func(string, []byte) error { return nil })
	afterTheHandshake()
	moveTo(deadAddress(t))
	a.d.startPunches(context.Background(), []netmap.Punch{{Peer: b.pub, ID: 1}})
	silent.SetReadDeadline(time.Now().Add(600 * time.Millisecond))
	if _, _, err := silent.ReadFrom(make([]byte, 2048)); err == nil {
		t.Fatal("a peer on a direct path was probed")
	}
	moveTo(bind.RelayPrefix + b.pub)
	silent.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := silent.ReadFrom(make([]byte, 2048)); err != nil {
		t.Fatalf("the punch ended at a path that did not last: %v", err)
	}
}

// While a punch runs it probes every address the peer has. A tick's probe in
// the middle would only replace the handshake of the round before.
func TestATickLeavesAPeerToThePunchThatRuns(t *testing.T) {
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	meet(a, b, silent.LocalAddr().String(), deadAddress(t))
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	probed := func() bool {
		silent.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		_, _, err := silent.ReadFrom(make([]byte, 2048))
		return err == nil
	}
	punching := func(on bool) {
		a.d.peersMu.Lock()
		a.d.peers[b.pub].punching = on
		a.d.peersMu.Unlock()
	}
	at := time.Now().Add(firstContactWait + time.Second)
	punching(true)
	a.tickPaths(at)
	if probed() {
		t.Fatal("a tick probed a peer that a punch was probing")
	}
	// The punch can also begin while a probe waits for the relay's handshake.
	a.d.peersMu.Lock()
	a.d.peers[b.pub].probe = true
	a.d.peersMu.Unlock()
	a.d.sendHeldProbes()
	if probed() {
		t.Fatal("a probe that had waited went to a peer that a punch was probing")
	}
	punching(false)
	a.tickPaths(at.Add(5 * time.Second))
	if !probed() {
		t.Fatal("no probe at the tick after the punch")
	}
}
