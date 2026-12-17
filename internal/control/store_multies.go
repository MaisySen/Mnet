package control

// Store support for devices enrolled through Multies: one network per
// Multies workspace, found by its workspace ID, and devices registered the
// way every device is (address, credential, map version) but approved by
// Multies and removable by enrollment.

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"fintex.au/mnet/internal/netmap"
)

var (
	// ErrMultiesHold refuses a Multies-enrolled device while Multies has
	// not confirmed its access for too long.
	ErrMultiesHold = errors.New("Multies has not confirmed this device recently")
	// ErrWorkspaceNetwork refuses an enrollment key for a workspace network.
	ErrWorkspaceNetwork = errors.New("devices join a Multies workspace network through Multies, not with a key or invite")
	// ErrNetworkNotEmpty refuses to remove a network that still has devices.
	ErrNetworkNotEmpty = errors.New("this network still has devices; remove them first")
)

// MultiesEnrollment is one device Multies approved, ready to register.
// Everything except Name and PubKey comes from Multies' answer.
type MultiesEnrollment struct {
	WorkspaceID   string
	WorkspaceName string
	EnrollmentID  string
	OwnerID       string
	OwnerName     string
	DeviceName    string
	Platform      string
	Name          string // requested node name; cleaned, made unique
	PubKey        string // WireGuard public key, standard base64
}

// MultiesEnrolled is the registered device.
type MultiesEnrolled struct {
	Response   netmap.JoinResponse
	Network    netmap.Network
	Node       netmap.Node
	Reenrolled bool // the key was already a device in this workspace
}

// RemovedNode describes a device a Multies removal took out.
type RemovedNode struct {
	ID           string
	Name         string
	NetworkID    string
	EnrollmentID string
}

// workspaceNetworkBase is "ws-" and the workspace ID in lower case with
// every character outside [a-z0-9-] turned into "-", cut to the 32
// characters a network name may have, without a trailing "-".
func workspaceNetworkBase(workspaceID string) string {
	b := []byte("ws-")
	for _, c := range []byte(strings.ToLower(workspaceID)) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' {
			b = append(b, c)
		} else {
			b = append(b, '-')
		}
	}
	if len(b) > 32 {
		b = b[:32]
	}
	return strings.TrimRight(string(b), "-")
}

// workspaceNetworkNameLocked picks the name for a new workspace network. A
// name already taken (by another workspace whose ID shares the first
// characters, or by an operator's network) gets a numbered suffix; an
// existing network is never adopted by name.
func (s *Store) workspaceNetworkNameLocked(workspaceID string) string {
	taken := map[string]bool{}
	for _, n := range s.data.Networks {
		taken[n.Name] = true
	}
	base := workspaceNetworkBase(workspaceID)
	if !taken[base] && nameRE.MatchString(base) {
		return base
	}
	for i := 2; ; i++ {
		suffix := fmt.Sprintf("-%d", i)
		stem := base
		if len(stem)+len(suffix) > 32 {
			stem = stem[:32-len(suffix)]
		}
		candidate := strings.TrimRight(stem, "-") + suffix
		if !taken[candidate] && nameRE.MatchString(candidate) {
			return candidate
		}
	}
}

// nodeNameFor turns what the app asked for into a node name: the request's
// name when it is already valid, otherwise a cleaned form of it or of the
// device name, otherwise "device".
func nodeNameFor(requested, deviceName string) string {
	if name, err := cleanName(requested); err == nil {
		return name
	}
	for _, raw := range []string{requested, deviceName} {
		var b []byte
		dash := false
		for _, c := range []byte(strings.ToLower(raw)) {
			if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
				if dash && len(b) > 0 {
					b = append(b, '-')
				}
				b = append(b, c)
				dash = false
			} else {
				dash = true
			}
			if len(b) >= 32 {
				break
			}
		}
		if len(b) > 32 {
			b = b[:32]
		}
		if name, err := cleanName(strings.Trim(string(b), "-")); err == nil {
			return name
		}
	}
	return "device"
}

// EnrollMulties registers a device Multies approved. It finds the network
// of e.WorkspaceID or creates it, then adds the device approved, with the
// same address allocation, credential and map version change as any
// device. The key already being a device in that workspace means the same
// device enrolled again: it keeps its ID, name and address, takes the new
// owner and enrollment, gets a fresh key expiry and a new control
// credential, so a copy of the old credential stops working. All of it is
// one save; a failed save changes nothing.
func (s *Store) EnrollMulties(e MultiesEnrollment) (*MultiesEnrolled, error) {
	if !validPubKey(e.PubKey) {
		return nil, ErrBadPubKey
	}
	if e.WorkspaceID == "" || e.EnrollmentID == "" || e.OwnerID == "" {
		return nil, errors.New("Multies enrollment is missing its workspace, enrollment or owner")
	}
	name := nodeNameFor(e.Name, e.DeviceName)
	now := time.Now().UTC()
	end, werr := s.beginWrite()
	if werr != nil {
		return nil, werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()

	var network *netmap.Network
	for _, n := range s.data.Networks {
		if n.WorkspaceID == e.WorkspaceID {
			network = n
			break
		}
	}
	createdNetwork := network == nil
	var previousNetwork netmap.Network
	if createdNetwork {
		network = &netmap.Network{ID: newID("net"), Name: s.workspaceNetworkNameLocked(e.WorkspaceID), CreatedAt: now, WorkspaceID: e.WorkspaceID, WorkspaceName: e.WorkspaceName}
		s.data.Networks[network.ID] = network
	} else {
		previousNetwork = cloneNetwork(network)
		if e.WorkspaceName != "" {
			network.WorkspaceName = e.WorkspaceName
		}
	}
	restoreNetwork := func() {
		if createdNetwork {
			delete(s.data.Networks, network.ID)
		} else {
			*network = previousNetwork
		}
	}

	var node *netmap.Node
	for _, n := range s.data.Nodes {
		if n.NetworkID == network.ID && n.PubKey == e.PubKey {
			node = n
			break
		}
	}
	existed := node != nil
	var previousNode netmap.Node
	previousToken := ""
	pendingSince, wasPending := time.Time{}, false
	previousOffset, hadOffset := s.data.NextIP[network.ID]
	if existed {
		previousNode = cloneNode(node)
		previousToken = s.data.NodeTokens[node.ID]
		pendingSince, wasPending = s.data.PendingSince[node.ID]
		s.data.NodeTokens[node.ID] = newToken()
		expiry := now.Add(DefaultKeyExpiry)
		node.KeyExpiry = &expiry
	} else {
		var err error
		node, err = s.newNodeLocked(network.ID, name, e.PubKey)
		if err != nil {
			restoreNetwork()
			return nil, err
		}
	}
	delete(s.data.PendingSince, node.ID)
	node.Approved = true
	node.LastSeen = now
	// A new enrollment shares nothing until Multies says what. Its revision
	// starts again, so the old one's must not stay to outrank it.
	node.Sharing = nil
	s.forgetSharingLocked(node.ID)
	delete(s.pairs, network.ID)
	node.EnrollmentID = e.EnrollmentID
	node.OwnerID = e.OwnerID
	node.OwnerName = e.OwnerName
	node.DeviceName = e.DeviceName
	node.Platform = e.Platform
	if err := s.commitLocked(func() {
		if existed {
			*node = previousNode
			s.data.NodeTokens[node.ID] = previousToken
			if wasPending {
				s.data.PendingSince[node.ID] = pendingSince
			}
		} else {
			delete(s.data.Nodes, node.ID)
			delete(s.data.NodeTokens, node.ID)
		}
		if hadOffset {
			s.data.NextIP[network.ID] = previousOffset
		} else {
			delete(s.data.NextIP, network.ID)
		}
		restoreNetwork()
	}); err != nil {
		return nil, err
	}
	// Multies confirmed this device just now.
	delete(s.unconfirmed, node.ID)
	if existed && previousNode.EnrollmentID != "" && previousNode.EnrollmentID != node.EnrollmentID {
		// Enrolled again under a new enrollment: whatever was pending for
		// the old one (a departure, a denial) no longer concerns it.
		delete(s.departed, previousNode.EnrollmentID)
		delete(s.denied, previousNode.EnrollmentID)
	}
	s.relayIndex = nil
	s.bumpLocked(network.ID)
	return &MultiesEnrolled{
		Response:   netmap.JoinResponse{NodeID: node.ID, NodeToken: s.data.NodeTokens[node.ID], Approved: true},
		Network:    cloneNetwork(network),
		Node:       cloneNode(node),
		Reenrolled: existed,
	}, nil
}

// removeNodesLocked removes every node match selects in one save and wakes
// each affected network once. A failed save removes nothing.
func (s *Store) removeNodesLocked(match func(*netmap.Node) bool) ([]RemovedNode, error) {
	type kept struct {
		node      *netmap.Node
		token     string
		since     time.Time
		pending   bool
		routes    []string
		identity  ApprovalIdentity
		hadIdent  bool
		hadRoutes bool
		forget    func()
	}
	var gone []kept
	for id, n := range s.data.Nodes {
		if !match(n) {
			continue
		}
		k := kept{node: n, token: s.data.NodeTokens[id]}
		k.since, k.pending = s.data.PendingSince[id]
		k.routes, k.hadRoutes = s.data.ApprovedRoutes[id]
		k.identity, k.hadIdent = s.data.ApprovalIdentities[id]
		gone = append(gone, k)
	}
	if len(gone) == 0 {
		return nil, nil
	}
	for i, k := range gone {
		id := k.node.ID
		gone[i].forget = s.rememberKeyLocked(k.node)
		delete(s.data.Nodes, id)
		delete(s.data.NodeTokens, id)
		delete(s.data.PendingSince, id)
		delete(s.data.ApprovedRoutes, id)
		delete(s.data.ApprovalIdentities, id)
	}
	if err := s.commitLocked(func() {
		for _, k := range gone {
			id := k.node.ID
			k.forget()
			s.data.Nodes[id] = k.node
			s.data.NodeTokens[id] = k.token
			if k.pending {
				s.data.PendingSince[id] = k.since
			}
			if k.hadRoutes {
				s.data.ApprovedRoutes[id] = k.routes
			}
			if k.hadIdent {
				s.data.ApprovalIdentities[id] = k.identity
			}
		}
	}); err != nil {
		return nil, err
	}
	s.relayIndex = nil
	removed := make([]RemovedNode, 0, len(gone))
	for _, k := range gone {
		s.forgetSharingLocked(k.node.ID)
		// The removal is stored: the denial or departure has done its work.
		delete(s.denied, k.node.EnrollmentID)
		delete(s.departed, k.node.EnrollmentID)
	}
	woken := map[string]bool{}
	for _, k := range gone {
		removed = append(removed, RemovedNode{ID: k.node.ID, Name: k.node.Name, NetworkID: k.node.NetworkID, EnrollmentID: k.node.EnrollmentID})
		if !woken[k.node.NetworkID] {
			woken[k.node.NetworkID] = true
			s.bumpLocked(k.node.NetworkID)
		}
	}
	sort.Slice(removed, func(i, j int) bool { return removed[i].ID < removed[j].ID })
	return removed, nil
}

// RemoveMultiesEnrollments removes the devices whose current enrollment is
// one of ids. A device enrolled again since has a new enrollment and stays.
func (s *Store) RemoveMultiesEnrollments(ids []string) ([]RemovedNode, error) {
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			want[id] = true
		}
	}
	end, werr := s.beginWrite()
	if werr != nil {
		return nil, werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.removeNodesLocked(func(n *netmap.Node) bool { return n.EnrollmentID != "" && want[n.EnrollmentID] })
}

// RemoveExpiredMulties removes Multies-enrolled devices whose key expired,
// by age or because an operator expired it. Such a device cannot be made
// current again except by enrolling through Multies.
func (s *Store) RemoveExpiredMulties() ([]RemovedNode, error) {
	end, werr := s.beginWrite()
	if werr != nil {
		return nil, werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.removeNodesLocked(func(n *netmap.Node) bool { return n.EnrollmentID != "" && n.KeyExpired() })
}

// MultiesRenewWithin is how much key lifetime may be left before a
// successful check renews the key of a device it allowed: half of
// DefaultKeyExpiry. A check every minute therefore saves a renewal about
// once every 90 days per device, not once a minute.
const MultiesRenewWithin = DefaultKeyExpiry / 2

// RenewMultiesExpiry gives each of targets that Multies just allowed a fresh
// key expiry, so a device that joined through Multies is never removed only
// because its key aged out. A device is renewed only when it is still the
// same enrollment, its key has not expired and less than MultiesRenewWithin
// of it is left. An expired key is never renewed: an operator's Expire key
// is not undone by a check that was already under way. All renewals are one
// save; a failed save renews nothing. Returns how many were renewed.
func (s *Store) RenewMultiesExpiry(targets []MultiesTarget) (int, error) {
	now := time.Now().UTC()
	end, werr := s.beginWrite()
	if werr != nil {
		return 0, werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := map[string]*time.Time{}
	for _, t := range targets {
		n := s.data.Nodes[t.NodeID]
		if n == nil || n.EnrollmentID == "" || n.EnrollmentID != t.EnrollmentID || n.KeyExpiry == nil || n.KeyExpired() {
			continue
		}
		// Only a device in use is kept from running out: one that has not
		// asked for a map within the renewal window (for example one whose
		// app discarded its credential when it left) is not renewed, so it
		// runs out and is removed, and Multies is told it left.
		if n.LastSeen.IsZero() || now.Sub(n.LastSeen) >= MultiesRenewWithin {
			continue
		}
		if _, done := previous[n.ID]; done || n.KeyExpiry.Sub(now) >= MultiesRenewWithin {
			continue
		}
		previous[n.ID] = n.KeyExpiry
		expiry := now.Add(DefaultKeyExpiry)
		n.KeyExpiry = &expiry
	}
	if len(previous) == 0 {
		return 0, nil
	}
	if err := s.commitLocked(func() {
		for id, expiry := range previous {
			s.data.Nodes[id].KeyExpiry = expiry
		}
	}); err != nil {
		return 0, err
	}
	// The expiry is in each device's own map entry and its peers'.
	woken := map[string]bool{}
	for id := range previous {
		if network := s.data.Nodes[id].NetworkID; !woken[network] {
			woken[network] = true
			s.bumpLocked(network)
		}
	}
	return len(previous), nil
}

// MultiesTarget is one Multies-enrolled device as the re-check asks about it.
type MultiesTarget struct {
	NodeID       string
	EnrollmentID string
	OwnerID      string
	WorkspaceID  string
}

// MultiesTargets lists every Multies-enrolled device, in a stable order.
func (s *Store) MultiesTargets() []MultiesTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []MultiesTarget
	for _, n := range s.data.Nodes {
		// A device that left is not asked about: Multies allows it until it
		// hears that it left, and that must not bring it back.
		if n.EnrollmentID == "" || s.departed[n.EnrollmentID] {
			continue
		}
		t := MultiesTarget{NodeID: n.ID, EnrollmentID: n.EnrollmentID, OwnerID: n.OwnerID}
		if network := s.data.Networks[n.NetworkID]; network != nil {
			t.WorkspaceID = network.WorkspaceID
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].NodeID < out[j].NodeID })
	return out
}

// MultiesDevice is one Multies-enrolled device of a workspace.
type MultiesDevice struct {
	NodeID       string
	EnrollmentID string
	IPv4         string
	LastSeen     time.Time
}

// MultiesDevices lists every Multies-enrolled device this server holds for
// a workspace, connected or not.
func (s *Store) MultiesDevices(workspaceID string) []MultiesDevice {
	s.mu.Lock()
	defer s.mu.Unlock()
	networkID := ""
	for _, n := range s.data.Networks {
		if workspaceID != "" && n.WorkspaceID == workspaceID {
			networkID = n.ID
			break
		}
	}
	out := []MultiesDevice{}
	if networkID == "" {
		return out
	}
	for _, n := range s.data.Nodes {
		if n.NetworkID == networkID && n.EnrollmentID != "" && !s.goneLocked(n) {
			out = append(out, MultiesDevice{NodeID: n.ID, EnrollmentID: n.EnrollmentID, IPv4: n.IPv4, LastSeen: n.LastSeen})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].EnrollmentID < out[j].EnrollmentID })
	return out
}

// heldLocked reports whether n is kept out: paused by the Multies hold,
// restored from the stored state and not confirmed by a check yet, or
// denied by Multies.
func (s *Store) heldLocked(n *netmap.Node) bool {
	return n.EnrollmentID != "" && (s.multiesHold || s.unconfirmed[n.ID] || s.denied[n.EnrollmentID] || s.departed[n.EnrollmentID])
}

// goneLocked reports whether n is gone though its removal is not stored
// yet: Multies denied it, or it left.
func (s *Store) goneLocked(n *netmap.Node) bool {
	return n.EnrollmentID != "" && (s.denied[n.EnrollmentID] || s.departed[n.EnrollmentID])
}

// DepartMulties takes a device enrolled through Multies away at once, in
// memory, because it is leaving or an operator removes it: no map, no
// relay, in nobody's map, not in presence, not on the dashboard. The
// caller then tries to store the removal; until that succeeds, every
// check round tries again (RemoveDepartedMulties). It returns the
// device's enrollment ID, or "" when it is not one enrolled through
// Multies (those keep today's behaviour).
func (s *Store) DepartMulties(nodeID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.data.Nodes[nodeID]
	if n == nil || n.EnrollmentID == "" {
		return ""
	}
	if s.departed == nil {
		s.departed = map[string]bool{}
	}
	s.departed[n.EnrollmentID] = true
	s.relayIndex = nil
	s.bumpLocked(n.NetworkID)
	return n.EnrollmentID
}

// RemoveDepartedMulties stores the removal of every device that left
// while its removal could not be stored.
func (s *Store) RemoveDepartedMulties() ([]RemovedNode, error) {
	s.mu.Lock()
	pending := len(s.departed) > 0
	s.mu.Unlock()
	if !pending {
		return nil, nil
	}
	end, werr := s.beginWrite()
	if werr != nil {
		return nil, werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.removeNodesLocked(func(n *netmap.Node) bool { return n.EnrollmentID != "" && s.departed[n.EnrollmentID] })
}

// DenyMulties takes away, at once and in memory, every device whose
// current enrollment is one of ids: no map, no relay, in no peer's map.
// It holds no write lock, so it is not delayed by a save in flight, and
// it does not depend on the removal being saved. It returns the devices
// it found, for the caller to close their relay connections and record.
func (s *Store) DenyMulties(ids []string) []RemovedNode {
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			want[id] = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []RemovedNode
	woken := map[string]bool{}
	for _, n := range s.data.Nodes {
		if n.EnrollmentID == "" || !want[n.EnrollmentID] {
			continue
		}
		if s.denied == nil {
			s.denied = map[string]bool{}
		}
		s.denied[n.EnrollmentID] = true
		found = append(found, RemovedNode{ID: n.ID, Name: n.Name, NetworkID: n.NetworkID, EnrollmentID: n.EnrollmentID})
		if !woken[n.NetworkID] {
			woken[n.NetworkID] = true
			s.bumpLocked(n.NetworkID)
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].ID < found[j].ID })
	return found
}

// AllowMulties forgets the denial of ids: a check allowed them again.
func (s *Store) AllowMulties(ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, id := range ids {
		if s.denied[id] {
			delete(s.denied, id)
			changed = true
		}
	}
	if !changed {
		return
	}
	for _, n := range s.data.Nodes {
		if n.EnrollmentID != "" && slices.Contains(ids, n.EnrollmentID) {
			s.bumpLocked(n.NetworkID)
		}
	}
}

// DeniedMulties lists the denied enrollments whose removal is not stored
// yet, for the next check round to try again. A denial no device holds
// any more (it enrolled again) is dropped.
func (s *Store) DeniedMulties() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := map[string]bool{}
	for _, n := range s.data.Nodes {
		if n.EnrollmentID != "" {
			held[n.EnrollmentID] = true
		}
	}
	out := make([]string, 0, len(s.denied))
	for id := range s.denied {
		if !held[id] {
			delete(s.denied, id)
			continue
		}
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// MultiesUnconfirmed reports whether a Multies-enrolled device restored
// from the stored state still waits for a successful check.
func (s *Store) MultiesUnconfirmed(nodeID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unconfirmed[nodeID]
}

// hasUnconfirmed reports whether any device waits for a successful check.
func (s *Store) hasUnconfirmed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.unconfirmed) > 0
}

// ConfirmMulties ends the wait of the restored devices a check round asked
// about and Multies allowed, each still under the enrollment it was asked
// about, and wakes their networks so they appear in their peers' maps. A
// device the round did not ask about (one restored while it ran) keeps
// waiting. A denial is not touched.
func (s *Store) ConfirmMulties(allowed []MultiesTarget) {
	s.mu.Lock()
	defer s.mu.Unlock()
	woken := map[string]bool{}
	for _, t := range allowed {
		n := s.data.Nodes[t.NodeID]
		if n == nil || !s.unconfirmed[n.ID] || n.EnrollmentID != t.EnrollmentID {
			continue
		}
		delete(s.unconfirmed, n.ID)
		if !woken[n.NetworkID] {
			woken[n.NetworkID] = true
			s.bumpLocked(n.NetworkID)
		}
	}
}

// SetMultiesHold pauses (or resumes) every Multies-enrolled device. When the
// state changes it wakes the networks those devices are in, so their long
// polls end now, and returns the paused devices' IDs for the caller to
// close their relay connections.
func (s *Store) SetMultiesHold(hold bool) (changed bool, nodes []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.multiesHold == hold {
		return false, nil
	}
	s.multiesHold = hold
	woken := map[string]bool{}
	for id, n := range s.data.Nodes {
		if n.EnrollmentID == "" {
			continue
		}
		nodes = append(nodes, id)
		if !woken[n.NetworkID] {
			woken[n.NetworkID] = true
			s.bumpLocked(n.NetworkID)
		}
	}
	sort.Strings(nodes)
	return true, nodes
}

// MultiesHold reports whether Multies-enrolled devices are paused.
func (s *Store) MultiesHold() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.multiesHold
}

// DeleteNetwork removes a network that has no devices, with its auth keys,
// sign-in rule and membership grants. A network with any device, approved
// or waiting, is refused with ErrNetworkNotEmpty.
func (s *Store) DeleteNetwork(networkID string) (*netmap.Network, error) {
	end, werr := s.beginWrite()
	if werr != nil {
		return nil, werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	network := s.data.Networks[networkID]
	if network == nil {
		return nil, ErrNotFound
	}
	for _, n := range s.data.Nodes {
		if n.NetworkID == networkID {
			return nil, ErrNetworkNotEmpty
		}
	}
	offset, hadOffset := s.data.NextIP[networkID]
	rule, hadRule := s.data.NetworkSSO[networkID]
	keys := map[string]*netmap.AuthKey{}
	for id, k := range s.data.AuthKeys {
		if k.NetworkID == networkID {
			keys[id] = k
		}
	}
	members := map[string]NetworkMember{}
	for key, m := range s.data.Memberships {
		if m.NetworkID == networkID {
			members[key] = m
		}
	}
	delete(s.data.Networks, networkID)
	delete(s.data.NextIP, networkID)
	delete(s.data.NetworkSSO, networkID)
	for id := range keys {
		delete(s.data.AuthKeys, id)
	}
	for key := range members {
		delete(s.data.Memberships, key)
	}
	if err := s.commitLocked(func() {
		s.data.Networks[networkID] = network
		if hadOffset {
			s.data.NextIP[networkID] = offset
		}
		if hadRule {
			s.data.NetworkSSO[networkID] = rule
		}
		for id, k := range keys {
			s.data.AuthKeys[id] = k
		}
		for key, m := range members {
			s.data.Memberships[key] = m
		}
	}); err != nil {
		return nil, err
	}
	s.bumpLocked(networkID)
	delete(s.changedAt, networkID)
	c := cloneNetwork(network)
	return &c, nil
}
