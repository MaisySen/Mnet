package portmap

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"time"
)

// PCP (RFC 6887) and NAT-PMP (RFC 6886) share a port on the gateway. A
// gateway that knows only NAT-PMP answers a PCP request with NAT-PMP's
// "unsupported version", and the request is made again in NAT-PMP.

const (
	pcpVersion     = 2
	pcpOpMap       = 1
	pcpResponse    = 0x80
	pcpMapSize     = 60
	pmpVersion     = 0
	pmpOpAddress   = 0
	pmpOpMapUDP    = 1
	pmpUnsupported = 1 // result code: unsupported version
	udpProtocol    = 17
)

// errUseNATPMP: the gateway speaks NAT-PMP, not PCP.
var errUseNATPMP = errors.New("gateway speaks NAT-PMP only")

func (c *Client) mapPMP(ctx context.Context, gw netip.Addr, internal uint16, lifetime time.Duration) (*Mapping, error) {
	var nonce [12]byte
	rand.Read(nonce[:])
	m, err := c.mapPCP(ctx, gw, internal, lifetime, nonce)
	if errors.Is(err, errUseNATPMP) {
		return c.mapNATPMP(ctx, gw, internal, lifetime)
	}
	return m, err
}

// pcpMapRequest is a MAP request for UDP (RFC 6887 11.1): the header with
// the client's own address, then the nonce, the protocol, the internal port
// and the external port and address suggested.
func pcpMapRequest(client netip.Addr, nonce [12]byte, internal, external uint16, lifetime time.Duration, suggest netip.Addr) []byte {
	b := make([]byte, pcpMapSize)
	b[0], b[1] = pcpVersion, pcpOpMap
	binary.BigEndian.PutUint32(b[4:], uint32(lifetime/time.Second))
	a := client.As16() // an IPv4 address in its IPv4-mapped form
	copy(b[8:24], a[:])
	copy(b[24:36], nonce[:])
	b[36] = udpProtocol
	binary.BigEndian.PutUint16(b[40:], internal)
	binary.BigEndian.PutUint16(b[42:], external)
	s := netip.AddrFrom4([4]byte{}).As16() // ::ffff:0.0.0.0, "any IPv4"
	if suggest.Is4() {
		s = suggest.As16()
	}
	copy(b[44:60], s[:])
	return b
}

// pcpResult is a parsed MAP response.
type pcpResult struct {
	code     byte
	lifetime time.Duration
	external netip.AddrPort
}

// parsePCPMap reads a MAP response to the request with nonce for internal.
// ok is false for anything that is not that answer.
func parsePCPMap(b []byte, nonce [12]byte, internal uint16) (r pcpResult, natpmp, ok bool) {
	if len(b) >= 4 && b[0] == pmpVersion && b[1] == pcpResponse|pcpOpMap && binary.BigEndian.Uint16(b[2:]) == pmpUnsupported {
		return r, true, true
	}
	if len(b) < pcpMapSize || b[0] != pcpVersion || b[1] != pcpResponse|pcpOpMap {
		return r, false, false
	}
	if [12]byte(b[24:36]) != nonce || b[36] != udpProtocol || binary.BigEndian.Uint16(b[40:]) != internal {
		return r, false, false
	}
	r.code = b[3]
	r.lifetime = time.Duration(binary.BigEndian.Uint32(b[4:])) * time.Second
	addr := netip.AddrFrom16([16]byte(b[44:60])).Unmap()
	r.external = netip.AddrPortFrom(addr, binary.BigEndian.Uint16(b[42:]))
	return r, false, true
}

func (c *Client) mapPCP(ctx context.Context, gw netip.Addr, internal uint16, lifetime time.Duration, nonce [12]byte) (*Mapping, error) {
	to := c.pmpAddr(gw)
	// The client address must be the one the request leaves from: the
	// gateway refuses any other (ADDRESS_MISMATCH).
	local, err := localAddrTo(to)
	if err != nil {
		return nil, err
	}
	var result pcpResult
	var natpmp bool
	_, _, err = exchange(ctx, to, pcpMapRequest(local, nonce, internal, internal, lifetime, netip.Addr{}), func(b []byte) bool {
		r, pmp, ok := parsePCPMap(b, nonce, internal)
		result, natpmp = r, pmp
		return ok
	})
	if err != nil {
		return nil, err
	}
	if natpmp {
		return nil, errUseNATPMP
	}
	if result.code != 0 {
		return nil, fmt.Errorf("PCP: the gateway refused the mapping (result %d)", result.code)
	}
	if !result.external.IsValid() || result.external.Port() == 0 || result.lifetime == 0 {
		return nil, errors.New("PCP: the gateway gave no usable mapping")
	}
	external := result.external
	return &Mapping{
		External: external, Internal: internal, Method: "pcp", Lifetime: result.lifetime,
		renew: func(ctx context.Context, lifetime time.Duration) (*Mapping, error) {
			return c.mapPCP(ctx, gw, internal, lifetime, nonce)
		},
		release: func(ctx context.Context) error {
			_, _, err := exchange(ctx, to, pcpMapRequest(local, nonce, internal, external.Port(), 0, external.Addr()), func(b []byte) bool {
				_, _, ok := parsePCPMap(b, nonce, internal)
				return ok
			})
			return err
		},
	}, nil
}

// natPMPMapRequest is a UDP mapping request (RFC 6886 3.3).
func natPMPMapRequest(internal, external uint16, lifetime time.Duration) []byte {
	b := make([]byte, 12)
	b[0], b[1] = pmpVersion, pmpOpMapUDP
	binary.BigEndian.PutUint16(b[4:], internal)
	binary.BigEndian.PutUint16(b[6:], external)
	binary.BigEndian.PutUint32(b[8:], uint32(lifetime/time.Second))
	return b
}

// parseNATPMPMap reads the answer to a mapping request for internal.
func parseNATPMPMap(b []byte, internal uint16) (code uint16, external uint16, lifetime time.Duration, ok bool) {
	if len(b) < 16 || b[0] != pmpVersion || b[1] != pcpResponse|pmpOpMapUDP || binary.BigEndian.Uint16(b[8:]) != internal {
		return 0, 0, 0, false
	}
	return binary.BigEndian.Uint16(b[2:]), binary.BigEndian.Uint16(b[10:]), time.Duration(binary.BigEndian.Uint32(b[12:])) * time.Second, true
}

// parseNATPMPAddress reads the answer to an external address request.
func parseNATPMPAddress(b []byte) (code uint16, addr netip.Addr, ok bool) {
	if len(b) < 12 || b[0] != pmpVersion || b[1] != pcpResponse|pmpOpAddress {
		return 0, netip.Addr{}, false
	}
	return binary.BigEndian.Uint16(b[2:]), netip.AddrFrom4([4]byte(b[8:12])), true
}

func (c *Client) mapNATPMP(ctx context.Context, gw netip.Addr, internal uint16, lifetime time.Duration) (*Mapping, error) {
	to := c.pmpAddr(gw)
	var code uint16
	var external netip.Addr
	if _, _, err := exchange(ctx, to, []byte{pmpVersion, pmpOpAddress}, func(b []byte) bool {
		var ok bool
		code, external, ok = parseNATPMPAddress(b)
		return ok
	}); err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("NAT-PMP: the gateway gave no external address (result %d)", code)
	}
	var port uint16
	var granted time.Duration
	if _, _, err := exchange(ctx, to, natPMPMapRequest(internal, internal, lifetime), func(b []byte) bool {
		var ok bool
		code, port, granted, ok = parseNATPMPMap(b, internal)
		return ok
	}); err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("NAT-PMP: the gateway refused the mapping (result %d)", code)
	}
	if port == 0 || granted == 0 {
		return nil, errors.New("NAT-PMP: the gateway gave no usable mapping")
	}
	return &Mapping{
		External: netip.AddrPortFrom(external, port), Internal: internal, Method: "nat-pmp", Lifetime: granted,
		renew: func(ctx context.Context, lifetime time.Duration) (*Mapping, error) {
			return c.mapNATPMP(ctx, gw, internal, lifetime)
		},
		release: func(ctx context.Context) error {
			// A lifetime and external port of 0 delete the mapping (3.4).
			_, _, err := exchange(ctx, to, natPMPMapRequest(internal, 0, 0), func(b []byte) bool {
				_, _, _, ok := parseNATPMPMap(b, internal)
				return ok
			})
			return err
		},
	}, nil
}
