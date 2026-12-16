package control

// Bounds on approval requests nobody has answered. A join without an auth
// key needs only a network name, so without these an unauthenticated caller
// could grow the state file and take mesh addresses for as long as it liked.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// ErrPendingFull refuses a new approval request while its network already
// holds the configured number of never-approved requests.
var ErrPendingFull = errors.New("too many devices are waiting for approval in this network")

const (
	// DefaultMaxPendingPerNetwork is how many never-approved requests one
	// network keeps before it refuses further joins without an auth key.
	DefaultMaxPendingPerNetwork = 100
	// DefaultPendingMaxAge is how long a never-approved request is kept.
	DefaultPendingMaxAge = 7 * 24 * time.Hour
)

// PendingPolicy bounds never-approved requests. Zero turns a bound off.
type PendingPolicy struct {
	MaxPerNetwork int
	MaxAge        time.Duration
}

// ExpiredPending describes one request removed by ExpirePending.
type ExpiredPending struct {
	NodeID      string
	Name        string
	NetworkID   string
	NetworkName string
	Since       time.Time
}

// SetPendingPolicy replaces the bounds applied to later joins and sweeps.
func (s *Store) SetPendingPolicy(p PendingPolicy) error {
	if p.MaxPerNetwork < 0 || p.MaxAge < 0 {
		return fmt.Errorf("pending request bounds cannot be negative; use 0 to turn one off")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = p
	return nil
}

// PendingPolicy returns the bounds in force.
func (s *Store) PendingPolicy() PendingPolicy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending
}

// pendingCountLocked counts the never-approved requests of one network.
func (s *Store) pendingCountLocked(networkID string) int {
	count := 0
	for id := range s.data.PendingSince {
		if n := s.data.Nodes[id]; n != nil && n.NetworkID == networkID {
			count++
		}
	}
	return count
}

// PendingFullNetworks lists the networks that currently refuse new requests.
func (s *Store) PendingFullNetworks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	full := []string{}
	if s.pending.MaxPerNetwork == 0 {
		return full
	}
	for id := range s.data.Networks {
		if s.pendingCountLocked(id) >= s.pending.MaxPerNetwork {
			full = append(full, id)
		}
	}
	sort.Strings(full)
	return full
}

// ExpirePending removes every never-approved request older than the
// configured age in one save, so a large backlog costs one state write.
// A failed save removes nothing.
func (s *Store) ExpirePending(now time.Time) ([]ExpiredPending, error) {
	end, werr := s.beginWrite()
	if werr != nil {
		return nil, werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending.MaxAge == 0 {
		return nil, nil
	}
	type removed struct {
		node   *netmap.Node
		token  string
		since  time.Time
		routes []string // approved routes, nil when none
	}
	var gone []removed
	var expired []ExpiredPending
	for id, since := range s.data.PendingSince {
		n := s.data.Nodes[id]
		if n == nil || n.Approved || now.Sub(since) < s.pending.MaxAge {
			continue
		}
		gone = append(gone, removed{n, s.data.NodeTokens[id], since, s.data.ApprovedRoutes[id]})
		networkName := n.NetworkID
		if network := s.data.Networks[n.NetworkID]; network != nil {
			networkName = network.Name
		}
		expired = append(expired, ExpiredPending{NodeID: id, Name: n.Name, NetworkID: n.NetworkID, NetworkName: networkName, Since: since})
	}
	if len(gone) == 0 {
		return nil, nil
	}
	for _, r := range gone {
		delete(s.data.Nodes, r.node.ID)
		delete(s.data.NodeTokens, r.node.ID)
		delete(s.data.PendingSince, r.node.ID)
		delete(s.data.ApprovedRoutes, r.node.ID)
	}
	if err := s.commitLocked(func() {
		for _, r := range gone {
			s.data.Nodes[r.node.ID] = r.node
			s.data.NodeTokens[r.node.ID] = r.token
			s.data.PendingSince[r.node.ID] = r.since
			if r.routes != nil {
				s.data.ApprovedRoutes[r.node.ID] = r.routes
			}
		}
	}); err != nil {
		return nil, err
	}
	for _, r := range gone {
		delete(s.pendingRoutes, r.node.ID)
	}
	// A request awaiting approval is in no peer's map, so no map version
	// changes. Only the relay's key index can still name it.
	s.relayIndex = nil
	sort.Slice(expired, func(i, j int) bool { return expired[i].Since.Before(expired[j].Since) })
	return expired, nil
}

// adoptLegacyPendingLocked runs once for state written before requests were
// tracked. Approval is only ever withdrawn by a join that also renews the
// key expiry, so an unapproved device that still has its first expiry and
// no approving identity was never approved. Anything else is left alone.
func (s *Store) adoptLegacyPendingLocked() {
	s.data.PendingSince = map[string]time.Time{}
	for id, n := range s.data.Nodes {
		if n.Approved || n.User != "" || n.KeyExpiry == nil {
			continue
		}
		if _, approvedBefore := s.data.ApprovalIdentities[id]; approvedBefore {
			continue
		}
		if drift := n.KeyExpiry.Sub(n.CreatedAt.Add(DefaultKeyExpiry)); drift < -time.Second || drift > time.Second {
			continue
		}
		s.data.PendingSince[id] = n.CreatedAt
	}
}

// ExpirePending removes requests past the configured age and records each
// one, so an operator can see why a waiting device disappeared.
func (s *Server) ExpirePending() int {
	expired, err := s.store.ExpirePending(time.Now())
	if err != nil {
		// The detail can name the state path; it stays in the server log.
		log.Printf("pending expiry: %v", err)
		return 0
	}
	age := s.store.PendingPolicy().MaxAge
	for _, e := range expired {
		s.audit(nil, "pending_expire", e.Name, fmt.Sprintf("%s: %s was not approved within %s", e.NetworkName, e.NodeID, age), true)
		s.metrics.bump(&s.metrics.PendingExpired)
	}
	return len(expired)
}

// RunPendingExpiry sweeps expired requests until ctx ends.
func (s *Server) RunPendingExpiry(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if s.stateServing() {
			s.ExpirePending()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
