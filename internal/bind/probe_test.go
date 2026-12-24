package bind

import (
	"encoding/base64"
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
	"time"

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
	if err := b.Probe(peer, message(device.MessageInitiationType, device.MessageInitiationSize, probe, 0), direct.String()); err != nil {
		t.Fatal(err)
	}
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
	for i := uint32(0); i < 4*maxQuestions; i++ {
		b.noteQuestion(at, message(device.MessageInitiationType, device.MessageInitiationSize, 1000+i, 0))
	}
	if n := len(b.questions); n > maxQuestions {
		t.Fatalf("%d initiations remembered", n)
	}
}
