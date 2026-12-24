package bind

import (
	"encoding/binary"
	"net/netip"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
)

// A direct path that has just answered is kept for a moment.
//
// WireGuard sends to where a peer's last packet came from. The relay is
// usually the longer way, so when a probe of a direct address is answered,
// what the peer sent before is still on the relay and arrives after the
// answer. Each such packet moved the peer back to the relay, and what then
// went out there moved the other side back in turn: a pair with a working
// direct path stayed on the relay for as long as it had something to say.
//
// An answered probe proves the path both ways: the peer got the probe there
// and this device got the answer. For directHold after it, the peer's data
// that comes by the relay is taken as before but does not move the peer. The
// other side needs no such rule, and may be a release without it: it follows
// this one as soon as the relay has nothing left on its way.
//
// The answer itself goes back the way the probe came. WireGuard sends it to
// where the peer's last packet came from, and while it makes the answer, which
// takes a phone a millisecond or more, that is often one from the relay again.

// directHold covers what is on the relay in both directions when the answer
// comes, with room for a queue. It is also the longest a direct path that
// dies right after its answer keeps the peer from the relay.
const directHold = 5 * time.Second

// directPath is what the bind knows of the newest probe of one peer.
type directPath struct {
	sent uint32 // the sender index of the probe
	// The path the peer is held to, once WireGuard has taken an answer.
	held  *conn.StdNetEndpoint
	until time.Time
}

// probeAnswer is what answered a probe, which WireGuard has yet to check.
type probeAnswer struct {
	path *directPath
	from netip.AddrPort
}

// question is where a handshake initiation came from on the UDP socket.
type question struct {
	from netip.AddrPort
	at   time.Time
}

const (
	// answerWithin is how long WireGuard may take to answer an initiation.
	answerWithin = time.Second
	// maxQuestions bounds the memory that made-up initiations can take. Past
	// it, answers go where WireGuard sends them.
	maxQuestions = 256
)

// Probe sends one handshake initiation for peer to a direct address, and
// keeps the peer there for a moment if it is answered.
func (b *Bind) Probe(peer string, initiation []byte, to string) error {
	ep, err := b.ParseEndpoint(to)
	if err != nil {
		return err
	}
	if len(initiation) == device.MessageInitiationSize {
		b.mu.Lock()
		if b.paths == nil {
			b.paths = map[string]*directPath{}
		}
		for session, answer := range b.answers {
			if answer.path == b.paths[peer] {
				delete(b.answers, session) // never taken
			}
		}
		b.paths[peer] = &directPath{sent: binary.LittleEndian.Uint32(initiation[4:])}
		b.mu.Unlock()
	}
	return b.Send([][]byte{initiation}, ep)
}

// noteQuestion remembers where an initiation came from, by the sender index
// that its answer will name.
func (b *Bind) noteQuestion(src netip.AddrPort, msg []byte) {
	if len(msg) != device.MessageInitiationSize || msg[0] != device.MessageInitiationType {
		return
	}
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.questions) >= maxQuestions {
		for sender, q := range b.questions {
			if now.Sub(q.at) >= answerWithin {
				delete(b.questions, sender)
			}
		}
		if len(b.questions) >= maxQuestions {
			return
		}
	}
	if b.questions == nil {
		b.questions = map[uint32]question{}
	}
	b.questions[binary.LittleEndian.Uint32(msg[4:])] = question{from: src, at: now}
}

// backTo is where to send bufs that WireGuard sends to ep: an answer to an
// initiation from the UDP socket goes to the address that came from. WireGuard
// makes an answer only once it has checked the initiation.
func (b *Bind) backTo(bufs [][]byte, ep conn.Endpoint) conn.Endpoint {
	if len(bufs) != 1 || len(bufs[0]) != device.MessageResponseSize || bufs[0][0] != device.MessageResponseType {
		return ep
	}
	sender := binary.LittleEndian.Uint32(bufs[0][8:])
	b.mu.Lock()
	defer b.mu.Unlock()
	q, ok := b.questions[sender]
	if !ok {
		return ep
	}
	delete(b.questions, sender)
	if time.Since(q.at) >= answerWithin {
		return ep
	}
	return &conn.StdNetEndpoint{AddrPort: q.from}
}

// noteAnswer remembers a packet from src that answers a probe, by the index
// the peer chose for the new session.
func (b *Bind) noteAnswer(src netip.AddrPort, msg []byte) {
	if len(msg) != device.MessageResponseSize || msg[0] != device.MessageResponseType {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, path := range b.paths {
		if path.held == nil && path.sent == binary.LittleEndian.Uint32(msg[8:]) {
			if b.answers == nil {
				b.answers = map[uint32]probeAnswer{}
			}
			b.answers[binary.LittleEndian.Uint32(msg[4:])] = probeAnswer{path: path, from: src}
		}
	}
}

// noteSent begins the hold once WireGuard sends in the session that an answer
// opened, whichever way it sends: it does so only after it has checked the
// answer. There is hardly ever an answer to wait for, and then nothing is
// looked at.
func (b *Bind) noteSent(bufs [][]byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.answers) == 0 {
		return
	}
	for _, buf := range bufs {
		if len(buf) < device.MessageTransportHeaderSize || buf[0] != device.MessageTransportType {
			continue
		}
		session := binary.LittleEndian.Uint32(buf[4:])
		if answer, ok := b.answers[session]; ok {
			delete(b.answers, session)
			answer.path.held, answer.path.until = &conn.StdNetEndpoint{AddrPort: answer.from}, time.Now().Add(directHold)
		}
	}
}

// overRelay is the endpoint WireGuard is given for a packet that came by the
// relay. Only data is held to the direct path: a handshake that a peer starts
// there may mean that it has restarted and is at its old address no more.
func (b *Bind) overRelay(p relayPacket) conn.Endpoint {
	if len(p.data) == 0 || p.data[0] != device.MessageTransportType {
		return p.ep
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if path := b.paths[p.ep.Pubkey]; path != nil && path.held != nil {
		if time.Now().Before(path.until) {
			return path.held
		}
		delete(b.paths, p.ep.Pubkey)
	}
	return p.ep
}
