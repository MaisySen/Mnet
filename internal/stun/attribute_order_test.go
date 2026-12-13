package stun

import (
	"encoding/binary"
	"testing"
)

func bindingResponseWith(txid TxID, attrs ...[]byte) []byte {
	msg := make([]byte, 20)
	binary.BigEndian.PutUint16(msg[0:], bindingResponse)
	binary.BigEndian.PutUint32(msg[4:], magicCookie)
	copy(msg[8:], txid[:])
	for _, attr := range attrs {
		msg = append(msg, attr...)
	}
	binary.BigEndian.PutUint16(msg[2:], uint16(len(msg)-20))
	return msg
}

func mappedAttr(ip [4]byte, port uint16) []byte {
	attr := []byte{0x00, attrMapped, 0x00, 0x08, 0x00, 0x01, 0, 0, ip[0], ip[1], ip[2], ip[3]}
	binary.BigEndian.PutUint16(attr[6:], port)
	return attr
}

func xorMappedAttr(ip [4]byte, port uint16) []byte {
	cookie := [4]byte{0x21, 0x12, 0xa4, 0x42}
	attr := []byte{0x00, attrXorMapped, 0x00, 0x08, 0x00, 0x01, 0, 0, ip[0] ^ cookie[0], ip[1] ^ cookie[1], ip[2] ^ cookie[2], ip[3] ^ cookie[3]}
	binary.BigEndian.PutUint16(attr[6:], port^uint16(magicCookie>>16))
	return attr
}

// Servers that also speak classic STUN send MAPPED-ADDRESS before
// XOR-MAPPED-ADDRESS. The XOR form exists because address-rewriting NATs
// alter the plain one, so it must win regardless of attribute order;
// otherwise the daemon advertises the rewritten private address to peers.
func TestXorMappedAddressWinsOverEarlierMappedAddress(t *testing.T) {
	_, txid := NewRequest()
	rewritten, reflexive := [4]byte{192, 168, 1, 5}, [4]byte{203, 0, 113, 9}
	for name, msg := range map[string][]byte{
		"mapped first": bindingResponseWith(txid, mappedAttr(rewritten, 40000), xorMappedAttr(reflexive, 51234)),
		"xor first":    bindingResponseWith(txid, xorMappedAttr(reflexive, 51234), mappedAttr(rewritten, 40000)),
	} {
		endpoint, err := ParseResponse(msg, txid)
		if err != nil || endpoint != "203.0.113.9:51234" {
			t.Errorf("%s: endpoint %q err %v", name, endpoint, err)
		}
	}
	// A classic server that sends only MAPPED-ADDRESS is still usable.
	endpoint, err := ParseResponse(bindingResponseWith(txid, mappedAttr(reflexive, 51234)), txid)
	if err != nil || endpoint != "203.0.113.9:51234" {
		t.Errorf("mapped only: endpoint %q err %v", endpoint, err)
	}
}
