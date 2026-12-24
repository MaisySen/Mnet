package bind

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
)

// message is a WireGuard message of a type and size, with its first two
// indexes.
func message(kind byte, size int, first, second uint32) []byte {
	m := make([]byte, size)
	m[0] = kind
	binary.LittleEndian.PutUint32(m[4:], first)
	binary.LittleEndian.PutUint32(m[8:], second)
	return m
}

func TestOnlyAnAnswerThatWireGuardTookHoldsAPeerToItsDirectPath(t *testing.T) {
	b := New()
	if _, _, err := b.Open(0); err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	sink, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	peer, other := base64.StdEncoding.EncodeToString(make([]byte, 32)), base64.StdEncoding.EncodeToString(append(make([]byte, 31), 1))
	direct := netip.MustParseAddrPort(sink.LocalAddr().String())
	b.SetRelaySender(func(string, []byte) error { return nil })

	relayed := func(from string, kind byte) bool {
		raw, _ := decodeKey(from)
		ep := b.overRelay(relayPacket{data: message(kind, 148, 1, 1), ep: &RelayEndpoint{Pubkey: from, raw: raw}})
		_, viaRelay := ep.(*RelayEndpoint)
		return viaRelay
	}
	send := func(session uint32) {
		t.Helper()
		// Over the relay on purpose: a packet from there may have moved the
		// peer back before WireGuard sends for the first time.
		if err := b.Send([][]byte{message(device.MessageTransportType, 32, session, 0)}, &RelayEndpoint{Pubkey: peer}); err != nil {
			t.Fatal(err)
		}
	}
	const probe, session = 77, 88
	b.Expect(peer, message(device.MessageInitiationType, device.MessageInitiationSize, probe, 0), direct.String())
	if !relayed(peer, device.MessageTransportType) {
		t.Fatal("a probe without an answer held the peer")
	}
	b.noteAnswer(direct, message(device.MessageResponseType, device.MessageResponseSize, session, probe+1))
	send(session)
	if !relayed(peer, device.MessageTransportType) {
		t.Fatal("an answer to something else held the peer")
	}
	b.noteAnswer(direct, message(device.MessageResponseType, device.MessageResponseSize, session, probe))
	send(session + 1)
	if !relayed(peer, device.MessageTransportType) {
		t.Fatal("an answer held the peer before WireGuard had taken it")
	}
	send(session)
	if relayed(peer, device.MessageTransportType) {
		t.Fatal("data still on the relay moves the peer off a direct path that has just answered")
	}
	if !relayed(peer, device.MessageInitiationType) {
		t.Fatal("a peer that starts again over the relay is answered at its old address")
	}
	if !relayed(other, device.MessageTransportType) {
		t.Fatal("another peer was held too")
	}
	b.mu.Lock()
	if at := b.paths[peer].held.AddrPort; at != direct {
		t.Errorf("held to %v, the answer came from %v", at, direct)
	}
	b.paths[peer].until = time.Now()
	b.mu.Unlock()
	if !relayed(peer, device.MessageTransportType) {
		t.Fatal("the hold has no end: a direct path that dies keeps the peer from the relay")
	}
}

func TestAnAnswerGoesBackTheWayItsQuestionCame(t *testing.T) {
	b := New()
	if _, _, err := b.Open(0); err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	peer, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	relayed := 0
	b.SetRelaySender(func(string, []byte) error { relayed++; return nil })
	relay := &RelayEndpoint{Pubkey: "peer"}
	answer := func(to uint32) [][]byte {
		return [][]byte{message(device.MessageResponseType, device.MessageResponseSize, 5, to)}
	}
	at := netip.MustParseAddrPort(peer.LocalAddr().String())
	b.noteQuestion(at, message(device.MessageInitiationType, device.MessageInitiationSize, 41, 0))

	// A question that came by the relay is answered there.
	if err := b.Send(answer(40), relay); err != nil || relayed != 1 {
		t.Fatalf("%d sent by the relay, %v", relayed, err)
	}
	// While WireGuard made this answer, data from the relay moved the peer.
	if err := b.Send(answer(41), relay); err != nil || relayed != 1 {
		t.Fatalf("the answer to a direct probe went by the relay (%d, %v)", relayed, err)
	}
	peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, _, err := peer.ReadFrom(make([]byte, 256)); err != nil || n != device.MessageResponseSize {
		t.Fatalf("the prober got %d bytes, %v", n, err)
	}
	// Once only, and never more than so many remembered.
	if err := b.Send(answer(41), relay); err != nil || relayed != 2 {
		t.Fatalf("%d sent by the relay, %v", relayed, err)
	}
	// A copy of the question from elsewhere does not get the answer.
	b.noteQuestion(at, message(device.MessageInitiationType, device.MessageInitiationSize, 42, 0))
	b.noteQuestion(netip.MustParseAddrPort("127.0.0.1:9"), message(device.MessageInitiationType, device.MessageInitiationSize, 42, 0))
	if err := b.Send(answer(42), relay); err != nil {
		t.Fatal(err)
	}
	peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := peer.ReadFrom(make([]byte, 256)); err != nil {
		t.Fatalf("whoever copied the question got the answer (%v)", err)
	}
	for i := uint32(0); i < 4*maxQuestions; i++ {
		b.noteQuestion(at, message(device.MessageInitiationType, device.MessageInitiationSize, 1000+i, 0))
	}
	if n := len(b.questions); n > maxQuestions {
		t.Fatalf("%d initiations remembered", n)
	}
}

// probed is a bind with a relay that has just probed a peer at direct addresses.
type probed struct {
	*Bind
	t      *testing.T
	peer   *RelayEndpoint
	direct netip.AddrPort
}

const probeIndex = 77

// also are the addresses the probe went to besides direct.
func newProbed(t *testing.T, also ...string) *probed {
	t.Helper()
	b := New()
	if _, _, err := b.Open(0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	sink, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sink.Close() })
	b.SetRelaySender(func(string, []byte) error { return nil })
	raw := make([]byte, 32)
	p := &probed{Bind: b, t: t, peer: &RelayEndpoint{Pubkey: base64.StdEncoding.EncodeToString(raw), raw: raw}, direct: netip.MustParseAddrPort(sink.LocalAddr().String())}
	p.probes(probeIndex, append([]string{p.direct.String()}, also...)...)
	return p
}

// probes sends the peer a new probe.
func (p *probed) probes(index uint32, to ...string) {
	p.Expect(p.peer.Pubkey, message(device.MessageInitiationType, device.MessageInitiationSize, index, 0), to...)
}

// data is a transport packet: the receiver's index and the packet's number.
func data(session uint32, counter uint64) []byte {
	m := message(device.MessageTransportType, 32, session, 0)
	binary.LittleEndian.PutUint64(m[8:], counter)
	return m
}

func (p *probed) answer(from netip.AddrPort, session uint32) {
	p.noteAnswer(from, message(device.MessageResponseType, device.MessageResponseSize, session, probeIndex))
}

// sends is what WireGuard sends the peer, which the relay has moved back.
func (p *probed) sends(bufs ...[]byte) {
	p.t.Helper()
	if err := p.Send(bufs, p.peer); err != nil {
		p.t.Fatal(err)
	}
}

// heldTo is where data in a session of this device that comes by the relay
// leaves the peer: at a direct address, or on the relay if it is not valid.
func (p *probed) heldTo(session uint32) netip.AddrPort {
	if ep, ok := p.overRelay(relayPacket{data: data(session, 3), ep: p.peer}).(*conn.StdNetEndpoint); ok {
		return ep.AddrPort
	}
	return netip.AddrPort{}
}

// Whoever sees a session's index can put it into an answer of their own. The
// next packet in that session says nothing about the answer: only the first
// packet of a session can have waited for one.
func TestAForgedAnswerThatNamesASessionInUseHoldsNothing(t *testing.T) {
	const inUse, real = 5, 88
	elsewhere := netip.MustParseAddrPort("127.0.0.1:9")
	t.Run("from the probed address", func(t *testing.T) {
		p := newProbed(t)
		p.answer(p.direct, inUse)
		p.sends(data(inUse, 41), data(inUse, 42))
		if at := p.heldTo(1); at.IsValid() {
			t.Fatalf("held to %v", at)
		}
	})
	t.Run("from elsewhere", func(t *testing.T) {
		p := newProbed(t)
		p.answer(elsewhere, inUse)
		p.sends(data(inUse, 41))
		p.sends(data(inUse, 0))
		if at := p.heldTo(1); at.IsValid() {
			t.Fatalf("held to %v", at)
		}
	})
	t.Run("a copy after the real one", func(t *testing.T) {
		p := newProbed(t)
		p.answer(p.direct, real)
		p.answer(elsewhere, real)
		p.sends(data(inUse, 41), data(real, 0)) // anywhere in a batch
		if at := p.heldTo(1); at != p.direct {
			t.Fatalf("held to %v, the peer answered from %v", at, p.direct)
		}
	})
	// This device sends nothing in a session the peer opened until the peer
	// has, so its first packet there may be yet to come.
	for _, first := range []string{"named before this device answers", "named after"} {
		t.Run("a session the peer opened, "+first, func(t *testing.T) {
			p := newProbed(t)
			answered := func() { p.sends(message(device.MessageResponseType, device.MessageResponseSize, 6, inUse)) }
			if first == "named after" {
				answered()
				p.answer(p.direct, inUse)
			} else {
				p.answer(p.direct, inUse)
				answered()
			}
			p.sends(data(inUse, 0))
			if at := p.heldTo(1); at.IsValid() {
				t.Fatalf("held to %v", at)
			}
		})
	}
}

func TestMadeUpAnswersTakeNoMemory(t *testing.T) {
	p := newProbed(t)
	const real = 1 << 30
	p.answer(p.direct, real)
	for i := uint32(1); i <= 20000; i++ {
		p.answer(p.direct, i)
	}
	if n := len(p.answers); n > 16 {
		t.Fatalf("%d answers to one probe are remembered", n)
	}
	p.sends(data(real, 0))
	if at := p.heldTo(1); at != p.direct {
		t.Fatalf("the answer that came first no longer counts: held to %v", at)
	}
	if n := len(p.answers); n != 0 {
		t.Fatalf("%d answers are remembered after one was taken", n)
	}
}

// A peer's list can hold an address that is somebody else's by now. What comes
// from there must not use up the room for the peer's own answer.
func TestMadeUpAnswersFromOneAddressLeaveRoomForAnother(t *testing.T) {
	var stale []string
	for i := 1; i <= 15; i++ {
		stale = append(stale, netip.AddrPortFrom(netip.AddrFrom4([4]byte{198, 51, 100, byte(i)}), 41641).String())
	}
	p := newProbed(t, stale...)
	const real = 1 << 30
	for i, from := range stale {
		for j := 0; j < 1000; j++ {
			p.answer(netip.MustParseAddrPort(from), uint32(1000*i+j+1))
		}
	}
	if n := len(p.answers); n > 32 {
		t.Fatalf("%d answers to one probe are remembered", n)
	}
	p.answer(p.direct, real)
	p.sends(data(real, 0))
	if at := p.heldTo(1); at != p.direct {
		t.Fatalf("held to %v, the peer answered from %v", at, p.direct)
	}
}

// A peer that starts again behind the relay handshakes there and then sends
// data in the session that opened. Its old direct address is gone. A handshake
// that was on the relay when the peer answered the probe opens no session, and
// the data around it is as old as the handshake.
func TestAPeerThatStartsAgainOverTheRelayIsHeldNoLonger(t *testing.T) {
	p := newProbed(t)
	const old, theirs, opened = 1, 9, 10
	p.answer(p.direct, 88)
	p.sends(data(88, 0))
	if ep := p.overRelay(relayPacket{data: message(device.MessageInitiationType, device.MessageInitiationSize, theirs, 0), ep: p.peer}); ep != conn.Endpoint(p.peer) {
		t.Fatalf("the peer's handshake over the relay is answered at %v", ep.DstToString())
	}
	p.sends(message(device.MessageResponseType, device.MessageResponseSize, opened, theirs))
	if at := p.heldTo(old); at != p.direct {
		t.Fatal("a handshake that was still on the relay ended the hold")
	}
	if at := p.heldTo(opened); at.IsValid() {
		t.Fatalf("a peer that came back over the relay is held to %v, where it was before", at)
	}
	if at := p.heldTo(old); at.IsValid() {
		t.Fatalf("held again to %v", at)
	}
}

// One initiation goes to every address of a peer, in both families. The peer
// is held to the one that answered.
func TestAnAnswerCountsFromEachAddressOfAProbeAndNoOther(t *testing.T) {
	const six, third = "[2001:db8::5]:41641", "198.51.100.7:41641"
	for _, from := range []string{"", six, third} {
		p := newProbed(t, six, "not an address", third)
		at := p.direct
		if from != "" {
			at = netip.MustParseAddrPort(from)
		}
		p.answer(netip.MustParseAddrPort("198.51.100.8:41641"), 87)
		p.sends(data(87, 0))
		if got := p.heldTo(1); got.IsValid() {
			t.Fatalf("held to %v, which was not probed", got)
		}
		p.answer(at, 88)
		p.sends(data(88, 0))
		if got := p.heldTo(1); got != at {
			t.Fatalf("held to %v, the peer answered from %v", got, at)
		}
	}
	var many []string
	for i := 1; i < 200; i++ {
		many = append(many, netip.AddrPortFrom(netip.AddrFrom4([4]byte{10, 0, 0, byte(i)}), 1).String())
	}
	p := newProbed(t, many...)
	if n := len(p.paths[p.peer.Pubkey].to); n > 16 {
		t.Fatalf("%d addresses of one probe are remembered", n)
	}
}

// The rounds of a punch follow each other within a fraction of a second. One
// that leaves just as the round before is answered must not end the hold, and
// is answered in its turn.
func TestTheNextRoundOfAPunchDoesNotEndTheHold(t *testing.T) {
	p := newProbed(t)
	p.answer(p.direct, 88)
	p.sends(data(88, 0))
	const other = "198.51.100.7:41641"
	p.probes(probeIndex+1, other)
	if at := p.heldTo(1); at != p.direct {
		t.Fatalf("a new probe ended the hold: held to %v", at)
	}
	p.noteAnswer(netip.MustParseAddrPort(other), message(device.MessageResponseType, device.MessageResponseSize, 89, probeIndex+1))
	p.sends(data(89, 0))
	if at := p.heldTo(1); at.String() != other {
		t.Fatalf("held to %v, the newest answer came from %v", at, other)
	}
	p.paths[p.peer.Pubkey].until = time.Now()
	if at := p.heldTo(1); at.IsValid() {
		t.Fatalf("the hold has no end: %v", at)
	}
}

// Each socket of the bind notes where questions and answers came from, and an
// answer leaves by the socket its question came in by.
func TestBothFamiliesHoldAPeerAndAnswerWhereItAsked(t *testing.T) {
	for _, at := range []struct{ network, address string }{{"udp4", "127.0.0.1"}, {"udp6", "[::1]"}} {
		t.Run(at.network, func(t *testing.T) {
			b := New()
			fns, port, err := b.Open(0)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			receive := fns[0]
			if at.network == "udp6" {
				if len(fns) != 3 {
					t.Fatal("this test needs an IPv6 loopback")
				}
				receive = fns[2]
			}
			b.SetRelaySender(func(string, []byte) error { return nil })
			peer, err := net.ListenPacket(at.network, at.address+":0")
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			to, err := net.ResolveUDPAddr(at.network, fmt.Sprintf("%s:%d", at.address, port))
			if err != nil {
				t.Fatal(err)
			}
			arrives := func(msg []byte) {
				t.Helper()
				if _, err := peer.WriteTo(msg, to); err != nil {
					t.Fatal(err)
				}
				if n, err := receive([][]byte{make([]byte, 2048)}, make([]int, 1), make([]conn.Endpoint, 1)); n != 1 || err != nil {
					t.Fatalf("%d packets, %v", n, err)
				}
			}
			raw := make([]byte, 32)
			p := &probed{Bind: b, t: t, peer: &RelayEndpoint{Pubkey: base64.StdEncoding.EncodeToString(raw), raw: raw}}
			p.probes(probeIndex, "198.51.100.7:41641", peer.LocalAddr().String())
			arrives(message(device.MessageResponseType, device.MessageResponseSize, 88, probeIndex))
			p.sends(data(88, 0))
			if got := p.heldTo(1); got.String() != peer.LocalAddr().String() {
				t.Fatalf("held to %v, the peer answered from %v", got, peer.LocalAddr())
			}
			arrives(message(device.MessageInitiationType, device.MessageInitiationSize, 41, 0))
			p.sends(message(device.MessageResponseType, device.MessageResponseSize, 5, 41))
			peer.SetReadDeadline(time.Now().Add(2 * time.Second))
			if n, _, err := peer.ReadFrom(make([]byte, 256)); err != nil || n != device.MessageResponseSize {
				t.Fatalf("the prober got %d bytes, %v", n, err)
			}
		})
	}
}

// Whoever sits at a probed address knows the probe for good. An answer long
// after it is not the peer's.
func TestALateAnswerHoldsNothing(t *testing.T) {
	p := newProbed(t)
	p.paths[p.peer.Pubkey].at = time.Now().Add(-4 * time.Second)
	p.answer(p.direct, 88)
	p.sends(data(88, 0))
	if at := p.heldTo(1); at.IsValid() {
		t.Fatalf("held to %v by an answer four seconds after the probe", at)
	}
	p.paths[p.peer.Pubkey].at = time.Now().Add(-2 * time.Second)
	p.answer(p.direct, 89)
	p.sends(data(89, 0))
	if at := p.heldTo(1); at != p.direct {
		t.Fatalf("held to %v, though the peer answered in time", at)
	}
}
