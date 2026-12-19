// Package portmap asks the router in front of this device to forward a UDP
// port to it, so peers can reach the device directly even when no hole
// punch gets through its NAT. It speaks the three ways home routers offer:
// PCP (RFC 6887), its predecessor NAT-PMP (RFC 6886), and UPnP's Internet
// Gateway Device. It is a small implementation of the parts Mnet uses, with
// no dependency beyond the standard library.
//
// Nothing here trusts the router: every answer is size-bounded and checked
// against the request, and UPnP's addresses must point back at the router
// that answered.
package portmap

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// Mapping is a port the router forwards to this device.
type Mapping struct {
	// External is the router's public address and the port it forwards.
	External netip.AddrPort
	// Internal is this device's port the router forwards to.
	Internal uint16
	// Method is "pcp", "nat-pmp" or "upnp".
	Method string
	// Lifetime is how long the router keeps the mapping without a renewal.
	Lifetime time.Duration
	// release deletes the mapping at the router, and renew makes the same
	// request again for another lifetime.
	release func(ctx context.Context) error
	renew   func(ctx context.Context, lifetime time.Duration) (*Mapping, error)
}

// Renew asks the router to keep the mapping for lifetime from now, with
// the request that made it: PCP refuses a mapping to any other.
func (m *Mapping) Renew(ctx context.Context, lifetime time.Duration) (*Mapping, error) {
	if m == nil || m.renew == nil {
		return nil, errors.New("nothing to renew")
	}
	return m.renew(ctx, lifetime)
}

// Release asks the router to delete the mapping.
func (m *Mapping) Release(ctx context.Context) error {
	if m == nil || m.release == nil {
		return nil
	}
	return m.release(ctx)
}

// Client asks routers for mappings. The zero value asks the system's
// default gateways (Gateways) on the standard ports.
type Client struct {
	// Gateways lists the routers to ask with PCP and NAT-PMP; nil asks
	// DefaultGateways. UPnP finds its router by discovery instead.
	Gateways func() []netip.Addr
	// PMPPort is the PCP and NAT-PMP port on a gateway; 0 is 5351.
	PMPPort uint16
	// SSDP is where UPnP discovery is sent; the zero value is the
	// multicast group 239.255.255.250:1900. An invalid value with a zero
	// port, such as netip.AddrPortFrom(netip.Addr{}, 0), is the default;
	// set NoUPnP to leave UPnP out.
	SSDP   netip.AddrPort
	NoUPnP bool
	// HTTP fetches UPnP descriptions and sends its requests; nil uses a
	// client with short timeouts that follows no redirect.
	HTTP *http.Client
}

const (
	pmpPort = 5351
	// pmpTries and pmpFirstWait: PCP and NAT-PMP resend a request after
	// 250 ms and then twice as long each time (RFC 6886 3.1). Two tries
	// keep a network with no such router from holding discovery.
	pmpTries     = 2
	pmpFirstWait = 250 * time.Millisecond
	// upnpWait is how long UPnP discovery listens for routers.
	upnpWait = 1500 * time.Millisecond
	// maxBody bounds anything read from a router over HTTP.
	maxBody = 64 << 10
)

var ssdpGroup = netip.MustParseAddrPort("239.255.255.250:1900")

// ErrNoRouter means no router answered any of the three protocols.
var ErrNoRouter = errors.New("no router offered a port mapping")

// Map asks for UDP port internal to be forwarded for lifetime, by PCP, then
// NAT-PMP, then UPnP, and returns the first mapping a router made. The
// external port asked for is internal itself, so a renewal keeps it.
func (c *Client) Map(ctx context.Context, internal uint16, lifetime time.Duration) (*Mapping, error) {
	gateways := c.Gateways
	if gateways == nil {
		gateways = DefaultGateways
	}
	var errs []error
	for _, gw := range gateways() {
		if !gw.Is4() {
			continue
		}
		m, err := c.mapPMP(ctx, gw, internal, lifetime)
		if err == nil {
			return m, nil
		}
		errs = append(errs, err)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if !c.NoUPnP {
		m, err := c.mapUPnP(ctx, internal, lifetime)
		if err == nil {
			return m, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(append([]error{ErrNoRouter}, errs...)...)
}

func (c *Client) pmpAddr(gw netip.Addr) netip.AddrPort {
	port := c.PMPPort
	if port == 0 {
		port = pmpPort
	}
	return netip.AddrPortFrom(gw, port)
}

func (c *Client) ssdpAddr() netip.AddrPort {
	if c.SSDP.IsValid() {
		return c.SSDP
	}
	return ssdpGroup
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// exchange sends req to the gateway and returns the first answer accept
// takes, resending as the protocols ask.
func exchange(ctx context.Context, to netip.AddrPort, req []byte, accept func([]byte) bool) ([]byte, netip.Addr, error) {
	conn, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(to))
	if err != nil {
		return nil, netip.Addr{}, err
	}
	defer conn.Close()
	local := conn.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
	stop := context.AfterFunc(ctx, func() { conn.SetReadDeadline(time.Now()) })
	defer stop()
	buf := make([]byte, 1100) // PCP's largest message
	wait := pmpFirstWait
	for try := 0; try < pmpTries; try++ {
		if _, err := conn.Write(req); err != nil {
			return nil, local, err
		}
		deadline := time.Now().Add(wait)
		for {
			if ctx.Err() != nil {
				return nil, local, ctx.Err()
			}
			conn.SetReadDeadline(deadline)
			n, err := conn.Read(buf)
			if err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					break
				}
				return nil, local, err // refused: nothing listens there
			}
			if accept(buf[:n]) {
				return append([]byte(nil), buf[:n]...), local, nil
			}
		}
		wait *= 2
	}
	return nil, local, errors.New("no answer from " + to.String())
}

// localAddrTo is the address this device sends from toward to.
func localAddrTo(to netip.AddrPort) (netip.Addr, error) {
	conn, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(to))
	if err != nil {
		return netip.Addr{}, err
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap(), nil
}

// PublicIPv4 reports whether a is an address peers on the internet can
// send to, as a router's external address must be for its mapping to help:
// not private, shared (carrier NAT), loopback, link-local or unspecified.
func PublicIPv4(a netip.Addr) bool {
	a = a.Unmap()
	if !a.Is4() || !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	return !netip.MustParsePrefix("100.64.0.0/10").Contains(a)
}
