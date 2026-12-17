package daemon

// What the devices of a workspace may do with this one, and this one with
// them. The control server says it in the map; this device works out its own
// side again from what it shares and takes the lower of the two, so a grant
// its owner lowered here counts before anyone else has heard of it.

import (
	"net/netip"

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
	if s := m.Self.Sharing; s == nil || s.Malformed {
		theirs = access.None
	} else if theirs > access.None {
		theirs = min(theirs, access.Of(access.Device{ID: p.DeviceID, OwnerID: p.OwnerID}, selfDevice(m), d.sharing.Limit(s.Grants)))
	}
	return yours, theirs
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
	routes := d.state.AdvertiseRoutes
	d.mu.Unlock()
	if !workspace {
		return
	}
	r := meshfilter.Rules{SessionPort: netmap.SessionPort}
	for _, raw := range routes {
		if p, err := netip.ParsePrefix(raw); err == nil {
			r.Routes = append(r.Routes, p)
		}
	}
	if m != nil {
		if a, err := netip.ParseAddr(m.Self.IPv4); err == nil {
			d.guardSelf = a // a withdrawn map names none
		}
		for i := range m.Peers {
			p := &m.Peers[i]
			a, err := netip.ParseAddr(p.IPv4)
			if err != nil {
				continue
			}
			r.Peers = append(r.Peers, meshfilter.Peer{Addr: a, Key: p.PubKey})
			if _, theirs := d.accessIn(m, p); theirs >= access.View {
				r.Viewers = append(r.Viewers, a)
			}
		}
	}
	r.Self = d.guardSelf
	f.Enforce(r)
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
