package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"slices"
	"strings"
	"time"

	"golang.zx2c4.com/wireguard/device"

	"fintex.au/mnet/internal/bind"
	"fintex.au/mnet/internal/netmap"
)

// Coordinated hole punching, the device's part. The control plane sees two
// devices' traffic go through its relay and asks both, at the same moment,
// to try each other's direct addresses (netmap.Punch). Each then sends
// rounds of probes to every candidate for about five seconds. A NAT or a
// carrier firewall lets the other side's probe in once its own device has
// sent to that address, so probes sent together get through where one side
// alone is refused.
//
// A round is one handshake initiation, the same one to every candidate, a
// moment apart (probeDirect): the data stays on the relay until an answer
// moves it.
//
// Both sides send initiations, so two can cross: each arrives while the other
// side still waits for the answer to its own. WireGuard drops its own then,
// and neither answer is accepted. Each side moves to the address the other's
// initiation came from, but with no answer nothing holds it there (see
// internal/bind/probe.go), and what is still on the relay moves it back. The
// first rounds of the two sides are meant to leave together, so they may well
// cross. The rounds after that must not, or a pair that crossed once would do
// so at each of them: the device with the smaller public key sends its rounds
// half way between the other's.

// punchRounds are the moments, from the word to punch, at which a round is
// sent: close together first, while the other side's NAT may still be
// closed, then further apart, so that an answer that takes up to a second
// still finds its initiation current. Each round's initiation replaces the
// one before.
var punchRounds = []time.Duration{
	0, 250 * time.Millisecond, 500 * time.Millisecond, time.Second,
	1500 * time.Millisecond, 2500 * time.Millisecond, 3500 * time.Millisecond,
}

// punchRoundsBetween are the moments for the device with the smaller key.
var punchRoundsBetween = []time.Duration{
	0, 375 * time.Millisecond, 750 * time.Millisecond, 1250 * time.Millisecond,
	2000 * time.Millisecond, 3000 * time.Millisecond, 4000 * time.Millisecond,
}

// startPunches starts a punch for each peer the map asks for that this
// device has as a peer, unless one is running for it already.
func (d *Daemon) startPunches(ctx context.Context, punches []netmap.Punch) {
	for _, p := range punches {
		raw, err := base64.StdEncoding.DecodeString(p.Peer)
		if err != nil || len(raw) != 32 {
			continue
		}
		d.peersMu.Lock()
		st := d.peers[p.Peer]
		if st == nil || st.punching {
			d.peersMu.Unlock()
			continue
		}
		st.punching = true
		d.peersMu.Unlock()
		var key device.NoisePublicKey
		copy(key[:], raw)
		rounds := punchRounds
		if d.state.PublicKey < p.Peer {
			rounds = punchRoundsBetween
		}
		d.loops.Add(1)
		go func(peer string) {
			defer d.loops.Done()
			d.punch(ctx, peer, key, rounds)
			d.peersMu.Lock()
			if st := d.peers[peer]; st != nil {
				st.punching = false
			}
			d.peersMu.Unlock()
		}(p.Peer)
	}
}

// punch sends the rounds for one peer. A round finds nothing to do while the
// peer is on a direct path, and the punch goes on: after two handshakes that
// crossed, the path can last for no longer than a packet takes over the relay.
func (d *Daemon) punch(ctx context.Context, peer string, key device.NoisePublicKey, rounds []time.Duration) {
	start := time.Now()
	for _, at := range rounds {
		if wait := time.Until(start.Add(at)); wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
		if !d.punchRound(peer, key, at) {
			return
		}
	}
}

// punchRound sends one round, at its moment in the punch, and reports whether
// another is worth sending: false once the peer is gone or has no address to
// try. The round's copies leave probeSpacing apart (probeDirect), and the next
// round waits for them.
//
// Without a session, WireGuard's own handshake may be on its way over the
// relay, sent by the very map that asked for the punch. A round would replace
// it, so the rounds leave it the time a tick's probe does.
func (d *Daemon) punchRound(peer string, key device.NoisePublicKey, at time.Duration) bool {
	d.deviceMu.RLock()
	if d.dev == nil || d.bind == nil {
		d.deviceMu.RUnlock()
		return false
	}
	var current bytes.Buffer
	if err := d.dev.IpcGetOperation(&current); err != nil {
		d.deviceMu.RUnlock()
		return false
	}
	s := parsePeerStats(current.String())[peer]
	if s == nil {
		d.deviceMu.RUnlock()
		return false
	}
	direct := s.endpoint != "" && !strings.HasPrefix(s.endpoint, bind.RelayPrefix)
	if direct || at < relayHandshakeWait && !hasSession(s, time.Now()) {
		d.deviceMu.RUnlock()
		return true
	}
	d.peersMu.Lock()
	st := d.peers[peer]
	var to []string
	if st != nil {
		to = slices.Clone(st.node.Endpoints)
	}
	d.peersMu.Unlock()
	packet, b := d.initiation(key, to), d.bind
	d.deviceMu.RUnlock()
	if packet == nil {
		return false
	}
	sendCopies(b, packet, to)
	return true
}
