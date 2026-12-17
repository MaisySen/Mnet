package control

// Who is paired with whom in a workspace network. pairOf is the one place
// that decides it: the map (and with it who learns whose key, address and
// endpoints) and the relay both ask it. Networks that are not a workspace's
// never come here.

import (
	"sort"
	"strings"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/netmap"
)

// party is one device as the pairing rule sees it.
type party struct {
	access.Device
	workspace string
	grants    []access.Grant
	// enforces: the device says it checks every incoming connection itself
	// (netmap.CapAccess1).
	enforces bool
	// active: approved, not expired and neither held back nor denied.
	active bool
}

// pairing is the answer for an ordered pair of devices.
type pairing struct {
	paired bool
	yours  access.Level // what the first may do with the second
	theirs access.Level // what the second may do with the first
}

// pairOf decides about a and b. They are paired when either may view the
// other. One exception: a device that may not be viewed by the other side
// and does not say it can refuse it is not paired, since nothing would stop
// the other side. That exception does not count between one person's own
// devices when only the platform's cap is in the way (see capOnly).
func pairOf(a, b party) pairing {
	if !a.active || !b.active || a.workspace == "" || a.workspace != b.workspace {
		return pairing{}
	}
	p := pairing{yours: access.Of(a.Device, b.Device, b.grants), theirs: access.Of(b.Device, a.Device, a.grants)}
	if p.yours < access.View && p.theirs < access.View {
		return p
	}
	if p.theirs < access.View && !a.enforces && !capOnly(a, b) || p.yours < access.View && !b.enforces && !capOnly(b, a) {
		return p
	}
	p.paired = true
	return p
}

// capOnly reports whether the host's owner lets this device of their own view
// the host, and only the host's platform, which has no screen to offer,
// lowers that. An app from before permissions then keeps reaching its owner's
// other devices, and nobody gains anything the owner did not give.
func capOnly(host, viewer party) bool {
	return host.OwnerID == viewer.OwnerID && access.Granted(viewer.Device, host.Device, host.grants) >= access.View
}

// pairSet holds the answers already worked out for one map version of a
// network, so that a relayed packet costs a lookup. Every change that can
// alter a pairing raises the version. Expiry, which comes by itself, and
// being held back are asked about for every packet instead.
type pairSet struct {
	version int64
	known   map[[2]string]pairing
}

// maxCachedPairs bounds one network's pairSet.
const maxCachedPairs = 1 << 16

// usableLocked reports whether n takes part at all right now.
func (s *Store) usableLocked(n *netmap.Node) bool {
	return n.Approved && !n.KeyExpired() && !s.heldLocked(n)
}

func (s *Store) partyLocked(n *netmap.Node) party {
	p := party{Device: access.Device{ID: n.EnrollmentID, OwnerID: n.OwnerID, Platform: n.Platform}, enforces: s.caps[n.ID] == netmap.CapAccess1, active: s.usableLocked(n)}
	if network := s.data.Networks[n.NetworkID]; network != nil {
		p.workspace = network.WorkspaceID
	}
	if n.Sharing != nil && !n.Sharing.Malformed {
		p.grants = n.Sharing.Grants
	}
	return p
}

// pairLocked is pairOf for two devices of one workspace network, from the
// cache when this map version has been asked before. Caller holds mu.
func (s *Store) pairLocked(a, b *netmap.Node) pairing {
	if a.NetworkID != b.NetworkID || !s.usableLocked(a) || !s.usableLocked(b) {
		return pairing{}
	}
	set := s.pairs[a.NetworkID]
	if version := s.changedAt[a.NetworkID]; set == nil || set.version != version || len(set.known) >= maxCachedPairs {
		set = &pairSet{version: version, known: map[[2]string]pairing{}}
		if s.pairs == nil {
			s.pairs = map[string]*pairSet{}
		}
		s.pairs[a.NetworkID] = set
	}
	key := [2]string{a.ID, b.ID}
	p, ok := set.known[key]
	if !ok {
		p = pairOf(s.partyLocked(a), s.partyLocked(b))
		set.known[key] = p
	}
	return p
}

// workspacePeersLocked adds to peers the devices self is paired with and
// returns, apart, the ones it may only know about. Caller holds mu.
func (s *Store) workspacePeersLocked(self *netmap.Node, peers []netmap.Node, now time.Time) ([]netmap.Node, []netmap.SeenDevice) {
	me := s.partyLocked(self)
	var seen []netmap.SeenDevice
	for _, n := range s.data.Nodes {
		if n.NetworkID != self.NetworkID || n.ID == self.ID {
			continue
		}
		p := pairOf(me, s.partyLocked(n))
		if p.paired {
			c := s.sharedNodeLocked(n)
			c.DeviceID = n.EnrollmentID
			c.YourAccess, c.TheirAccess = p.yours.String(), p.theirs.String()
			c.AlwaysForMe = s.alwaysForLocked(me.Device, n, p.yours, now).String()
			peers = append(peers, c)
		} else if p.yours >= access.See {
			name := n.DeviceName
			if name == "" {
				name = n.Name
			}
			seen = append(seen, netmap.SeenDevice{ID: n.EnrollmentID, Name: name, OwnerID: n.OwnerID, OwnerName: n.OwnerName,
				Platform: n.Platform, LastSeen: n.LastSeen, YourAccess: p.yours.String(), NodeID: n.ID})
		}
	}
	sort.Slice(seen, func(i, j int) bool { return seen[i].ID < seen[j].ID })
	return peers, seen
}

// alwaysForLocked is what viewer may do with host without anyone being
// asked, from the copy the host reported. It only tells the viewer's app
// what to expect: the host decides by its own list.
func (s *Store) alwaysForLocked(viewer access.Device, host *netmap.Node, yours access.Level, now time.Time) access.Level {
	list := s.always[host.ID]
	if list.paused || host.Sharing == nil || !host.Sharing.AlwaysAllowed {
		return access.None
	}
	best := access.None
	for _, e := range list.entries {
		same := viewer.OwnerID == host.OwnerID
		covers := e.Kind == access.KindDevice && same && e.ID == viewer.ID || e.Kind == access.KindPerson && !same && e.ID == viewer.OwnerID
		if covers && (e.Until == 0 || now.UnixMilli() < e.Until) && e.Level > best {
			best = e.Level
		}
	}
	if best = min(best, yours); best < access.View {
		return access.None
	}
	return best
}

// cleanCaps keeps the one capability this server knows.
func cleanCaps(header string) string {
	for _, word := range strings.FieldsFunc(header, func(r rune) bool { return r == ',' || r == ' ' }) {
		if word == netmap.CapAccess1 {
			return netmap.CapAccess1
		}
	}
	return ""
}

// SetCaps records what a workspace device says it can do with. A change
// alters who it is paired with, so it wakes the network; admit is asked
// before a change is taken. Devices of other networks are left alone.
func (s *Store) SetCaps(nodeID, header string, admit func() bool) {
	caps := cleanCaps(header)
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.data.Nodes[nodeID]
	if n == nil || n.EnrollmentID == "" || s.caps[nodeID] == caps {
		return
	}
	if network := s.data.Networks[n.NetworkID]; network == nil || network.WorkspaceID == "" {
		return
	}
	if admit != nil && !admit() {
		return
	}
	if s.caps == nil {
		s.caps = map[string]string{}
	}
	if caps == "" {
		delete(s.caps, nodeID)
	} else {
		s.caps[nodeID] = caps
	}
	s.volatileSeq++
	s.bumpLocked(n.NetworkID)
}

// takeCapsLocked moves the caps of a registry just read into memory.
func (s *Store) takeCapsLocked() {
	s.caps = map[string]string{}
	for id, n := range s.data.Nodes {
		if caps := cleanCaps(n.Caps); caps != "" && n.EnrollmentID != "" {
			s.caps[id] = caps
		}
		n.Caps = ""
	}
}
