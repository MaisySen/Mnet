package daemon

import (
	"encoding/base64"
	"encoding/binary"

	"golang.org/x/crypto/blake2s"
	"golang.zx2c4.com/wireguard/device"
)

// directProbe is one handshake to send to a direct address of a peer whose
// data goes over the relay.
type directProbe struct {
	key device.NoisePublicKey
	to  string
}

// probeDirect sends a peer one WireGuard handshake initiation at a direct
// address without changing where the peer's data goes. WireGuard moves a peer
// to the address a handshake answer comes from, so an answer puts the peer on
// the direct path and silence leaves it on the relay.
//
// Peer.SendHandshakeInitiation cannot do this: it sends to the peer's current
// endpoint, at most once in five seconds, and pointing the endpoint at the
// address for the send and back afterwards would undo an answer that came
// first.
func (d *Daemon) probeDirect(p directProbe) {
	if d.bind == nil || d.dev == nil {
		return
	}
	peer := d.dev.LookupPeer(p.key)
	if peer == nil {
		return
	}
	// Looked at first: a new initiation ends the handshake before it.
	if _, err := d.bind.ParseEndpoint(p.to); err != nil {
		return
	}
	msg, err := d.dev.CreateMessageInitiation(peer)
	if err != nil {
		return
	}
	_ = d.bind.Probe(base64.StdEncoding.EncodeToString(p.key[:]), marshalInitiation(msg, p.key), p.to)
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
