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
)

// maxLocalEndpoints is how many local addresses one report offers. The
// control plane keeps 16 endpoints for a device, the first 16 in sorted
// order, so a longer list could push out the public address STUN found.
const maxLocalEndpoints = 8

// meshPrefix is the mesh's own address range. A peer never sends to an
// endpoint inside it (endpointRouteFilter), and an address there is this
// device's own mesh address, another mesh VPN's or a carrier's shared NAT.
var meshPrefix = netip.MustParsePrefix("100.64.0.0/10")

// SetLocalAddresses gives the daemon this device's own addresses on the
// networks it is connected to, one literal address each. The phone app calls
// it before Start and again whenever they change. From the first call the
// list replaces the interface list, including when it is empty: a phone
// with no network has no local address to offer. Only IPv4 addresses a peer
// could use are kept (see offerable); anything else is dropped. It may be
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

// localEndpoints lists this device's local addresses as endpoints on port:
// the app's list when it gave one, else the interface list. The mesh
// address and anything else a peer cannot use is left out, duplicates once,
// at most maxLocalEndpoints in the order found.
func (d *Daemon) localEndpoints(port int, meshIP string) []string {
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
	var out []string
	seen := make(map[netip.Addr]bool)
	for _, raw := range addrs {
		a, ok := parseLocal(raw)
		if !ok || a == mesh.Unmap() || seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, netip.AddrPortFrom(a, uint16(port)).String())
		if len(out) == maxLocalEndpoints {
			break
		}
	}
	return out
}

// parseLocal reads one literal address and reports whether a peer could
// send to it: IPv4, because the bind listens on IPv4 only, and not
// loopback, link-local, multicast, broadcast, unspecified or in the mesh
// range. Names, ports and interface zones are not addresses.
func parseLocal(raw string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(raw)
	if err != nil || a.Zone() != "" {
		return netip.Addr{}, false
	}
	a = a.Unmap()
	if !a.Is4() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsUnspecified() ||
		a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) || meshPrefix.Contains(a) {
		return netip.Addr{}, false
	}
	return a, true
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
