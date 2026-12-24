package daemon

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net"
	"time"

	"golang.org/x/crypto/blake2s"
	"golang.zx2c4.com/wireguard/device"

	"fintex.au/mnet/internal/bind"
)

// directProbe is one handshake to send to the direct addresses of a peer
// whose data goes over the relay.
type directProbe struct {
	key device.NoisePublicKey
	to  []string
}

// probeSpacing is the gap between the copies of one probe. A device of
// 0.11.0 passes every copy of an initiation to WireGuard, which can take two
// copies handled together as two handshakes and keep keys the sender does
// not have (see internal/bind/copies.go). A copy that arrives this long
// after the first finds it taken, and is refused as a replay.
const probeSpacing = 25 * time.Millisecond

// probeDirect sends a peer one WireGuard handshake initiation at its direct
// addresses without changing where the peer's data goes. WireGuard moves a
// peer to the address a handshake answer comes from, so an answer puts the
// peer on the direct path that answered first and silence leaves it on the
// relay.
//
// The same initiation goes to every address, probeSpacing apart, from a
// goroutine of its own so that the map is not held meanwhile. WireGuard
// keeps only its newest initiation (CreateMessageInitiation drops the index
// of the one before), so one initiation per address would leave only the
// last address able to answer.
//
// Peer.SendHandshakeInitiation cannot do this: it sends to the peer's current
// endpoint, at most once in five seconds, and pointing the endpoint at the
// address for the send and back afterwards would undo an answer that came
// first. The caller holds deviceMu for reading.
func (d *Daemon) probeDirect(p directProbe) {
	packet := d.initiation(p.key, p.to)
	if packet == nil {
		return
	}
	b := d.bind
	d.loops.Add(1)
	go func() {
		defer d.loops.Done()
		sendCopies(b, packet, p.to)
	}()
}

// initiation makes a new handshake initiation for the peer, ready to send to
// the addresses, and has the bind expect an answer from them. Without an
// address there is none: a new initiation ends the handshake before it. The
// caller holds deviceMu for reading.
func (d *Daemon) initiation(key device.NoisePublicKey, to []string) []byte {
	if d.bind == nil || d.dev == nil || len(to) == 0 {
		return nil
	}
	peer := d.dev.LookupPeer(key)
	if peer == nil {
		return nil
	}
	msg, err := d.dev.CreateMessageInitiation(peer)
	if err != nil {
		return nil
	}
	packet := marshalInitiation(msg, key)
	d.bind.Expect(base64.StdEncoding.EncodeToString(key[:]), packet, to...)
	return packet
}

// sendCopies sends packet to each address, probeSpacing apart, until the
// bind closes.
func sendCopies(b *bind.Bind, packet []byte, to []string) {
	for i, addr := range to {
		if i > 0 {
			time.Sleep(probeSpacing)
		}
		ep, err := b.ParseEndpoint(addr)
		if err != nil {
			continue
		}
		if err := b.Send([][]byte{packet}, ep); errors.Is(err, net.ErrClosed) {
			return
		}
	}
}

// marshalInitiation lays an initiation out as WireGuard does and adds its
// first MAC, keyed by the receiver's public key, as WireGuard's AddMacs does.
// The second MAC stays zero: only a receiver under load that has sent this
// device a cookie asks for it, and then the probe goes unanswered like any
// other.
func marshalInitiation(msg *device.MessageInitiation, receiver device.NoisePublicKey) []byte {
	b := make([]byte, device.MessageInitiationSize)
	binary.LittleEndian.PutUint32(b[0:], msg.Type)
	binary.LittleEndian.PutUint32(b[4:], msg.Sender)
	n := 8
	n += copy(b[n:], msg.Ephemeral[:])
	n += copy(b[n:], msg.Static[:])
	n += copy(b[n:], msg.Timestamp[:])
	var key [blake2s.Size]byte
	h, _ := blake2s.New256(nil)
	h.Write([]byte(device.WGLabelMAC1))
	h.Write(receiver[:])
	h.Sum(key[:0])
	mac, _ := blake2s.New128(key[:])
	mac.Write(b[:n])
	mac.Sum(b[n:n])
	return b
}
