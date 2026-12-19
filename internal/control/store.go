// Package control implements the Mnet control plane: node
// registration, approval, auth keys, network maps and the admin API.
package control

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/privatefs"
)

var (
	ErrNotFound     = errors.New("not found")
	ErrUnauthorized = errors.New("unauthorized")
	ErrBadAuthKey   = errors.New("invalid or expired auth key")
	ErrBadName      = errors.New("invalid name")
	ErrBadPubKey    = errors.New("invalid wireguard public key")
)

// ApprovalIdentity is provenance from a verified OIDC login, not network
// ownership or an authorization grant. It never goes into peer maps.
type ApprovalIdentity struct {
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
}

type storeData struct {
	PendingSince       map[string]time.Time        `json:"pending_since"`
	Memberships        map[string]NetworkMember    `json:"memberships,omitempty"`
	ApprovalIdentities map[string]ApprovalIdentity `json:"approval_identities,omitempty"`
	// NetworkSSO holds, per network ID, that network's own sign-in rule.
	// It is not on netmap.Network, which is sent whole to every device.
	NetworkSSO map[string]SignInRule `json:"network_sso,omitempty"`
	// ApprovedRoutes holds, per device ID, the advertised routes the owner
	// approved. It is always a subset of that device's Routes, in the same
	// order. Only these are handed to peers or count for an access rule.
	ApprovedRoutes map[string][]string        `json:"approved_routes,omitempty"`
	Networks       map[string]*netmap.Network `json:"networks"`
	Nodes          map[string]*netmap.Node    `json:"nodes"`
	AuthKeys       map[string]*netmap.AuthKey `json:"auth_keys"`
	NodeTokens     map[string]string          `json:"node_tokens"`
	NextIP         map[string]int             `json:"next_ip"` // network ID -> host part offset
	// RelayUse is what the relay sent this month. It changes all the time,
	// so it is filled in only when the registry is written.
	RelayUse *relayUse `json:"relay_use,omitempty"`
}

// Store is the whole control-plane state, persisted as one JSON file.
//
// Locks, always taken in this order: the Multies check round's own lock,
// then wmu, then mu. Every change (a mutator) takes wmu first, through
// beginWrite, and holds it until its save has finished, so changes and
// saves happen one at a time and in order. mu guards the registry itself;
// reads (maps, relay decisions, snapshots) take only mu, so they never wait
// for a save that does not hold mu. No mutator calls another while it holds
// wmu.
type Store struct {
	wmu        sync.Mutex // the write lock; see above
	mu         sync.Mutex
	path       string
	data       storeData
	pending    PendingPolicy // bounds on never-approved requests
	version    int64
	changedAt  map[string]int64                  // network ID -> version of its latest change
	relayIndex map[string]string                 // network+public key -> node ID, invalidated on identity changes
	watchers   map[string]map[chan struct{}]bool // network ID -> waiters
	// multiesHold pauses every Multies-enrolled device: no map, no relay,
	// not a peer of anyone. The server sets it while Multies has not
	// confirmed those devices for too long. It is not saved.
	multiesHold bool
	// unconfirmed holds the Multies-enrolled devices restored from the
	// state Multies keeps that no check has confirmed since: like held
	// ones, they get no map or relay and are nobody's peer. Not saved.
	unconfirmed map[string]bool
	// denied holds the enrollment IDs Multies explicitly no longer allows
	// (a check answered allowed:false, or a revocation notice). A device
	// with one is refused everything at once, whether or not its removal
	// could be saved. An entry goes when the removal is stored or a later
	// check allows the enrollment. Not saved.
	denied map[string]bool
	// departed holds the enrollment IDs of devices enrolled through Multies
	// that left, or that an operator removed, while that removal was not
	// stored yet. Like a denied device such a device is refused everything
	// at once. Unlike a denial, a check that still allows the enrollment
	// does not bring it back: Multies lists it until it is told the device
	// left. An entry goes when the removal is stored or the device enrolls
	// again. Not saved.
	departed map[string]bool
	// pendingRoutes holds, in memory only, the full route offer of a
	// device waiting for approval when it offered more than the
	// maxPendingRoutes it may keep while waiting. Approval gives it the
	// whole offer: an approved device polls its status and does not join
	// again, so it would otherwise keep 8 routes until it restarts.
	pendingRoutes map[string][]string

	// caps holds what each workspace device says it can do with (see
	// netmap.CapsHeader), by device ID. It is kept like a last-seen time:
	// stored with the next save, never worth one of its own.
	caps map[string]string
	// always holds each workspace device's copy of its Always allow list, as
	// Multies last sent it. For display only, never stored.
	always map[string]alwaysCopy
	// former is the enrollment of devices removed lately, by network and key:
	// a host may report a session with one only after it is gone.
	former map[string]string
	// pairs caches who is paired, per network and map version (pairing.go).
	pairs map[string]*pairSet
	// sharingSeq counts changes of what devices share; sharingSaved is its
	// value when they were last stored. A change counts at once, stored or
	// not; every check round tries to store what is not.
	sharingSeq, sharingSaved uint64

	// remote is set for -state-store multies, nil for the state file.
	remote *remoteState
	// volatileSeq counts changes to last-seen times and endpoints;
	// savedSeq is its value when the registry was last stored. They differ
	// while volatile changes wait for a save (Multies state only).
	volatileSeq, savedSeq uint64
	// relay counts what the relay sends this month.
	relay relayMeter
}

// Open loads or creates the store at path.
func Open(path string) (*Store, error) {
	s := &Store{
		path:      path,
		pending:   PendingPolicy{MaxPerNetwork: DefaultMaxPendingPerNetwork, MaxAge: DefaultPendingMaxAge},
		changedAt: map[string]int64{},
		watchers:  map[string]map[chan struct{}]bool{},
	}
	s.data = emptyStoreData()
	if _, err := os.Lstat(path); err == nil {
		if err = privatefs.ProtectFile(path); err != nil {
			return nil, fmt.Errorf("store: private state file required: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if s.data, err = loadStateData(b); err != nil {
		return nil, err
	}
	s.relay.adopt(s.data.RelayUse)
	s.data.RelayUse = nil
	s.takeCapsLocked()
	return s, nil
}

func (s *Store) saveLocked() error {
	use, _, _ := s.relay.status()
	view := s.data
	view.RelayUse = &use
	b, err := json.MarshalIndent(&view, "", "  ")
	if err != nil {
		return err
	}
	if info, err := os.Lstat(s.path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("store: state destination must be a regular file")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".mnet-state-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	if err = privatefs.ProtectFile(tmp); err != nil {
		return err
	}
	if _, err = f.Write(b); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// changeOrigin marks a change that begins on a route with a save budget.
type changeOrigin int

// fromJoinOrLeaveRoute: the change begins on POST /api/join or /api/leave.
const fromJoinOrLeaveRoute changeOrigin = 1

// beginWrite takes the write lock for one change and returns its release.
// Every mutator calls it before it takes mu or reads anything it will
// change.
//
// With the state in Multies it also refuses while this server holds no
// current registry, and makes the first change claim the stored state.
func (s *Store) beginWrite() (end func(), err error) {
	s.wmu.Lock()
	if s.remote != nil {
		if err := s.remote.prepareWrite(s); err != nil {
			s.wmu.Unlock()
			return nil, err
		}
	}
	return s.wmu.Unlock, nil
}

// commitLocked makes failed persistence leave the live store unchanged.
// Rollback closures record only changed entries, not a full-store copy.
// Caller holds the write lock and mu. For the state file it writes the
// file under mu. For the state in Multies it releases mu while the write
// is sent (see remoteState.commitLocked).
func (s *Store) commitLocked(rollback func()) error { return s.commitWithLocked(rollback, false) }

// commitBudgetedLocked is commitLocked for a change that begins on POST
// /api/join or POST /api/leave: with the state in Multies its save counts
// against the save budget, and an empty budget rolls back with
// ErrSaveBudget.
func (s *Store) commitBudgetedLocked(rollback func()) error {
	return s.commitWithLocked(rollback, true)
}

func (s *Store) commitWithLocked(rollback func(), budgeted bool) error {
	if s.remote != nil {
		return s.remote.commitLocked(s, rollback, budgeted)
	}
	if err := s.saveLocked(); err != nil {
		rollback()
		return saveError{err}
	}
	return nil
}

// ErrNotSaved marks a change that was rolled back because the state file
// could not be written. It is the server's fault, never the request's.
var ErrNotSaved = errors.New("state could not be saved")

// saveError keeps the cause for the server log. The cause can name the
// operator's state path, so callers answer with a fixed message instead.
type saveError struct{ cause error }

func (e saveError) Error() string        { return ErrNotSaved.Error() + ": " + e.cause.Error() }
func (e saveError) Unwrap() error        { return e.cause }
func (e saveError) Is(target error) bool { return target == ErrNotSaved }

func newID(prefix string) string {
	b := make([]byte, 12)
	rand.Read(b)
	return prefix + "-" + hex.EncodeToString(b)
}

func newToken() string {
	b := make([]byte, 24)
	rand.Read(b)
	return "mnet_" + base64.RawURLEncoding.EncodeToString(b)
}

// bump records a network change and wakes map waiters. Caller holds the lock.
func (s *Store) bumpLocked(networkID string) {
	s.version++
	s.changedAt[networkID] = s.version
	for ch := range s.watchers[networkID] {
		close(ch)
		delete(s.watchers[networkID], ch)
	}
}

// Path returns the backing file path.
func (s *Store) Path() string { return s.path }

// Version returns the current global map version.
func (s *Store) Version() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// WaitForChange blocks until the network's map version exceeds since or the
// timeout passes. Returns the new version.
func (s *Store) WaitForChange(networkID string, since int64, timeout time.Duration) int64 {
	return s.WaitForChangeContext(context.Background(), networkID, since, timeout)
}

// WaitForChangeContext releases its watcher promptly when a client leaves.
// Versions are global, but only a change to this network ends the wait. The
// version is not persisted: a since above the current version is from before
// a restart and is as stale as one that predates this network's last change.
func (s *Store) WaitForChangeContext(ctx context.Context, networkID string, since int64, timeout time.Duration) int64 {
	s.mu.Lock()
	if s.changedAt[networkID] > since || since > s.version {
		v := s.version
		s.mu.Unlock()
		return v
	}
	ch := make(chan struct{})
	if s.watchers[networkID] == nil {
		s.watchers[networkID] = map[chan struct{}]bool{}
	}
	s.watchers[networkID][ch] = true
	s.mu.Unlock()

	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-ch:
	case <-t.C:
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.watchers[networkID], ch)
	return s.version
}

// CreateNetwork adds a network. Name must be DNS safe.
func (s *Store) CreateNetwork(name string) (*netmap.Network, error) {
	name, err := cleanName(name)
	if err != nil {
		return nil, err
	}
	end, werr := s.beginWrite()
	if werr != nil {
		return nil, werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range s.data.Networks {
		if n.Name == name {
			return nil, fmt.Errorf("network %q already exists", name)
		}
	}
	n := &netmap.Network{ID: newID("net"), Name: name, CreatedAt: time.Now().UTC()}
	s.data.Networks[n.ID] = n
	if err := s.commitLocked(func() { delete(s.data.Networks, n.ID) }); err != nil {
		return nil, err
	}
	copy := cloneNetwork(n)
	return &copy, nil
}

// Networks lists every network.
func (s *Store) Networks() []*netmap.Network {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*netmap.Network, 0, len(s.data.Networks))
	for _, n := range s.data.Networks {
		c := cloneNetwork(n)
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

var nameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

func cleanName(name string) (string, error) {
	n := []byte(name)
	for i, c := range n {
		if c >= 'A' && c <= 'Z' {
			n[i] = c + 32
		}
	}
	name = string(n)
	if !nameRE.MatchString(name) {
		return "", ErrBadName
	}
	return name, nil
}

func (s *Store) findNetworkLocked(idOrName string) *netmap.Network {
	if n := s.data.Networks[idOrName]; n != nil {
		return n
	}
	name, err := cleanName(idOrName)
	if err != nil {
		return nil
	}
	for _, n := range s.data.Networks {
		if n.Name == name {
			return n
		}
	}
	return nil
}

// allocIPLocked assigns within the mesh prefix, wrapping safely when the
// saved cursor is stale or outside the usable range. Existing node addresses
// are never moved. Network and broadcast addresses are not assigned.
func (s *Store) allocIPLocked(networkID string) (string, error) {
	used := map[string]bool{}
	for _, n := range s.data.Nodes {
		if n.NetworkID == networkID {
			used[n.IPv4] = true
		}
	}
	offset, ip, err := nextMeshIP(s.data.NextIP[networkID], (1<<22)-2, used)
	if err != nil {
		return "", err
	}
	s.data.NextIP[networkID] = offset
	return ip, nil
}

// A separate bounded chooser permits small-pool exhaustion tests without
// manufacturing millions of devices. max is the last usable host offset.
func nextMeshIP(cursor, max int, used map[string]bool) (int, string, error) {
	if max < 1 || max > (1<<22)-2 {
		return 0, "", fmt.Errorf("invalid mesh address range")
	}
	if cursor < 0 || cursor >= max {
		cursor = 0
	}
	for checked := 0; checked < max; checked++ {
		cursor++
		if cursor > max {
			cursor = 1
		}
		value := uint32(0x64400000) + uint32(cursor)
		ip := net.IPv4(byte(value>>24), byte(value>>16), byte(value>>8), byte(value)).String()
		if !used[ip] {
			return cursor, ip, nil
		}
	}
	return 0, "", fmt.Errorf("mesh address space exhausted")
}

// The encoded key is also an identity index. Accept one canonical spelling
// so equivalent base64 forms cannot allocate an alias of an existing node.
func validPubKey(pk string) bool {
	b, err := base64.StdEncoding.Strict().DecodeString(pk)
	return err == nil && len(b) == 32 && base64.StdEncoding.EncodeToString(b) == pk
}

// Join registers (or refreshes) a node. With a valid auth key the node is
// approved at once; otherwise it waits for admin approval.
// from is set only by POST /api/join, whose save counts against the save
// budget of the state kept by Multies (see commitBudgetedLocked).
func (s *Store) Join(req netmap.JoinRequest, from ...changeOrigin) (*netmap.JoinResponse, error) {
	budgeted := len(from) > 0 && from[0] == fromJoinOrLeaveRoute
	if !validPubKey(req.PubKey) {
		return nil, ErrBadPubKey
	}
	name, err := cleanName(req.Name)
	if err != nil {
		return nil, err
	}
	end, werr := s.beginWrite()
	if werr != nil {
		return nil, werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	network := s.findNetworkLocked(req.Network)
	if network == nil {
		return nil, ErrNotFound
	}

	// A WireGuard public key is public metadata, not proof of ownership.
	// Reusing a stored identity always needs its saved control credential,
	// even when a separate network-enrollment key is supplied.
	var node *netmap.Node
	for _, n := range s.data.Nodes {
		if n.NetworkID == network.ID && n.PubKey == req.PubKey {
			node = n
			break
		}
	}
	if node != nil && (req.NodeID != node.ID || req.NodeToken == "" || subtle.ConstantTimeCompare([]byte(s.data.NodeTokens[node.ID]), []byte(req.NodeToken)) != 1) {
		return nil, ErrUnauthorized
	}
	// A Multies workspace network admits devices only through Multies,
	// which keeps checking them. A device already there may refresh itself
	// with its own credential; a new device, or any enrollment key, would
	// put a device there that nothing re-checks. An expired device comes
	// back only by enrolling again: a refresh would renew its expiry
	// without approval and hide it from the removal of expired devices.
	if network.WorkspaceID != "" && (node == nil || req.AuthKey != "" || node.KeyExpired() || s.goneLocked(node)) {
		return nil, ErrNotFound
	}
	var previousNode netmap.Node
	existed := node != nil
	if existed {
		previousNode = cloneNode(node)
	}
	previousOffset, hadOffset := s.data.NextIP[network.ID]
	var usedKey *netmap.AuthKey
	var previousUses int
	approved := false
	if req.AuthKey != "" {
		k := s.findAuthKeyLocked(req.AuthKey)
		if k == nil || k.NetworkID != network.ID {
			return nil, ErrBadAuthKey
		}
		if k.ExpiresAt != nil && time.Now().After(*k.ExpiresAt) {
			return nil, ErrBadAuthKey
		}
		if !k.Reusable && k.Uses >= 1 {
			return nil, ErrBadAuthKey
		}
		usedKey = k
		previousUses = k.Uses
		k.Uses++
		approved = true
	}
	if node == nil && !approved && s.pending.MaxPerNetwork > 0 && s.pendingCountLocked(network.ID) >= s.pending.MaxPerNetwork {
		return nil, ErrPendingFull
	}
	pendingSince, wasPending := time.Time{}, false
	if node != nil {
		pendingSince, wasPending = s.data.PendingSince[node.ID]
	}
	if node == nil {
		node, err = s.newNodeLocked(network.ID, name, req.PubKey)
		if err != nil {
			if usedKey != nil {
				usedKey.Uses = previousUses
			}
			return nil, err
		}
		if !approved {
			s.data.PendingSince[node.ID] = node.CreatedAt
		}
	}
	if approved {
		delete(s.data.PendingSince, node.ID)
	}
	node.Approved = node.Approved || approved
	node.LastSeen = time.Now().UTC()
	if node.KeyExpired() {
		expiry := time.Now().UTC().Add(DefaultKeyExpiry)
		node.KeyExpiry = &expiry
		// Expiry revokes authorization, not identity. A saved node token
		// cannot silently bypass an admin expiration; require fresh approval
		// or a currently valid enrollment key.
		node.Approved = approved
	}
	node.ExitNode = req.ExitNode
	offered := cleanRoutes(req.Routes)
	node.Routes = offered
	if !node.Approved && len(offered) > maxPendingRoutes {
		node.Routes = append([]string(nil), offered[:maxPendingRoutes]...)
	}
	// An approval is for a route the device offers. One it no longer offers
	// is dropped, so offering it again later asks the owner again.
	restoreApprovals := s.keepApprovedRoutesLocked(node)
	if err := s.commitWithLocked(func() {
		restoreApprovals()
		if existed {
			// What the device shares may have changed while the save was
			// under way, and that does not depend on this save.
			sharing, deviceName := node.Sharing, node.DeviceName
			*node = previousNode
			node.Sharing, node.DeviceName = sharing, deviceName
		} else {
			delete(s.data.Nodes, node.ID)
			delete(s.data.NodeTokens, node.ID)
		}
		delete(s.data.PendingSince, node.ID)
		if wasPending {
			s.data.PendingSince[node.ID] = pendingSince
		}
		if hadOffset {
			s.data.NextIP[network.ID] = previousOffset
		} else {
			delete(s.data.NextIP, network.ID)
		}
		if usedKey != nil {
			usedKey.Uses = previousUses
		}
	}, budgeted); err != nil {
		return nil, err
	}
	s.relayIndex = nil
	if !node.Approved && len(offered) > len(node.Routes) {
		if s.pendingRoutes == nil {
			s.pendingRoutes = map[string][]string{}
		}
		s.pendingRoutes[node.ID] = offered
	} else {
		delete(s.pendingRoutes, node.ID)
	}
	s.bumpLocked(network.ID)
	return &netmap.JoinResponse{
		NodeID:    node.ID,
		NodeToken: s.data.NodeTokens[node.ID],
		Approved:  node.Approved,
	}, nil
}

// newNodeLocked adds a device to a network with a fresh mesh address, ID,
// control credential and key expiry, unapproved. Every way in (a join and
// a Multies enrollment) creates devices through it. The caller saves, and
// on failure deletes the node and its token and restores NextIP.
func (s *Store) newNodeLocked(networkID, name, pubKey string) (*netmap.Node, error) {
	ipv4, err := s.allocIPLocked(networkID)
	if err != nil {
		return nil, err
	}
	expiry := time.Now().UTC().Add(DefaultKeyExpiry)
	node := &netmap.Node{
		ID:        newID("node"),
		NetworkID: networkID,
		Name:      s.uniqueNodeNameLocked(networkID, name),
		PubKey:    pubKey,
		IPv4:      ipv4,
		CreatedAt: time.Now().UTC(),
		KeyExpiry: &expiry,
	}
	s.data.Nodes[node.ID] = node
	s.data.NodeTokens[node.ID] = newToken()
	return node, nil
}

func (s *Store) uniqueNodeNameLocked(networkID, want string) string {
	taken := map[string]bool{}
	for _, n := range s.data.Nodes {
		if n.NetworkID == networkID {
			taken[n.Name] = true
		}
	}
	// A name that a policy rule still refers to stays reserved after its
	// device is deleted: a later joiner choosing it would inherit the rule.
	if network := s.data.Networks[networkID]; network != nil && network.ACL != nil {
		for _, rule := range network.ACL.Rules {
			taken[strings.ToLower(rule.Src)] = true
			taken[strings.ToLower(rule.Dst)] = true
		}
	}
	if !taken[want] {
		return want
	}
	for i := 2; ; i++ {
		suffix := fmt.Sprintf("-%d", i)
		stem := want
		// cleanName bounds the requested ASCII label to 32 bytes. Keep the
		// automatic collision suffix within that same public name contract.
		if len(stem)+len(suffix) > 32 {
			stem = stem[:32-len(suffix)]
		}
		stem = strings.TrimRight(stem, "-")
		cand := stem + suffix
		if !taken[cand] {
			return cand
		}
	}
}

func (s *Store) findAuthKeyLocked(key string) *netmap.AuthKey {
	for _, k := range s.data.AuthKeys {
		if subtle.ConstantTimeCompare([]byte(k.Key), []byte(key)) == 1 {
			return k
		}
	}
	return nil
}

// AuthorizeNode checks a node ID plus token pair.
func (s *Store) AuthorizeNode(nodeID, token string) (*netmap.Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.data.Nodes[nodeID]
	if n == nil {
		return nil, ErrNotFound
	}
	// Same rule as Join: the stored token is a bearer secret, so the
	// comparison must not stop at the first differing byte.
	if token == "" || subtle.ConstantTimeCompare([]byte(s.data.NodeTokens[nodeID]), []byte(token)) != 1 {
		return nil, ErrUnauthorized
	}
	// Multies no longer allows it, or it left: to the device it is gone, as
	// it will be once its removal is saved.
	if s.goneLocked(n) {
		return nil, ErrNotFound
	}
	c := cloneNode(n)
	return &c, nil
}

// JoinStatus reports whether a node is approved yet.
func (s *Store) JoinStatus(nodeID, token string) (*netmap.JoinStatus, error) {
	n, err := s.AuthorizeNode(nodeID, token)
	if err != nil {
		return nil, err
	}
	return &netmap.JoinStatus{Approved: n.Approved, IPv4: n.IPv4}, nil
}

// Touch refreshes LastSeen.
func (s *Store) Touch(nodeID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.data.Nodes[nodeID]; n != nil {
		n.LastSeen = time.Now().UTC()
		s.volatileSeq++
	}
}

// WorkspaceMapValidFor is how long, in seconds, a device in a Multies
// workspace network may rely on its map without a newer one.
const WorkspaceMapValidFor = 86400

// DefaultKeyExpiry is how long a node key stays valid after the first
// join. Admins re-enable an expired node by rejoining it, which issues a
// fresh expiry.
const DefaultKeyExpiry = 180 * 24 * time.Hour

// ExpireNode forces a node's key to expire now (admin action and tests).
func (s *Store) ExpireNode(nodeID string) error {
	end, werr := s.beginWrite()
	if werr != nil {
		return werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.data.Nodes[nodeID]
	if n == nil {
		return ErrNotFound
	}
	previous := n.KeyExpiry
	past := time.Now().UTC().Add(-time.Minute)
	n.KeyExpiry = &past
	if err := s.commitLocked(func() { n.KeyExpiry = previous }); err != nil {
		return err
	}
	s.bumpLocked(n.NetworkID)
	return nil
}

// Bounds on what one device may self-report. Both lists are copied into
// every peer's map; the reference client serves at most 256 routes and
// reports a handful of endpoints. A device still waiting for approval,
// which anyone can create on an invite network, keeps at most
// maxPendingRoutes until it is approved and joins again.
const (
	maxNodeRoutes    = 256
	maxNodeEndpoints = 16
	maxEndpointBytes = 128
	maxPendingRoutes = 8
)

// meshMapped is the mesh range written as IPv4-mapped IPv6. Every route is
// compared in that form, so one rule covers both address families.
var meshMapped = func() netip.Prefix {
	mesh := netip.MustParsePrefix(netmap.VPNNetwork)
	return netip.PrefixFrom(netip.AddrFrom16(mesh.Addr().As16()), 96+mesh.Bits())
}()

// cleanRoutes keeps the first maxNodeRoutes distinct, valid CIDRs a device
// may offer to carry. Peers install an approved route as WireGuard allowed
// IPs, so two kinds are never kept, whatever is approved later: a default
// route (0.0.0.0/0, ::/0), which would take all of a peer's traffic, and a
// prefix that overlaps the addresses this store assigns, which would let
// one device claim another device's mesh address. The overlap is checked
// for IPv6 prefixes too: ::/1 and ::ffff:0:0/96 both contain the mesh range
// in its IPv4-mapped form.
func cleanRoutes(in []string) []string {
	var out []string
	for _, r := range in {
		if !routeAllowed(r) || slices.Contains(out, r) {
			continue
		}
		out = append(out, r)
		if len(out) == maxNodeRoutes {
			break
		}
	}
	return out
}

func routeAllowed(r string) bool {
	_, route, err := net.ParseCIDR(r)
	if err != nil {
		return false
	}
	ones, bits := route.Mask.Size()
	address, ok := netip.AddrFromSlice(route.IP.To16())
	if !ok || ones == 0 {
		return false
	}
	return !netip.PrefixFrom(address, ones+128-bits).Overlaps(meshMapped)
}

// ErrRouteNotOffered refuses an approval for a route the device does not
// advertise, or one no device may share.
var ErrRouteNotOffered = errors.New("this device is not offering that route")

// SetRouteApproval approves one route a device advertises, or stops sharing
// it. Until a route is approved no peer is told about it and no access rule
// is opened by it. Asking for what is already so changes nothing: nothing
// is saved and nobody is woken.
func (s *Store) SetRouteApproval(nodeID, route string, approve bool) error {
	end, werr := s.beginWrite()
	if werr != nil {
		return werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.data.Nodes[nodeID]
	if n == nil {
		return ErrNotFound
	}
	previous, had := s.data.ApprovedRoutes[nodeID]
	approved := slices.Contains(previous, route)
	if approve && (!slices.Contains(n.Routes, route) || !routeAllowed(route)) {
		return ErrRouteNotOffered
	}
	if approve == approved {
		return nil
	}
	// Rebuilt in the device's own order, as peers were always given it.
	var next []string
	for _, offered := range n.Routes {
		if offered != route && slices.Contains(previous, offered) || offered == route && approve {
			next = append(next, offered)
		}
	}
	mapWasNil := s.data.ApprovedRoutes == nil
	s.setApprovedRoutesLocked(nodeID, next)
	if err := s.commitLocked(func() {
		if had {
			s.data.ApprovedRoutes[nodeID] = previous
		} else {
			delete(s.data.ApprovedRoutes, nodeID)
		}
		if mapWasNil {
			s.data.ApprovedRoutes = nil
		}
	}); err != nil {
		return err
	}
	s.bumpLocked(n.NetworkID)
	return nil
}

func (s *Store) setApprovedRoutesLocked(nodeID string, routes []string) {
	if len(routes) == 0 {
		delete(s.data.ApprovedRoutes, nodeID)
		return
	}
	if s.data.ApprovedRoutes == nil {
		s.data.ApprovedRoutes = map[string][]string{}
	}
	s.data.ApprovedRoutes[nodeID] = routes
}

// keepApprovedRoutesLocked drops the device's approvals for routes it no
// longer advertises and returns how to undo that.
func (s *Store) keepApprovedRoutesLocked(n *netmap.Node) (undo func()) {
	previous, had := s.data.ApprovedRoutes[n.ID]
	if !had {
		return func() {}
	}
	var kept []string
	for _, offered := range n.Routes {
		if slices.Contains(previous, offered) && routeAllowed(offered) {
			kept = append(kept, offered)
		}
	}
	s.setApprovedRoutesLocked(n.ID, kept)
	return func() { s.data.ApprovedRoutes[n.ID] = previous }
}

// pruneRouteApprovalsLocked makes a loaded state keep the rule every change
// keeps: an approval exists only for a route its device advertises and this
// build accepts. State written before approvals existed has none, so every
// route saved there starts unapproved.
func (s *Store) pruneRouteApprovalsLocked() {
	for id := range s.data.ApprovedRoutes {
		if n := s.data.Nodes[id]; n != nil {
			s.keepApprovedRoutesLocked(n)
		} else {
			delete(s.data.ApprovedRoutes, id)
		}
	}
}

// endpointsPerFamily is how many endpoints of one family a device keeps
// for certain when it reports more than maxNodeEndpoints: a phone on mobile
// data often has a direct path only over IPv6, and a list of IPv6
// addresses must not push out the one IPv4 address STUN found either.
const endpointsPerFamily = 4

// cleanEndpoints keeps what a peer could send to: a literal address and a
// port, written the one way netip writes it (IPv4 written as IPv6 becomes
// IPv4), with no name, interface zone, port 0, unspecified or multicast
// address, and no IPv6 link-local address, which needs a zone. Sorted, each
// once, at most maxNodeEndpoints; over that, each family keeps its first
// endpointsPerFamily before the rest is filled in sorted order.
func cleanEndpoints(eps []string) []string {
	clean := make([]string, 0, len(eps))
	for _, endpoint := range eps {
		if len(endpoint) > maxEndpointBytes {
			continue
		}
		ap, err := netip.ParseAddrPort(endpoint)
		if err != nil || ap.Port() == 0 || ap.Addr().Zone() != "" {
			continue
		}
		a := ap.Addr().Unmap()
		if a.IsUnspecified() || a.IsMulticast() || a.Is6() && a.IsLinkLocalUnicast() {
			continue
		}
		clean = append(clean, netip.AddrPortFrom(a, ap.Port()).String())
	}
	sort.Strings(clean)
	clean = slices.Compact(clean)
	if len(clean) <= maxNodeEndpoints {
		return clean
	}
	kept := make([]string, 0, maxNodeEndpoints)
	taken := make(map[string]bool, maxNodeEndpoints)
	perFamily := map[bool]int{}
	for _, e := range clean {
		six := strings.HasPrefix(e, "[")
		if perFamily[six] < endpointsPerFamily {
			perFamily[six]++
			kept, taken[e] = append(kept, e), true
		}
	}
	for _, e := range clean {
		if len(kept) == maxNodeEndpoints {
			break
		}
		if !taken[e] {
			kept = append(kept, e)
		}
	}
	sort.Strings(kept)
	return kept
}

// ErrEndpointChurn refuses an endpoint change from a device that has changed
// its endpoints too often.
var ErrEndpointChurn = errors.New("endpoints changed too often")

// SetEndpoints stores a node's candidate endpoints, at most maxNodeEndpoints.
func (s *Store) SetEndpoints(nodeID string, eps []string) error {
	return s.SetEndpointsAdmitted(nodeID, eps, nil)
}

// SetEndpointsAdmitted is SetEndpoints with a say over changes. Every change
// saves the whole state and wakes the device's peers, so admit is asked
// before one is applied, and only then: reporting the stored endpoints again
// costs nothing and is never refused. A refused change returns
// ErrEndpointChurn and leaves the stored endpoints as they were.
func (s *Store) SetEndpointsAdmitted(nodeID string, eps []string, admit func() bool) error {
	end, werr := s.beginWrite()
	if werr != nil {
		return werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.data.Nodes[nodeID]
	if n == nil {
		return ErrNotFound
	}

	clean := cleanEndpoints(eps)
	previous := append([]string(nil), n.Endpoints...)
	sort.Strings(previous)
	previous = slices.Compact(previous)
	oldSeen, oldEndpoints := n.LastSeen, n.Endpoints
	n.LastSeen = time.Now().UTC()
	if slices.Equal(previous, clean) {
		s.volatileSeq++
		return nil
	}
	if admit != nil && !admit() {
		return ErrEndpointChurn
	}
	n.Endpoints = clean
	if err := s.commitLocked(func() { n.LastSeen = oldSeen; n.Endpoints = oldEndpoints }); err != nil {
		return err
	}
	// A device awaiting approval is in no peer's map; approval publishes it.
	if n.Approved {
		s.bumpLocked(n.NetworkID)
	}
	return nil
}

// Map builds the network map for a node.
// cloneNode makes a detached value, including all mutable nested data.
func cloneNode(n *netmap.Node) netmap.Node {
	c := *n
	c.Endpoints = append([]string(nil), n.Endpoints...)
	c.Routes = append([]string(nil), n.Routes...)
	if n.KeyExpiry != nil {
		expiry := *n.KeyExpiry
		c.KeyExpiry = &expiry
	}
	return c
}

// sharedNodeLocked is the detached record other devices are given: the
// routes the owner approved and no exit-node claim, which no client honours.
func (s *Store) sharedNodeLocked(n *netmap.Node) netmap.Node {
	c := *n
	c.Endpoints = append([]string(nil), n.Endpoints...)
	c.Routes = append([]string(nil), s.data.ApprovedRoutes[n.ID]...)
	c.ExitNode = false
	c.EnrollmentID = ""
	c.Sharing = nil // a device's own business: nobody else is told
	if n.KeyExpiry != nil {
		expiry := *n.KeyExpiry
		c.KeyExpiry = &expiry
	}
	return c
}

func cloneNetwork(n *netmap.Network) netmap.Network {
	c := *n
	if n.ACL != nil {
		c.ACL = &netmap.ACLPolicy{Rules: append([]netmap.ACLRule(nil), n.ACL.Rules...)}
	}
	return c
}

func (s *Store) Map(nodeID string) (*netmap.Map, error) {
	s.mu.Lock()
	self := s.data.Nodes[nodeID]
	if self == nil {
		s.mu.Unlock()
		return nil, ErrNotFound
	}
	if s.goneLocked(self) {
		// Answered like a removed device: "unknown node or token".
		s.mu.Unlock()
		return nil, ErrNotFound
	}
	if !self.Approved || self.KeyExpired() {
		s.mu.Unlock()
		return nil, ErrUnauthorized
	}
	if self.EnrollmentID != "" && s.multiesHold {
		s.mu.Unlock()
		return nil, ErrMultiesHold
	}
	if self.EnrollmentID != "" && s.unconfirmed[self.ID] {
		s.mu.Unlock()
		return nil, ErrMultiesUnconfirmed
	}
	network := s.data.Networks[self.NetworkID]
	if network == nil {
		s.mu.Unlock()
		return nil, ErrNotFound
	}
	m := &netmap.Map{Version: s.version, Network: cloneNetwork(network), Self: cloneNode(self), Generated: time.Now().UTC(), WorkspaceName: network.WorkspaceName}
	if network.WorkspaceID != "" {
		// A device that has had no newer map for this long drops its peers
		// until it gets one: Multies' decisions reach it at most this late
		// even when it cannot hear about a removal.
		m.ValidForSeconds = WorkspaceMapValidFor
	}
	// Snapshot only while holding the lock. ACL evaluation, sorting and
	// subsequent HTTP encoding work on owned values outside the store lock.
	// The device's own record keeps what it advertises. Every record used
	// as a peer or to decide a rule carries approved routes only.
	viewer := s.sharedNodeLocked(self)
	peers := make([]netmap.Node, 0, len(s.data.Nodes))
	if network.WorkspaceID != "" {
		m.Access = 1
		m.Self.DeviceID = self.EnrollmentID
		m.Self.ApprovedRoutes = append([]string(nil), s.data.ApprovedRoutes[self.ID]...)
		peers, m.Seen = s.workspacePeersLocked(self, peers, time.Now())
	} else {
		for _, n := range s.data.Nodes {
			if n.NetworkID == self.NetworkID && n.ID != self.ID && n.Approved && !n.KeyExpired() && !s.heldLocked(n) {
				peers = append(peers, s.sharedNodeLocked(n))
			}
		}
	}
	s.mu.Unlock()
	visible := 0
	for i := range peers {
		if filterPeerInPlace(m.Network.ACL, &viewer, &peers[i]) {
			peers[visible] = peers[i]
			visible++
		}
	}
	clear(peers[visible:])
	if visible > 0 {
		m.Peers = peers[:visible]
	}
	sort.Slice(m.Peers, func(i, j int) bool { return m.Peers[i].IPv4 < m.Peers[j].IPv4 })
	return m, nil
}

// Network returns one network by ID or name, or nil.
func (s *Store) Network(idOrName string) *netmap.Network {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.findNetworkLocked(idOrName)
	if n == nil {
		return nil
	}
	c := cloneNetwork(n)
	return &c
}

// SetACL validates and stores the network policy; nil clears it back to
// allow-all. Bumps the map version so long-polling nodes re-filter.
func (s *Store) SetACL(networkID string, pol *netmap.ACLPolicy) error {
	end, werr := s.beginWrite()
	if werr != nil {
		return werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.findNetworkLocked(networkID)
	if n == nil {
		return ErrNotFound
	}
	// The argument may be a name; devices and waiters are keyed by ID.
	networkID = n.ID
	if err := s.validateACL(networkID, pol); err != nil {
		return err
	}
	if pol != nil && len(pol.Rules) == 0 {
		pol = nil
	}
	if pol != nil {
		pol = &netmap.ACLPolicy{Rules: append([]netmap.ACLRule(nil), pol.Rules...)}
	}
	previous := n.ACL
	n.ACL = pol
	if err := s.commitLocked(func() { n.ACL = previous }); err != nil {
		return err
	}
	s.bumpLocked(networkID)
	return nil
}

// ApproveNodeAs marks a node approved and records the SSO identity
// behind the approval.
func (s *Store) ApproveNodeAs(nodeID, user string) error {
	return s.approveNode(nodeID, &user, nil, nil)
}

// ApproveNode marks a pending node approved.
func (s *Store) ApproveNode(nodeID string) error { return s.approveNode(nodeID, nil, nil, nil) }

// ApproveNodeIdentity records an issuer-bound subject only after verified
// authentication. Display email remains a label, never the account key.
// It does not ask the network's own sign-in rule; the sign-in path uses
// ApproveNodeSignIn, which does.
func (s *Store) ApproveNodeIdentity(nodeID, user, issuer, subject string) error {
	if issuer == "" || subject == "" {
		return fmt.Errorf("verified issuer and subject required")
	}
	return s.approveNode(nodeID, &user, &ApprovalIdentity{Issuer: issuer, Subject: subject}, nil)
}

// NodeApprovalIdentity returns a value copy for internal account groundwork.
// Absence in old stores stays unknown: never infer a principal from email.
func (s *Store) NodeApprovalIdentity(nodeID string) (ApprovalIdentity, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	identity, ok := s.data.ApprovalIdentities[nodeID]
	return identity, ok
}

// approveNode approves a device. signedIn is set when a person's sign-in is
// what approves it; the network's own sign-in rule then has to admit them.
func (s *Store) approveNode(nodeID string, user *string, identity *ApprovalIdentity, signedIn *OIDCClaims) error {
	end, werr := s.beginWrite()
	if werr != nil {
		return werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.data.Nodes[nodeID]
	if n == nil {
		return ErrNotFound
	}
	if signedIn != nil && !s.data.NetworkSSO[n.NetworkID].admits(signedIn) {
		refusal := &NetworkRefusal{NetworkID: n.NetworkID}
		if network := s.data.Networks[n.NetworkID]; network != nil {
			refusal.NetworkName = network.Name
		}
		return refusal
	}
	oldApproved, oldUser := n.Approved, n.User
	oldIdentity, hadIdentity := s.data.ApprovalIdentities[nodeID]
	identityMapWasNil := s.data.ApprovalIdentities == nil
	pendingSince, wasPending := s.data.PendingSince[nodeID]
	delete(s.data.PendingSince, nodeID)
	oldRoutes := n.Routes
	// The rest of the routes it offered while it waited (see pendingRoutes),
	// when that offer is still the one it holds.
	if full := s.pendingRoutes[nodeID]; !oldApproved && len(full) > len(n.Routes) && slices.Equal(full[:len(n.Routes)], n.Routes) {
		n.Routes = append([]string(nil), full...)
	}
	n.Approved = true
	if user != nil {
		n.User = *user
	}
	if identity != nil {
		if s.data.ApprovalIdentities == nil {
			s.data.ApprovalIdentities = map[string]ApprovalIdentity{}
		}
		s.data.ApprovalIdentities[nodeID] = *identity
	}
	if err := s.commitLocked(func() {
		n.Approved = oldApproved
		n.User = oldUser
		n.Routes = oldRoutes
		if wasPending {
			s.data.PendingSince[nodeID] = pendingSince
		}
		if hadIdentity {
			s.data.ApprovalIdentities[nodeID] = oldIdentity
		} else {
			delete(s.data.ApprovalIdentities, nodeID)
		}
		if identityMapWasNil {
			s.data.ApprovalIdentities = nil
		}
	}); err != nil {
		return err
	}
	delete(s.pendingRoutes, nodeID)
	s.bumpLocked(n.NetworkID)
	return nil
}

// DeleteNode removes a node entirely.
func (s *Store) DeleteNode(nodeID string) error {
	_, err := s.RemoveNode(nodeID)
	return err
}

// RemoveNode removes a node entirely and returns the record it removed.
func (s *Store) RemoveNode(nodeID string) (netmap.Node, error) { return s.removeNode(nodeID, false) }

// removeNode is RemoveNode; budgeted is set for POST /api/leave (see
// commitBudgetedLocked).
func (s *Store) removeNode(nodeID string, budgeted bool) (netmap.Node, error) {
	end, werr := s.beginWrite()
	if werr != nil {
		return netmap.Node{}, werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.data.Nodes[nodeID]
	if n == nil {
		return netmap.Node{}, ErrNotFound
	}
	token := s.data.NodeTokens[nodeID]
	identity, hadIdentity := s.data.ApprovalIdentities[nodeID]
	pendingSince, wasPending := s.data.PendingSince[nodeID]
	routes, hadRoutes := s.data.ApprovedRoutes[nodeID]
	delete(s.data.ApprovalIdentities, nodeID)
	delete(s.data.Nodes, nodeID)
	delete(s.data.NodeTokens, nodeID)
	delete(s.data.PendingSince, nodeID)
	delete(s.data.ApprovedRoutes, nodeID)
	forget := s.rememberKeyLocked(n)
	if err := s.commitWithLocked(func() {
		forget()
		s.data.Nodes[nodeID] = n
		s.data.NodeTokens[nodeID] = token
		if hadRoutes {
			s.data.ApprovedRoutes[nodeID] = routes
		}
		if wasPending {
			s.data.PendingSince[nodeID] = pendingSince
		}
		if hadIdentity {
			s.data.ApprovalIdentities[nodeID] = identity
		}
	}, budgeted); err != nil {
		return netmap.Node{}, err
	}
	delete(s.pendingRoutes, nodeID)
	s.forgetSharingLocked(nodeID)
	if n.EnrollmentID != "" {
		// The removal is stored: a departure or denial has done its work.
		delete(s.departed, n.EnrollmentID)
		delete(s.denied, n.EnrollmentID)
	}
	s.relayIndex = nil
	s.bumpLocked(n.NetworkID)
	return cloneNode(n), nil
}

// CreateAuthKey mints a join key for a network.
func (s *Store) CreateAuthKey(networkID, note string, reusable bool, ttl time.Duration) (*netmap.AuthKey, error) {
	end, werr := s.beginWrite()
	if werr != nil {
		return nil, werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.Networks[networkID] == nil {
		return nil, ErrNotFound
	}
	if s.data.Networks[networkID].WorkspaceID != "" {
		return nil, ErrWorkspaceNetwork
	}
	k := &netmap.AuthKey{
		ID:        newID("key"),
		NetworkID: networkID,
		Key:       newToken(),
		Note:      note,
		Reusable:  reusable,
		CreatedAt: time.Now().UTC(),
	}
	if ttl > 0 {
		t := time.Now().Add(ttl).UTC()
		k.ExpiresAt = &t
	}
	s.data.AuthKeys[k.ID] = k
	if err := s.commitLocked(func() { delete(s.data.AuthKeys, k.ID) }); err != nil {
		return nil, err
	}
	copy := cloneAuthKey(k)
	return &copy, nil
}

func cloneAuthKey(k *netmap.AuthKey) netmap.AuthKey {
	copy := *k
	if k.ExpiresAt != nil {
		expiry := *k.ExpiresAt
		copy.ExpiresAt = &expiry
	}
	return copy
}

// DeleteAuthKey removes a key.
func (s *Store) DeleteAuthKey(id string) error {
	end, werr := s.beginWrite()
	if werr != nil {
		return werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.data.AuthKeys[id]
	if previous == nil {
		return ErrNotFound
	}
	delete(s.data.AuthKeys, id)
	return s.commitLocked(func() { s.data.AuthKeys[id] = previous })
}

// Snapshot is the admin view of the world. A node's Routes are what the
// device advertises; ApprovedRoutes lists, per device ID, the ones the owner
// approved. A device with none approved has no entry.
type Snapshot struct {
	Networks       []*netmap.Network   `json:"networks"`
	Nodes          []*netmap.Node      `json:"nodes"`
	AuthKeys       []*netmap.AuthKey   `json:"auth_keys"`
	ApprovedRoutes map[string][]string `json:"approved_routes"`
}

// Snapshot returns a copy of all state for the admin API.
func (s *Store) Snapshot() *Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := &Snapshot{ApprovedRoutes: map[string][]string{}}
	for _, n := range s.data.Networks {
		c := cloneNetwork(n)
		snap.Networks = append(snap.Networks, &c)
	}
	for _, n := range s.data.Nodes {
		if n.EnrollmentID != "" && s.departed[n.EnrollmentID] {
			continue // the operator or the device removed it; only the save waits
		}
		c := cloneNode(n)
		c.Sharing = nil // not the operator's to read
		snap.Nodes = append(snap.Nodes, &c)
	}
	for id, routes := range s.data.ApprovedRoutes {
		snap.ApprovedRoutes[id] = append([]string(nil), routes...)
	}
	for _, k := range s.data.AuthKeys {
		c := cloneAuthKey(k)
		snap.AuthKeys = append(snap.AuthKeys, &c)
	}
	sort.Slice(snap.Networks, func(i, j int) bool { return snap.Networks[i].Name < snap.Networks[j].Name })
	sort.Slice(snap.Nodes, func(i, j int) bool { return snap.Nodes[i].CreatedAt.Before(snap.Nodes[j].CreatedAt) })
	sort.Slice(snap.AuthKeys, func(i, j int) bool { return snap.AuthKeys[i].CreatedAt.Before(snap.AuthKeys[j].CreatedAt) })
	return snap
}

// RelayAdmitted reports whether this exact identity may still hold a relay
// connection: the same device record, approved and not expired.
func (s *Store) RelayAdmitted(nodeID, networkID, pubKey string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.data.Nodes[nodeID]
	return n != nil && n.NetworkID == networkID && n.PubKey == pubKey && n.Approved && !n.KeyExpired() && !s.heldLocked(n)
}

// RelayAllowed revalidates both identities and current ACL on each packet.
// A scoped key index avoids a fleet-wide scan on every datagram.
func (s *Store) RelayAllowed(sourceID, dstKey string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	source := s.data.Nodes[sourceID]
	if source == nil || !source.Approved || source.KeyExpired() || s.heldLocked(source) {
		return false
	}
	if s.relayIndex == nil {
		s.relayIndex = make(map[string]string, len(s.data.Nodes))
		for id, node := range s.data.Nodes {
			s.relayIndex[node.NetworkID+"\x00"+node.PubKey] = id
		}
	}
	dst := s.data.Nodes[s.relayIndex[source.NetworkID+"\x00"+dstKey]]
	if dst == nil || !dst.Approved || dst.KeyExpired() || dst.NetworkID != source.NetworkID || s.heldLocked(dst) {
		return false
	}
	network := s.data.Networks[source.NetworkID]
	if network == nil {
		return false
	}
	if network.WorkspaceID != "" && !s.pairLocked(source, dst).paired {
		return false
	}
	if network.ACL == nil || len(network.ACL.Rules) == 0 {
		return true
	}
	// A rule about a subnet opens the path to the device that carries it
	// only for a route the owner approved.
	from, to := *source, *dst
	from.Routes, to.Routes = s.data.ApprovedRoutes[source.ID], s.data.ApprovedRoutes[dst.ID]
	return allowsPair(network.ACL, &from, &to)
}
