// Package stun builds and parses minimal RFC 5389 binding messages. The
// daemon sends requests from the WireGuard socket itself, so the NAT
// mapping it discovers is the mapping WireGuard uses.
package stun

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net/netip"
)

const (
	bindingRequest  = 0x0001
	bindingResponse = 0x0101
	magicCookie     = 0x2112A442
	attrXorMapped   = 0x0020
	attrMapped      = 0x0001
)

// TxID identifies one request.
type TxID [12]byte

// DefaultServers are public STUN servers tried in order.
var DefaultServers = []string{
	"stun.l.google.com:19302",
	"stun.cloudflare.com:3478",
	"stun1.l.google.com:19302",
}

// NewRequest builds a binding request and its transaction ID.
func NewRequest() ([]byte, TxID) {
	var txid TxID
	rand.Read(txid[:])
	req := make([]byte, 20)
	binary.BigEndian.PutUint16(req[0:], bindingRequest)
	binary.BigEndian.PutUint16(req[2:], 0)
	binary.BigEndian.PutUint32(req[4:], magicCookie)
	copy(req[8:], txid[:])
	return req, txid
}

// ParseResponse extracts the reflexive address from a binding response
// matching txid.
func ParseResponse(msg []byte, txid TxID) (string, error) {
	if len(msg) < 20 || binary.BigEndian.Uint16(msg[0:]) != bindingResponse {
		return "", errors.New("not a binding response")
	}
	if binary.BigEndian.Uint32(msg[4:]) != magicCookie {
		return "", errors.New("bad cookie")
	}
	var got TxID
	copy(got[:], msg[8:20])
	if got != txid {
		return "", errors.New("transaction mismatch")
	}
	length := int(binary.BigEndian.Uint16(msg[2:]))
	if len(msg) < 20+length {
		return "", errors.New("short message")
	}
	if length%4 != 0 {
		return "", errors.New("unaligned message length")
	}
	// A UDP datagram may contain trailing bytes. They are not part of the
	// header-declared STUN message and must never satisfy an attribute body.
	end := 20 + length
	endpoint, plain := "", ""
	off := 20
	for off+4 <= end {
		typ := binary.BigEndian.Uint16(msg[off:])
		l := int(binary.BigEndian.Uint16(msg[off+2:]))
		padded := (l + 3) &^ 3
		if off+4+padded > end {
			return "", errors.New("attribute exceeds message")
		}

		val := msg[off+4 : off+4+l]
		switch typ {
		case attrXorMapped:
			if ap, ok := mappedAddress(val, true, txid); ok && endpoint == "" {
				endpoint = ap.String()
			}
		case attrMapped:
			if ap, ok := mappedAddress(val, false, txid); ok && plain == "" {
				plain = ap.String()
			}
		}
		off += 4 + padded
	}
	// XOR-MAPPED-ADDRESS wins in either order: address-rewriting NATs alter
	// the plain attribute. It remains the fallback for classic servers.
	if endpoint == "" {
		endpoint = plain
	}
	if endpoint != "" {
		return endpoint, nil
	}
	return "", errors.New("no mapped address in response")
}

// mappedAddress reads a MAPPED-ADDRESS or XOR-MAPPED-ADDRESS body: family 1
// is IPv4 (4 address bytes), family 2 IPv6 (16). The XOR form hides the port
// and the first 4 address bytes under the magic cookie, and the rest of an
// IPv6 address under the transaction ID (RFC 5389 15.2). The endpoint is
// written as netip writes it: a.b.c.d:port or [v6]:port.
func mappedAddress(val []byte, xor bool, txid TxID) (netip.AddrPort, bool) {
	if len(val) < 4 {
		return netip.AddrPort{}, false
	}
	size := 0
	switch val[1] {
	case 0x01:
		size = 4
	case 0x02:
		size = 16
	default:
		return netip.AddrPort{}, false
	}
	if len(val) < 4+size {
		return netip.AddrPort{}, false
	}
	port := binary.BigEndian.Uint16(val[2:])
	raw := make([]byte, size)
	copy(raw, val[4:4+size])
	if xor {
		port ^= uint16(magicCookie >> 16)
		var key [16]byte
		binary.BigEndian.PutUint32(key[0:], magicCookie)
		copy(key[4:], txid[:])
		for i := range raw {
			raw[i] ^= key[i]
		}
	}
	addr, _ := netip.AddrFromSlice(raw)
	return netip.AddrPortFrom(addr, port), true
}
