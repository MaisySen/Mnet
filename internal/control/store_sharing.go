package control

// What each workspace device shares, kept as Multies last said it.

import (
	"slices"

	"fintex.au/mnet/internal/multies"
	"fintex.au/mnet/internal/netmap"
)

// alwaysCopy is a device's Always allow list as it reported it.
type alwaysCopy struct {
	entries []multies.Always
	paused  bool
}

func sameSharing(a, b *netmap.Sharing) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Rev == b.Rev && a.AlwaysAllowed == b.AlwaysAllowed && a.AlwaysStop == b.AlwaysStop && slices.Equal(a.Grants, b.Grants)
}

// ApplySharing takes, by enrollment ID, what Multies says devices share. One
// with a lower revision than the one held is ignored. The rest count at once,
// in memory, and wake the networks they change: like a denial, a permission
// that was taken away must not wait for a save, which can take seconds or
// fail. Multies is the source, so nothing is lost with an unsaved one; the
// caller calls SaveSharing next. It returns how many devices were found.
func (s *Store) ApplySharing(in map[string]*multies.Sharing) int {
	if len(in) == 0 {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	found := 0
	changed := map[string]bool{}
	for _, n := range s.data.Nodes {
		next := in[n.EnrollmentID]
		if n.EnrollmentID == "" || next == nil || s.goneLocked(n) {
			continue
		}
		found++
		if n.Sharing != nil && next.Rev < n.Sharing.Rev {
			continue
		}
		if !sameSharing(n.Sharing, &next.Sharing) || n.DeviceName != next.DeviceName {
			n.Sharing, n.DeviceName = next.Sharing.Clone(), next.DeviceName
			s.sharingSeq++
			changed[n.NetworkID] = true
		}
		copied := alwaysCopy{entries: next.Always, paused: next.Paused}
		if old := s.always[n.ID]; old.paused != copied.paused || !slices.Equal(old.entries, copied.entries) {
			if s.always == nil {
				s.always = map[string]alwaysCopy{}
			}
			s.always[n.ID] = copied
			changed[n.NetworkID] = true
		}
	}
	for id := range changed {
		s.bumpLocked(id)
	}
	return found
}

// SaveSharing stores changes ApplySharing made, when there are any.
func (s *Store) SaveSharing() error {
	s.mu.Lock()
	unsaved := s.sharingSeq != s.sharingSaved
	s.mu.Unlock()
	if !unsaved {
		return nil
	}
	end, err := s.beginWrite()
	if err != nil {
		return err
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	seq := s.sharingSeq
	if seq == s.sharingSaved {
		return nil
	}
	if err := s.commitLocked(func() {}); err != nil {
		return err
	}
	s.sharingSaved = seq
	return nil
}

// forgetSharingLocked drops what is kept beside the record of a device that
// is gone or enrolled anew.
func (s *Store) forgetSharingLocked(nodeID string) {
	delete(s.caps, nodeID)
	delete(s.always, nodeID)
}

// maxFormer bounds the keys of removed devices that are remembered.
const maxFormer = 4096

// rememberKeyLocked is called before a removal is saved, not after: the save
// lets go of the lock, and the host whose session the removal ended reports
// that session right then. forget undoes it when the save fails.
func (s *Store) rememberKeyLocked(n *netmap.Node) (forget func()) {
	if n.EnrollmentID == "" {
		return func() {}
	}
	if s.former == nil || len(s.former) >= maxFormer {
		s.former = map[string]string{}
	}
	key := n.NetworkID + "\x00" + n.PubKey
	before, had := s.former[key]
	s.former[key] = n.EnrollmentID
	return func() {
		if had {
			s.former[key] = before
		} else {
			delete(s.former, key)
		}
	}
}

// enrollmentOfKey is the enrollment of the device with this public key in
// the same workspace network as nodeID, also of one removed lately, or "". It
// only names a viewer in a report; nothing is allowed by it.
func (s *Store) enrollmentOfKey(nodeID, pubKey string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	self := s.data.Nodes[nodeID]
	if self == nil || pubKey == "" {
		return ""
	}
	for _, n := range s.data.Nodes {
		if n.NetworkID == self.NetworkID && n.ID != self.ID && n.PubKey == pubKey {
			return n.EnrollmentID
		}
	}
	return s.former[self.NetworkID+"\x00"+pubKey]
}

// ownKeys gives the public keys of the owner's own devices in the
// network of nodeID, by enrollment.
func (s *Store) ownKeys(nodeID string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	self := s.data.Nodes[nodeID]
	if self == nil || self.OwnerID == "" {
		return out
	}
	for _, n := range s.data.Nodes {
		if n.NetworkID == self.NetworkID && n.OwnerID == self.OwnerID && n.EnrollmentID != "" && s.usableLocked(n) {
			out[n.EnrollmentID] = n.PubKey
		}
	}
	return out
}
