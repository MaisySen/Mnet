package stun

import (
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
	"time"
)

// response builds a binding response for txid holding the given attributes.
func response(txid TxID, attrs ...[]byte) []byte {
	msg := make([]byte, 20)
	binary.BigEndian.PutUint16(msg[0:], bindingResponse)
	binary.BigEndian.PutUint32(msg[4:], magicCookie)
	copy(msg[8:], txid[:])
	for _, a := range attrs {
		msg = append(msg, a...)
	}
	binary.BigEndian.PutUint16(msg[2:], uint16(len(msg)-20))
	return msg
}

// xorMapped6 is an XOR-MAPPED-ADDRESS for an IPv6 endpoint (RFC 5389 15.2):
// the address is XORed with the magic cookie and then the transaction ID.
func xorMapped6(txid TxID, ap netip.AddrPort) []byte {
	a := make([]byte, 4+20)
	binary.BigEndian.PutUint16(a[0:], attrXorMapped)
	binary.BigEndian.PutUint16(a[2:], 20)
	a[5] = 0x02
	binary.BigEndian.PutUint16(a[6:], ap.Port()^uint16(magicCookie>>16))
	var key [16]byte
	binary.BigEndian.PutUint32(key[0:], magicCookie)
	copy(key[4:], txid[:])
	ip := ap.Addr().As16()
	for i := range ip {
		a[8+i] = ip[i] ^ key[i]
	}
	return a
}

func mapped6(ap netip.AddrPort) []byte {
	a := make([]byte, 4+20)
	binary.BigEndian.PutUint16(a[0:], attrMapped)
	binary.BigEndian.PutUint16(a[2:], 20)
	a[5] = 0x02
	binary.BigEndian.PutUint16(a[6:], ap.Port())
	ip := ap.Addr().As16()
	copy(a[8:], ip[:])
	return a
}

// A phone on mobile data usually has a global IPv6 address and no NAT on it.
// STUN over IPv6 is how the engine learns that address and the port the
// carrier's firewall sees, without reading the interface list (which Android
// refuses an app).
func TestParseResponseReadsAnIPv6XorMappedAddress(t *testing.T) {
	_, txid := NewRequest()
	want := netip.MustParseAddrPort("[2001:db8:1234:5678:9abc:def0:1:2]:41641")
	got, err := ParseResponse(response(txid, xorMapped6(txid, want)), txid)
	if err != nil {
		t.Fatal(err)
	}
	if got != want.String() {
		t.Fatalf("parsed %q, want %q", got, want)
	}
	if _, err := netip.ParseAddrPort(got); err != nil {
		t.Fatalf("endpoint %q is not an address and port: %v", got, err)
	}
}

func TestParseResponseFallsBackToAPlainIPv6MappedAddress(t *testing.T) {
	_, txid := NewRequest()
	want := netip.MustParseAddrPort("[2001:db8::7]:3478")
	got, err := ParseResponse(response(txid, mapped6(want)), txid)
	if err != nil || got != want.String() {
		t.Fatalf("parsed %q, %v; want %q", got, err, want)
	}
}

// An IPv6 attribute with a short body is not an address.
func TestParseResponseRefusesAShortIPv6Address(t *testing.T) {
	_, txid := NewRequest()
	attr := xorMapped6(txid, netip.MustParseAddrPort("[2001:db8::1]:1"))
	binary.BigEndian.PutUint16(attr[2:], 8) // claims 8 bytes: an IPv4 length
	if got, err := ParseResponse(response(txid, attr[:12]), txid); err == nil {
		t.Fatalf("accepted %q from an IPv6 attribute with an IPv4 length", got)
	}
}

// The v4 form stays exactly as before: a.b.c.d:port.
func TestParseResponseKeepsTheIPv4Form(t *testing.T) {
	_, txid := NewRequest()
	a := make([]byte, 12)
	binary.BigEndian.PutUint16(a[0:], attrXorMapped)
	binary.BigEndian.PutUint16(a[2:], 8)
	a[5] = 0x01
	binary.BigEndian.PutUint16(a[6:], 51234^uint16(magicCookie>>16))
	for i, b := range []byte{203, 0, 113, 9} {
		a[8+i] = b ^ []byte{0x21, 0x12, 0xa4, 0x42}[i]
	}
	if got, err := ParseResponse(response(txid, a), txid); err != nil || got != "203.0.113.9:51234" {
		t.Fatalf("parsed %q, %v", got, err)
	}
}

// A real round trip over the IPv6 loopback, as the engine does it.
func TestRoundTripOverIPv6(t *testing.T) {
	srv, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback})
	if err != nil {
		t.Fatalf("no IPv6 loopback on this machine: %v", err)
	}
	defer srv.Close()
	go func() {
		buf := make([]byte, 512)
		n, src, err := srv.ReadFromUDPAddrPort(buf)
		if err != nil || n < 20 {
			return
		}
		var txid TxID
		copy(txid[:], buf[8:20])
		srv.WriteToUDPAddrPort(response(txid, xorMapped6(txid, src)), src)
	}()
	cli, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	req, txid := NewRequest()
	if _, err := cli.WriteToUDPAddrPort(req, srv.LocalAddr().(*net.UDPAddr).AddrPort()); err != nil {
		t.Fatal(err)
	}
	cli.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 512)
	n, err := cli.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseResponse(buf[:n], txid)
	if err != nil {
		t.Fatal(err)
	}
	if got != cli.LocalAddr().(*net.UDPAddr).AddrPort().String() {
		t.Fatalf("parsed %q, the client is at %v", got, cli.LocalAddr())
	}
}
