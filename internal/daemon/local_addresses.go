package daemon

// The local addresses a device offers its peers: a computer or phone on the
// same Wi-Fi can reach it there directly, without the relay.
//
// A computer reads its interface list. Android refuses an app that list
// since Android 11 (Go's net.Interfaces and net.InterfaceAddrs read a
// netlink socket the app may not bind), so the phone app reads the addresses
// from Android's own network information and gives them here.

import (
	"net"
	"net/netip"
	"slices"
)

// maxLocalEndpoints is how many local IPv4 addresses one report offers, and
// maxLocalIPv6Endpoints how many IPv6 ones. The control plane keeps 16
// endpoints for a device, so a longer list could push out the public
// addresses STUN found (see maxReportedEndpoints).
const (
	maxLocalEndpoints     = 8
	maxLocalIPv6Endpoints = 4
)

// meshPrefix is the mesh's own address range. A peer never sends to an
// endpoint inside it (endpointRouteFilter), and an address there is this
// device's own mesh address, another mesh VPN's or a carrier's shared NAT.
var meshPrefix = netip.MustParsePrefix("100.64.0.0/10")

// SetLocalAddresses gives the daemon this device's own addresses on the
// networks it is connected to, one literal address each. The phone app calls
// it before Start and again whenever they change. From the first call the
// list replaces the interface list, including when it is empty: a phone
// with no network has no local address to offer. Only addresses a peer
// could use are kept (see parseLocal); anything else is dropped. It may be
// called from any goroutine.
func (d *Daemon) SetLocalAddresses(addrs []string) {
	kept := make([]string, 0, len(addrs))
	for _, raw := range addrs {
		if a, ok := parseLocal(raw); ok {
			kept = append(kept, a.String())
		}
	}
	d.localAddrs.Store(&kept)
}

// localAddresses is this device's local addresses: the app's list when it
// gave one, else the interface list, each a peer could use (parseLocal),
// once, in the order found, the mesh address left out.
func (d *Daemon) localAddresses(meshIP string) []netip.Addr {
	var addrs []string
	if given := d.localAddrs.Load(); given != nil {
		addrs = *given
	} else {
		read := d.interfaceAddrs
		if read == nil {
			read = systemInterfaceAddrs
		}
		found, err := read()
		if err != nil {
			return nil
		}
		addrs = found
	}
	mesh, _ := netip.ParseAddr(meshIP)
	var out []netip.Addr
	seen := make(map[netip.Addr]bool)
	for _, raw := range addrs {
		a, ok := parseLocal(raw)
		if !ok || a == mesh.Unmap() || seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	return out
}

// localEndpoints lists local addresses as endpoints on port: at most
// maxLocalEndpoints IPv4 ones and, when the bind has an IPv6 socket,
// maxLocalIPv6Endpoints IPv6 ones, in the order found.
func localEndpoints(addrs []netip.Addr, port int, ipv6 bool) []string {
	var out []string
	four, six := 0, 0
	for _, a := range addrs {
		switch {
		case a.Is4() && four < maxLocalEndpoints:
			four++
		case a.Is6() && ipv6 && six < maxLocalIPv6Endpoints:
			six++
		default:
			continue
		}
		out = append(out, netip.AddrPortFrom(a, uint16(port)).String())
	}
	return out
}

// localEndpoints is the package function for this device's own addresses.
func (d *Daemon) localEndpoints(port int, meshIP string) []string {
	return localEndpoints(d.localAddresses(meshIP), port, d.bind != nil && d.bind.HasIPv6())
}

// uniqueLocal is the IPv6 unique local range: addresses a network gives
// itself, reachable only from inside it.
var uniqueLocal = netip.MustParsePrefix("fc00::/7")

// parseLocal reads one literal address and reports whether a peer could
// send to it: not loopback, link-local (it needs an interface named, which
// a peer cannot know), multicast, broadcast, unspecified or in the mesh
// range. An IPv4 address written as IPv6 is IPv4. Names, ports and
// interface zones are not addresses.
func parseLocal(raw string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(raw)
	if err != nil || a.Zone() != "" {
		return netip.Addr{}, false
	}
	a = a.Unmap()
	if a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsUnspecified() {
		return netip.Addr{}, false
	}
	if a.Is4() && (a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) || meshPrefix.Contains(a)) {
		return netip.Addr{}, false
	}
	return a, a.IsGlobalUnicast()
}

// lanPrefixesOf is the /64 of each unique local address in addrs: the
// IPv6 networks of its own this device is on.
func lanPrefixesOf(addrs []netip.Addr) []netip.Prefix {
	var out []netip.Prefix
	for _, a := range addrs {
		if a.Is6() && uniqueLocal.Contains(a) {
			if p := netip.PrefixFrom(a, 64).Masked(); !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// lanPrefixes is what the last discovery round found (lanPrefixesOf).
func (d *Daemon) lanPrefixes() []netip.Prefix {
	if p := d.lan.Load(); p != nil {
		return *p
	}
	return nil
}

// usableEndpoints keeps the endpoints of a peer this device could send to:
// IPv4 ones, IPv6 ones only with an IPv6 socket, and of those a unique local
// address only inside one of lan, the device's own unique local networks.
// A link-local address is never usable. The order is kept.
func usableEndpoints(endpoints []string, ipv6 bool, lan []netip.Prefix) []string {
	var out []string
	for _, raw := range endpoints {
		ap, err := netip.ParseAddrPort(raw)
		if err != nil {
			continue
		}
		a := ap.Addr().Unmap()
		if a.Is6() {
			if !ipv6 || a.IsLinkLocalUnicast() || a.Zone() != "" {
				continue
			}
			if uniqueLocal.Contains(a) && !slices.ContainsFunc(lan, func(p netip.Prefix) bool { return p.Contains(a) }) {
				continue
			}
		}
		out = append(out, raw)
	}
	return out
}

// systemInterfaceAddrs reads the addresses of the interfaces that are up,
// loopback left out. Some systems refuse the interface list and still give
// the addresses.
func systemInterfaceAddrs() ([]string, error) {
	var nets []net.Addr
	ifaces, err := net.Interfaces()
	if err != nil {
		all, addrErr := net.InterfaceAddrs()
		if addrErr != nil {
			return nil, err
		}
		nets = all
	} else {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			nets = append(nets, addrs...)
		}
	}
	out := make([]string, 0, len(nets))
	for _, a := range nets {
		if prefix, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, prefix.Addr().String())
		} else if addr, err := netip.ParseAddr(a.String()); err == nil {
			out = append(out, addr.String())
		}
	}
	return out, nil
}
