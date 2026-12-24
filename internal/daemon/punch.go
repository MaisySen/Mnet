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
// Both sides send initiations, so two can cross. That costs nothing here:
// each side moves to the address the other's initiation came from, and the
// session the relay carried goes on over the direct path.

// punchRounds are the moments, from the word to punch, at which a round is
// sent: close together first, while the other side's NAT may still be
// closed, then further apart, so that an answer that takes up to a second
// still finds its initiation current. Each round's initiation replaces the
// one before.
var punchRounds = []time.Duration{
	0, 250 * time.Millisecond, 500 * time.Millisecond, time.Second,
	1500 * time.Millisecond, 2500 * time.Millisecond, 3500 * time.Millisecond,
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
		d.loops.Add(1)
		go func(peer string) {
			defer d.loops.Done()
			d.punch(ctx, peer, key)
			d.peersMu.Lock()
			if st := d.peers[peer]; st != nil {
				st.punching = false
			}
			d.peersMu.Unlock()
		}(p.Peer)
	}
}

// punch sends the rounds for one peer, and stops as soon as the peer is on
// a direct path.
func (d *Daemon) punch(ctx context.Context, peer string, key device.NoisePublicKey) {
	start := time.Now()
	for _, at := range punchRounds {
		if wait := time.Until(start.Add(at)); wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
		if !d.punchRound(peer, key) {
			return
		}
	}
}

// punchRound sends one round and reports whether another is worth sending:
// false once the peer is direct, gone, or has no address to try. The round's
// copies leave probeSpacing apart (probeDirect), and the next round waits
// for them.
func (d *Daemon) punchRound(peer string, key device.NoisePublicKey) bool {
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
	if s := parsePeerStats(current.String())[peer]; s == nil || s.endpoint != "" && !strings.HasPrefix(s.endpoint, bind.RelayPrefix) {
		d.deviceMu.RUnlock()
		return false
	}
	d.peersMu.Lock()
	st := d.peers[peer]
	var to []string
	if st != nil {
		to = slices.Clone(st.node.Endpoints)
	}
	d.peersMu.Unlock()
	var packet []byte
	if len(to) > 0 { // a new initiation ends the handshake before it
		packet = d.initiation(key)
	}
	b := d.bind
	d.deviceMu.RUnlock()
	if packet == nil {
		return false
	}
	sendCopies(b, peer, packet, to)
	return true
}
