package bind

import (
	"encoding/binary"
	"net/netip"
	"slices"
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
// An answer from a probed address that WireGuard has accepted shows that the
// peer could be heard from there a moment ago. It does not show that this
// device is heard there: a probe goes to several addresses, and the peer may
// have got it at another. For directHold after the answer, the peer's data that
// comes by the relay is taken as before but does not move the peer. The other
// side needs no such rule, and may be a release without it: it follows this one
// as soon as the relay has nothing left on its way.
//
// Nobody but WireGuard can check an answer, and it does not say when it has.
// Anybody can send one, so an answer counts for nothing until WireGuard acts
// on it (noteSent).
//
// The answer itself goes back the way the probe came. WireGuard sends it to
// where the peer's last packet came from, and while it makes the answer, which
// takes a phone a millisecond or more, that is often one from the relay again.

// directHold covers what is on the relay in both directions when the answer
// comes, with room for a queue. A direct path that dies right after its answer
// keeps the peer from the relay for this long and then until the peer's next
// packet from there, unless the peer starts a new session over the relay.
const directHold = 5 * time.Second

// directPath is what the bind knows of the newest probe of one peer.
type directPath struct {
	sent uint32    // the sender index of the probe
	at   time.Time // when it was made
	// Where its copies go, at most maxAddresses, until WireGuard has accepted
	// an answer.
	to []netip.AddrPort
	// The sessions that answers from there named, which WireGuard has yet to
	// check: at most maxAnswers for each address.
	sessions []uint32
	// The path the peer is held to, once WireGuard has accepted an answer.
	held  *conn.StdNetEndpoint
	until time.Time
	// The session that the peer's newest handshake over the relay opened
	// since then, by this device's index. Data in it ends the hold.
	reopened bool
	session  uint32
}

// probeAnswer is an answer to a probe that WireGuard has yet to check.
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
	// probeAnswerWithin is how long an answer to a probe counts, the way there
	// and back and the time its copies take to leave. Without an end, whoever
	// sits at a probed address could wait for a session worth naming.
	probeAnswerWithin = 3 * time.Second
	// answerWithin is how long WireGuard may take to answer an initiation.
	answerWithin = time.Second
	// maxQuestions bounds the memory that made-up initiations can take. Past
	// it, answers go where WireGuard sends them.
	maxQuestions = 256
	// maxAnswers is how many answers to one probe are remembered from each of
	// its addresses. The peer sends one; the others are made up. The limit is
	// for each address, so that whoever has one of them by now cannot use up
	// the room for the peer's own answer from another.
	maxAnswers = 2
	// maxAddresses is how many addresses of one probe are remembered, as many
	// as the control plane keeps for a device. A peer that answers from one
	// past them is not held.
	maxAddresses = 16
)

// Expect tells the bind of a handshake initiation for peer that is about to
// be sent to direct addresses, the same one to each. If one of them answers,
// the peer is kept there for a moment.
//
// It replaces the peer's probe before this one, whose answer WireGuard would
// refuse by now, and all addresses are named at once: copies of the two may
// still be leaving in turns. A hold that has begun goes on.
func (b *Bind) Expect(peer string, initiation []byte, to ...string) {
	if len(initiation) != device.MessageInitiationSize {
		return
	}
	var at []netip.AddrPort
	for _, s := range to {
		if a, err := netip.ParseAddrPort(s); err == nil && len(at) < maxAddresses {
			at = append(at, unmapped(a))
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	path := b.paths[peer]
	if path == nil {
		path = &directPath{}
		if b.paths == nil {
			b.paths = map[string]*directPath{}
		}
		b.paths[peer] = path
	}
	b.forgetAnswers(path)
	path.sent, path.to, path.at = binary.LittleEndian.Uint32(initiation[4:]), at, time.Now()
}

// forgetAnswers drops the answers to a probe that WireGuard has not accepted.
// The caller holds b.mu.
func (b *Bind) forgetAnswers(path *directPath) {
	for _, session := range path.sessions {
		delete(b.answers, session)
	}
	path.sessions = nil
}

// answersFrom counts the answers to a probe that came from one address. The
// caller holds b.mu.
func (b *Bind) answersFrom(path *directPath, from netip.AddrPort) (n int) {
	for _, session := range path.sessions {
		if b.answers[session].from == from {
			n++
		}
	}
	return n
}

func unmapped(a netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(a.Addr().Unmap(), a.Port())
}

// noteQuestion remembers where an initiation came from, by the sender index
// that its answer will name. The first counts: WireGuard answers an initiation
// once, and what comes later with the same index is a copy.
func (b *Bind) noteQuestion(src netip.AddrPort, msg []byte) {
	if len(msg) != device.MessageInitiationSize || msg[0] != device.MessageInitiationType {
		return
	}
	now := time.Now()
	sender := binary.LittleEndian.Uint32(msg[4:])
	b.mu.Lock()
	defer b.mu.Unlock()
	if q, ok := b.questions[sender]; ok && now.Sub(q.at) < answerWithin {
		return
	}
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
	b.questions[sender] = question{from: src, at: now}
}

// backTo is where to send bufs that WireGuard sends to ep: an answer to an
// initiation from the UDP socket goes to the address that came from. WireGuard
// makes an answer only once it has checked the initiation, so what goes out
// here also says which sessions the peers opened.
func (b *Bind) backTo(bufs [][]byte, ep conn.Endpoint) conn.Endpoint {
	if len(bufs) != 1 || len(bufs[0]) != device.MessageResponseSize || bufs[0][0] != device.MessageResponseType {
		return ep
	}
	session, sender := binary.LittleEndian.Uint32(bufs[0][4:]), binary.LittleEndian.Uint32(bufs[0][8:])
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.answers, sender)
	b.theirs[b.nextTheirs%len(b.theirs)] = sender
	b.nextTheirs++
	if q, ok := b.questions[sender]; ok {
		delete(b.questions, sender)
		if time.Since(q.at) < answerWithin {
			return &conn.StdNetEndpoint{AddrPort: q.from}
		}
	}
	if relay, ok := ep.(*RelayEndpoint); ok {
		if path := b.paths[relay.Pubkey]; path != nil && path.held != nil {
			path.reopened, path.session = true, session
		}
	}
	return ep
}

// noteAnswer remembers the session that an answer to a probe names, by the
// index the peer chose for it. The answer must come from a probed address: a
// peer that answers from another one is not held, and roams as before.
func (b *Bind) noteAnswer(src netip.AddrPort, msg []byte) {
	if len(msg) != device.MessageResponseSize || msg[0] != device.MessageResponseType {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	from := unmapped(src)
	session, sent := binary.LittleEndian.Uint32(msg[4:]), binary.LittleEndian.Uint32(msg[8:])
	if _, ok := b.answers[session]; ok || slices.Contains(b.theirs[:], session) {
		return
	}
	for _, path := range b.paths {
		if path.sent != sent || time.Since(path.at) > probeAnswerWithin || !slices.Contains(path.to, from) || b.answersFrom(path, from) >= maxAnswers {
			continue
		}
		if b.answers == nil {
			b.answers = map[uint32]probeAnswer{}
		}
		b.answers[session] = probeAnswer{path: path, from: from}
		path.sessions = append(path.sessions, session)
		return
	}
}

// noteSent begins the hold once WireGuard sends the first packet, number zero,
// of the session that an answer named, whichever way it sends it. In a session
// that this device opened, that packet waits for an answer WireGuard has
// checked, and follows it at once. A later packet shows nothing: the index of
// a session in use can be read off the wire and put into a made-up answer.
// Nor does the first packet of a session that the peer opened (theirs).
//
// There is hardly ever an answer to wait for, and then nothing is looked at.
func (b *Bind) noteSent(bufs [][]byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.answers) == 0 {
		return
	}
	for _, buf := range bufs {
		if len(buf) < device.MessageTransportHeaderSize || buf[0] != device.MessageTransportType || binary.LittleEndian.Uint64(buf[8:]) != 0 {
			continue
		}
		if answer, ok := b.answers[binary.LittleEndian.Uint32(buf[4:])]; ok {
			path := answer.path
			b.forgetAnswers(path)
			path.to, path.reopened = nil, false
			path.held, path.until = &conn.StdNetEndpoint{AddrPort: answer.from}, time.Now().Add(directHold)
		}
	}
}

// overRelay is the endpoint WireGuard is given for a packet that came by the
// relay. Only data is held to the direct path: a handshake that a peer starts
// there may mean that it has restarted and is at its old address no more. If
// it has, it goes on to send data in the session that handshake opened, and
// the hold is over. A handshake that was merely still on the relay when the
// probe was answered opens none: the peer gave it up to answer the probe.
func (b *Bind) overRelay(p relayPacket) conn.Endpoint {
	if len(p.data) == 0 || p.data[0] != device.MessageTransportType {
		return p.ep
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if path := b.paths[p.ep.Pubkey]; path != nil && path.held != nil {
		back := path.reopened && len(p.data) >= device.MessageTransportHeaderSize && binary.LittleEndian.Uint32(p.data[4:]) == path.session
		if !back && time.Now().Before(path.until) {
			return path.held
		}
		path.held, path.reopened = nil, false
	}
	return p.ep
}
