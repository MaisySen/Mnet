package daemon

// What the devices of a workspace may do with this one, and this one with
// them. The control server says it in the map; this device works out its own
// side again from what it shares and takes the lower of the two, so a grant
// its owner lowered here counts before anyone else has heard of it.

import (
	"net"
	"net/netip"
	"slices"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/meshfilter"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/sharing"
)

// OpenSharing returns the sharing kept in a state directory. The engine and
// the app's own screens get the same one in one process.
func OpenSharing(stateDir string) *sharing.Host {
	return sharing.Open(stateDir, func() (sharing.Credential, bool) {
		st, err := LoadState(stateDir)
		if err != nil || st.NodeID == "" || st.NodeToken == "" || st.Enrollment != EnrollmentMulties {
			return sharing.Credential{}, false
		}
		return sharing.Credential{Server: st.Server, NodeID: st.NodeID, Token: st.NodeToken}, true
	})
}

// Sharing is this device's sharing: its Always allow list and reports.
func (d *Daemon) Sharing() *sharing.Host { return d.sharing }

// workspaceLocked reports whether this device is in a workspace network. Once
// a map said so it stays so until the device leaves: an empty or withdrawn
// map must not open the device. Caller holds mu.
func (d *Daemon) workspaceLocked(m *netmap.Map) bool {
	if m != nil && (m.Network.WorkspaceID != "" || m.Network.WorkspaceName != "" || m.WorkspaceName != "" || m.Access > 0) {
		d.workspace = true
	}
	return d.workspace || d.state != nil && d.state.Enrollment == EnrollmentMulties
}

func selfDevice(m *netmap.Map) access.Device {
	return access.Device{ID: m.Self.DeviceID, OwnerID: m.Self.OwnerID, Platform: m.Self.Platform}
}

// accessIn is what this device may do with p and p with this device, for a
// workspace map. With a server from before permissions the owner's own
// devices may do everything, when asked, and others nothing.
func (d *Daemon) accessIn(m *netmap.Map, p *netmap.Node) (yours, theirs access.Level) {
	if m.Access < 1 {
		if p.OwnerID != "" && p.OwnerID == m.Self.OwnerID {
			return access.Control, access.Control
		}
		return access.None, access.None
	}
	yours, theirs = access.Parse(p.YourAccess), access.Parse(p.TheirAccess)
	return yours, min(theirs, d.sharing.Level(access.Device{ID: p.DeviceID, OwnerID: p.OwnerID}, selfDevice(m), m.Self.Sharing))
}

// observe hands a map just received to the Always allow list.
func (d *Daemon) observe(m *netmap.Map) {
	d.mu.Lock()
	workspace := d.workspaceLocked(m)
	server, node := d.state.Server, d.state.NodeID
	d.mu.Unlock()
	if !workspace || d.sharing == nil {
		return
	}
	o := sharing.Observation{Server: server, NodeID: node, Self: selfDevice(m), Marked: m.Access >= 1, Sharing: m.Self.Sharing}
	for _, p := range m.Peers {
		o.Peers = append(o.Peers, sharing.Peer{Device: access.Device{ID: p.DeviceID, OwnerID: p.OwnerID}, Key: p.PubKey, OwnerName: p.OwnerName, DeviceName: p.DeviceName})
	}
	d.sharing.Observe(o)
}

// guard makes the inbound filter follow m. In a network that is not a
// workspace's it leaves the filter off. It may be called with applyMu held.
func (d *Daemon) guard(m *netmap.Map) {
	d.guardMu.Lock()
	defer d.guardMu.Unlock()
	f := d.filter.Load()
	if f == nil {
		return
	}
	d.mu.Lock()
	workspace := d.workspaceLocked(m)
	advertised := append([]string(nil), d.state.AdvertiseRoutes...)
	d.mu.Unlock()
	if !workspace {
		return
	}
	r := meshfilter.Rules{SessionPort: netmap.SessionPort}
	if m != nil {
		// Both have to agree: this device offers it and the owner approved it.
		for _, raw := range m.Self.ApprovedRoutes {
			if p, err := netip.ParsePrefix(raw); err == nil && slices.Contains(advertised, raw) {
				r.Routes = append(r.Routes, p.Masked())
			}
		}
		if len(r.Routes) > 0 {
			if own, err := d.ownAddresses(); err == nil {
				r.Own = own
			} else {
				r.Routes = nil // which addresses to keep closed is not known
			}
		}
		if a, err := netip.ParseAddr(m.Self.IPv4); err == nil {
			d.guardSelf = a // a withdrawn map names none
		}
		for i := range m.Peers {
			p := &m.Peers[i]
			a, err := netip.ParseAddr(p.IPv4)
			if err != nil {
				continue
			}
			_, theirs := d.accessIn(m, p)
			peer := meshfilter.Peer{Addr: a, Key: p.PubKey, Views: theirs >= access.View}
			for _, raw := range p.Routes {
				if behind, err := netip.ParsePrefix(raw); err == nil {
					peer.Behind = append(peer.Behind, behind.Masked())
				}
			}
			r.Peers = append(r.Peers, peer)
		}
	}
	r.Self = d.guardSelf
	f.Enforce(r)
}

// ownAddresses are this device's addresses on every interface, with the
// broadcast address of each network it is on. Whatever is sent to one of them
// is for this device, not for the network behind it.
func (d *Daemon) ownAddresses() ([]netip.Addr, error) {
	list := net.InterfaceAddrs
	if d.ownPrefixes != nil {
		list = d.ownPrefixes
	}
	addrs, err := list()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range addrs {
		p, err := netip.ParsePrefix(a.String())
		if err != nil {
			continue
		}
		ip := p.Addr().Unmap().WithZone("")
		out = append(out, ip, p.Masked().Addr().Unmap())
		if ip.Is4() {
			b := ip.As4()
			for i := range b {
				bits := min(max(p.Bits()-8*i, 0), 8)
				b[i] |= byte(0xff >> bits)
			}
			out = append(out, netip.AddrFrom4(b))
		}
	}
	return out, nil
}

// reguard is guard for the map in use, after what this device shares changed.
func (d *Daemon) reguard() { d.guard(d.currentMap()) }

// withAccess is m with each peer's access as it counts here, for showing. A
// map of any other network is returned as it is.
func (d *Daemon) withAccess(m *netmap.Map) (shown *netmap.Map, workspace bool) {
	if m == nil {
		return nil, false
	}
	d.mu.Lock()
	workspace = d.workspaceLocked(m)
	d.mu.Unlock()
	if !workspace {
		return m, false
	}
	out := *m
	out.Peers = append([]netmap.Node(nil), m.Peers...)
	for i := range out.Peers {
		p := &out.Peers[i]
		yours, theirs := d.accessIn(m, p)
		always := min(access.Parse(p.AlwaysForMe), yours)
		if m.Access < 1 || always < access.View {
			always = access.None
		}
		p.YourAccess, p.TheirAccess, p.AlwaysForMe = yours.String(), theirs.String(), always.String()
	}
	return &out, true
}
