package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"fintex.au/mnet/internal/bind"
	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/stun"
	"golang.zx2c4.com/wireguard/device"
)

// PeerStatus is the CLI view of one peer.
type PeerStatus struct {
	Name           string `json:"name"`
	IPv4           string `json:"ipv4"`
	FQDN           string `json:"fqdn"`
	PubKeyShort    string `json:"pubkey_short"`
	Endpoint       string `json:"endpoint"`
	Relay          bool   `json:"relay"`
	LastHandshake  int64  `json:"last_handshake_ago_sec"`
	HandshakeState string `json:"handshake_state,omitempty"`
	Rx             int64  `json:"rx_bytes"`
	Tx             int64  `json:"tx_bytes"`
	Online         bool   `json:"online"`
	// Who the device belongs to and what it is, for a network that came from
	// a Multies workspace. Empty for a device joined with an invite.
	OwnerID    string `json:"owner_id,omitempty"`
	OwnerName  string `json:"owner_name,omitempty"`
	DeviceName string `json:"device_name,omitempty"`
	Platform   string `json:"platform,omitempty"`
	// LastSeenMS is when the control plane last heard from the device, in
	// Unix milliseconds, or 0 when it never has.
	LastSeenMS int64 `json:"last_seen_ms,omitempty"`
	// Workspace networks only: the enrollment, what this device may do with
	// the peer and the peer with it, and what it may do without anyone there
	// being asked. Each is "none", "see", "view" or "control".
	DeviceID    string `json:"device_id,omitempty"`
	YourAccess  string `json:"your_access,omitempty"`
	TheirAccess string `json:"their_access,omitempty"`
	AlwaysForMe string `json:"always_for_me,omitempty"`
}

// peerTrack is the path-selection state for one peer.
type peerTrack struct {
	node          netmap.Node
	cycle         int // position in the endpoint rotation
	onRelay       bool
	lastSwitch    time.Time
	lastDirectTry time.Time
	probe         bool      // one authenticated direct handshake after endpoint application
	seen          time.Time // when this device first had the peer in a map
	punching      bool      // a punch is running (punch.go)
}

// applyMap writes the map into the WireGuard device.
func (d *Daemon) applyMap(m *netmap.Map) {
	d.applyMu.Lock()
	defer d.applyMu.Unlock()
	d.applyMapLocked(m)
	select {
	case d.mapChanged <- struct{}{}:
	default:
	}
}

// refreshPaths uses the latest authorized map after taking the apply lock,
// so a path tick cannot reinstall an older map after peer revocation.
func (d *Daemon) refreshPaths() {
	d.applyMu.Lock()
	defer d.applyMu.Unlock()
	if m := d.currentMap(); m != nil {
		d.applyMapLocked(m)
	}
}

func (d *Daemon) applyMapLocked(m *netmap.Map) {
	m = unexpiredMap(m, time.Now())
	for i := range m.Peers {
		m.Peers[i].Routes = acceptedPeerRoutes(m.Peers[i].Routes)
	}
	// Who may come in first: a device that lost access is shut out before
	// anything else is done about it.
	d.guard(m)
	d.deviceMu.RLock()
	defer d.deviceMu.RUnlock()
	if d.dev == nil {
		return
	}
	var conf bytes.Buffer
	wanted := make(map[string]bool, len(m.Peers))
	for _, p := range m.Peers {
		wanted[p.PubKey] = true
	}
	var removed []string
	d.peersMu.Lock()
	for key := range d.peers {
		if !wanted[key] {
			if raw, err := base64.StdEncoding.DecodeString(key); err == nil && len(raw) == 32 {
				fmt.Fprintf(&conf, "public_key=%s\nremove=true\n", hex.EncodeToString(raw))
			}
			removed = append(removed, key)
		}
	}
	d.peersMu.Unlock()
	var probes []device.NoisePublicKey
	var alongside []directProbe
	endpointFilter := newEndpointRouteFilter(m.Peers)
	ipv6, lan := d.bind != nil && d.bind.HasIPv6(), d.lanPrefixes()
	// Where the device is sending now, read once before anything is written.
	var learned map[string]*peerStats
	var current bytes.Buffer
	if err := d.dev.IpcGetOperation(&current); err == nil {
		learned = parsePeerStats(current.String())
	}
	now := time.Now()
	for _, p := range m.Peers {
		p.Endpoints = usableEndpoints(endpointFilter.safe(p.Endpoints), ipv6, lan)
		pub, err := base64.StdEncoding.DecodeString(p.PubKey)
		if err != nil || len(pub) != 32 {
			continue
		}
		d.peersMu.Lock()
		st := d.peers[p.PubKey]
		var advertisedBefore []string
		if st == nil {
			// A new peer is reached over the relay at once. Its direct
			// addresses are probed alongside (selectPaths), and it moves to
			// one only when that address has answered.
			st = &peerTrack{node: p, onRelay: true, seen: time.Now()}
			d.peers[p.PubKey] = st
		} else {
			advertisedBefore = st.node.Endpoints
			st.node = p
		}
		ep := st.currentEndpoint()
		if keepsLearnedPath(learned[p.PubKey], ep, advertisedBefore, p.Endpoints, now) {
			ep = ""
		}
		if st.probe && !st.onRelay && !strings.HasPrefix(ep, bind.RelayPrefix) {
			var key device.NoisePublicKey
			copy(key[:], pub)
			probes = append(probes, key)
			st.probe = false
		} else if st.probe && st.onRelay && len(st.node.Endpoints) > 0 && hasSession(learned[p.PubKey], now) {
			// Without a session the probe stays for sendHeldProbes. A punch
			// that runs probes the same addresses.
			if !st.punching {
				var key device.NoisePublicKey
				copy(key[:], pub)
				alongside = append(alongside, directProbe{key: key, to: slices.Clone(st.node.Endpoints)})
			}
			st.probe = false
		}
		d.peersMu.Unlock()
		fmt.Fprintf(&conf, "public_key=%s\n", hex.EncodeToString(pub))
		fmt.Fprintf(&conf, "replace_allowed_ips=true\n")
		fmt.Fprintf(&conf, "allowed_ip=%s/32\n", p.IPv4)
		for _, r := range p.Routes {
			fmt.Fprintf(&conf, "allowed_ip=%s\n", r)
		}
		if d.state.UseExitNode != "" && p.ExitNode && (p.Name == d.state.UseExitNode || p.IPv4 == d.state.UseExitNode) {
			fmt.Fprintf(&conf, "allowed_ip=0.0.0.0/0\n")
			fmt.Fprintf(&conf, "allowed_ip=::/0\n")
		}
		fmt.Fprintf(&conf, "persistent_keepalive_interval=25\n")
		if ep != "" {
			fmt.Fprintf(&conf, "endpoint=%s\n", ep)
		}
	}
	if err := d.dev.IpcSetOperation(&conf); err != nil {
		d.setErr(fmt.Errorf("apply map: %w", err))
		return
	}
	for _, key := range probes {
		if peer := d.dev.LookupPeer(key); peer != nil {
			_ = peer.SendHandshakeInitiation(false)
		}
	}
	for _, probe := range alongside {
		d.probeDirect(probe)
	}
	d.peersMu.Lock()
	for _, key := range removed {
		delete(d.peers, key)
	}
	d.peersMu.Unlock()
	d.mu.Lock()
	d.lastMap = m
	if d.status == "up" || d.status == "key-expired" || d.status == "waiting-approval" {
		if m.Self.KeyExpired() {
			d.status = "key-expired"
		} else if m.Self.Approved {
			d.status = "up"
			d.approvalURL = ""
		}
	}
	d.mu.Unlock()
	// Again, in case a change of sharing judged by the map before this one.
	d.guard(m)
	if d.subnets != nil {
		var routes []string
		for _, p := range m.Peers {
			routes = append(routes, p.Routes...)
		}
		if err := d.subnets.Sync(routes); err != nil {
			d.setErr(err)
		}
	}
	d.followMeshAddressLocked(m)
	if d.dns != nil {
		d.dns.Update(m)
	}
}

// acceptedPeerRoutes keeps the advertised routes this device will give a
// peer. Each becomes a WireGuard allowed IP, and a prefix belongs to one peer
// only, so a route inside the mesh range would move another peer's address
// (or all of them) to the advertiser. The control plane drops such routes at
// join, but this device does not rely on that: an older server, or state
// saved before the filter existed, can still send them. An unparseable entry
// is dropped too, because the device refuses the whole configuration for it
// and every peer would lose its update. The result is a new slice; the
// received map is not modified.
func acceptedPeerRoutes(routes []string) []string {
	mesh := netip.MustParsePrefix("100.64.0.0/10")
	var kept []string
	for _, raw := range routes {
		p, err := netip.ParsePrefix(raw)
		if err != nil || p.Masked().Overlaps(mesh) {
			continue
		}
		kept = append(kept, raw)
	}
	return kept
}

// Never choose an underlay endpoint that the current mesh routes back
// into the TUN. This can include another peer's advertised subnet.
func safePeerEndpoints(endpoints []string, peers []netmap.Node) []string {
	return newEndpointRouteFilter(peers).safe(endpoints)
}

// Build once per map, not once per peer. Membership requires at most 33 IPv4
// or 129 IPv6 prefix-length probes, regardless of the number of routed peers.
type endpointRouteFilter struct {
	prefixes       map[netip.Prefix]struct{}
	v4Bits, v6Bits []int
}

func newEndpointRouteFilter(peers []netmap.Node) endpointRouteFilter {
	f := endpointRouteFilter{prefixes: make(map[netip.Prefix]struct{})}
	var v4Seen [33]bool
	var v6Seen [129]bool
	add := func(p netip.Prefix) {
		p = p.Masked()
		f.prefixes[p] = struct{}{}
		bits := p.Bits()
		if p.Addr().Is4() {
			if !v4Seen[bits] {
				f.v4Bits = append(f.v4Bits, bits)
				v4Seen[bits] = true
			}
		} else if !v6Seen[bits] {
			f.v6Bits = append(f.v6Bits, bits)
			v6Seen[bits] = true
		}
	}
	add(netip.MustParsePrefix("100.64.0.0/10"))
	for _, peer := range peers {
		for _, raw := range peer.Routes {
			if p, err := netip.ParsePrefix(raw); err == nil {
				add(p)
			}
		}
	}
	return f
}

func (f endpointRouteFilter) contains(addr netip.Addr) bool {
	// Preserve Prefix.Contains semantics: a zoned address never matches a
	// prefix, and IPv4-mapped endpoints are checked as their IPv4 address.
	addr = addr.Unmap()
	if addr.Zone() != "" {
		return false
	}
	bits := f.v6Bits
	if addr.Is4() {
		bits = f.v4Bits
	}
	for _, n := range bits {
		if _, blocked := f.prefixes[netip.PrefixFrom(addr, n).Masked()]; blocked {
			return true
		}
	}
	return false
}

func (f endpointRouteFilter) safe(endpoints []string) []string {
	var safe []string
	for _, endpoint := range endpoints {
		addr, err := netip.ParseAddrPort(endpoint)
		if err != nil {
			continue
		}
		if !f.contains(addr.Addr()) {
			safe = append(safe, endpoint)
		}
	}
	return safe
}

// keepsLearnedPath reports whether a map application must leave a peer's
// endpoint in the device alone.
//
// WireGuard moves a peer's endpoint to wherever that peer's authenticated
// packets come from. For a peer behind a NAT that address is often one no
// map carries: the mapping the NAT made toward this device. It is the one
// path known to work, and the addresses the peer advertises may not reach it
// from here at all. Writing an advertised address over it cuts the peer off
// until it next transmits, which with no traffic of its own is its keepalive,
// up to 25 seconds later.
//
// So the learned endpoint stays while it is direct and the peer has completed
// a handshake recently, the same test path selection uses for "nothing to
// do". Two things still replace it at once. Path selection replaces it when
// the handshake goes stale, by probing the advertised addresses. A map that
// withdraws the address replaces it: if the peer used to advertise the
// learned address, or another port on the same IP, and no longer does, it has
// left that network or restarted, and waiting for the handshake to go stale
// would leave it unreachable.
func keepsLearnedPath(s *peerStats, chosen string, advertisedBefore, advertised []string, now time.Time) bool {
	if s == nil || s.endpoint == "" || s.endpoint == chosen || strings.HasPrefix(s.endpoint, bind.RelayPrefix) {
		return false
	}
	if s.handshake <= 0 || now.Unix()-s.handshake >= 90 {
		return false
	}
	at, err := netip.ParseAddrPort(s.endpoint)
	if err != nil {
		return false
	}
	had := func(list []string) (address, host bool) {
		for _, raw := range list {
			candidate, err := netip.ParseAddrPort(raw)
			if err != nil {
				continue
			}
			if candidate.Addr().Unmap() == at.Addr().Unmap() {
				host = true
				if candidate.Port() == at.Port() {
					address = true
				}
			}
		}
		return
	}
	addressBefore, hostBefore := had(advertisedBefore)
	addressNow, hostNow := had(advertised)
	if (addressBefore && !addressNow) || (hostBefore && !hostNow) {
		return false
	}
	return true
}

func (st *peerTrack) currentEndpoint() string {
	if st.onRelay || len(st.node.Endpoints) == 0 {
		return bind.RelayPrefix + st.node.PubKey
	}
	return st.node.Endpoints[st.cycle%len(st.node.Endpoints)]
}

// mapLoop long polls the control plane for new maps.
// A received authorization denial must withdraw the old dataplane map,
// not preserve it as though only connectivity had failed.
func (d *Daemon) denyMap(m *netmap.Map) {
	denied := *m
	denied.Self.Approved = false
	denied.Peers, denied.Seen = nil, nil
	d.sharing.Suspend()
	d.applyMap(&denied)
	d.mu.Lock()
	if d.status == "up" {
		d.status = "waiting-approval"
	}
	d.mu.Unlock()
}

// takeAnswer puts the map in force that answers the poll sent at sent, starts
// the punches it asks for, which end with ctx, and then counts the answer.
// asked is whether somebody asked just as it came: it reports whether the next
// poll must still ask at once for them.
func (d *Daemon) takeAnswer(ctx context.Context, m *netmap.Map, sent time.Duration, asked bool) (now bool) {
	d.setPaused(false)
	d.noteMap(m)
	if m.Self.Approved {
		d.observe(m)
		d.clearErr(rejoinError) // authorized again, with or without a re-join
		d.applyMap(m)
		d.startPunches(ctx, m.Punch)
	} else {
		d.denyMap(m)
	}
	if asked {
		now = d.stillAsked(sent)
	}
	d.noteAnswered(sent)
	return now
}

func (d *Daemon) mapLoop(ctx context.Context) {
	changes := d.networkChanges()
	now := false // somebody waits for the answer: do not wait for a change
	// A wish that an earlier loop was stopped before it could grant.
	select {
	case <-d.ask:
	default:
	}
	d.forcedDone()
	for {
		var since int64
		if m := d.currentMap(); m != nil && !d.isStale() {
			// After a map ran out the whole map is asked for, even if its
			// version has not changed, so the peers come back at once.
			since = m.Version
		}
		cc := d.client()
		var m *netmap.Map
		var err error
		var moved, asked bool
		if now {
			waitContext(ctx, spread(forcedSpread))
			d.forcedBegins()
		}
		sent := bootclock.Running()
		if now {
			// Over a new connection: the kept one may have died unnoticed.
			cc.ResetConnections()
			moved = untilChange(ctx, changes, func(ctx context.Context) {
				quick, cancel := context.WithTimeout(ctx, askedPoll)
				defer cancel()
				m, err = cc.MapPunching(quick)
			})
			now = false
			d.forcedDone()
		} else {
			moved, asked = d.untilAsked(ctx, changes, func(ctx context.Context) { m, err = cc.WaitMapPunching(ctx, since) })
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if asked {
				now = true
				continue
			}
			if moved {
				// The poll was waiting on the network the machine has left,
				// where it would have stayed until its timeout. Ask again
				// now. This cannot spin: changes arrive a settle time apart.
				now = d.doubted()
				continue
			}
			if errors.Is(err, controlclient.ErrForbidden) {
				d.setPaused(true)
				d.denyMap(&netmap.Map{})
				waitContext(ctx, 2*time.Second)
				continue
			}
			if errors.Is(err, controlclient.ErrUnauthorized) {
				d.rejoin(ctx, cc)
				continue
			}
			// A change of network ends the wait: the new one may work. So
			// does somebody who needs an answer.
			if controlclient.Transport(err) {
				cc.ResetConnections()
			}
			_, now = d.untilAsked(ctx, changes, func(ctx context.Context) { waitContext(ctx, retryEvery+spread(retrySpread)) })
			now = now || d.doubted()
			continue
		}
		now = d.takeAnswer(ctx, m, sent, asked)
	}
}

// endpointLoop discovers and reports our public and local endpoints.
func (d *Daemon) endpointLoop(ctx context.Context) {
	changes := d.networkChanges()
	for {
		if untilChange(ctx, changes, d.discoverEndpoints) {
			// The machine changed networks while this round was probing or
			// reporting: what it found is about the old one. Start over.
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-changes:
			// The machine changed networks: re-resolve now so peers
			// get the new endpoint within seconds, not on the next
			// 45 second tick.
			continue
		case <-d.rediscover:
			// The router made or dropped a port mapping.
			continue
		case <-time.After(45 * time.Second):
		}
	}
}

func (d *Daemon) discoverEndpoints(ctx context.Context) {
	if d.bind == nil || d.client() == nil {
		return
	}
	port := int(d.bind.Port())

	// One transaction per family: each is settled by its first answer.
	req4, tx4 := stun.NewRequest()
	req6, tx6 := stun.NewRequest()
	now := time.Now()
	d.startStunProbe(tx4, now)
	if d.bind.HasIPv6() {
		d.startStunProbe(tx6, now)
	} else {
		req6 = nil
	}
	d.sendStunProbes(ctx, req4, req6)
	// Give responses a moment, the handler fills stunResult and stunResult6.
	waitContext(ctx, 1200*time.Millisecond)
	if ctx.Err() != nil {
		return
	}
	d.stunMu.Lock()
	public := []string{d.stunResult, d.stunResult6}
	d.stunMu.Unlock()
	if ap := d.mapped.Load(); ap != nil {
		public = append(public, publicMapping(*ap, public[0]))
	}

	// Local LAN addresses help peers on the same network.
	meshIP := ""
	if m := d.currentMap(); m != nil {
		meshIP = m.Self.IPv4
	}
	addrs := d.localAddresses(meshIP)
	lan := lanPrefixesOf(addrs)
	d.lan.Store(&lan)
	d.reportEndpoints(ctx, endpointReport(public, localEndpoints(addrs, port, d.bind.HasIPv6())))
}

// maxReportedEndpoints is how many endpoints the control plane keeps for a
// device. A report stays within it by itself, so the control plane never
// has to choose what to leave out.
const maxReportedEndpoints = 16

// endpointReport joins what discovery found, most useful first: the public
// endpoints (STUN, a router's port mapping), then the local ones. Each once,
// at most maxReportedEndpoints.
func endpointReport(public, local []string) []string {
	var out []string
	for _, list := range [][]string{public, local} {
		for _, e := range list {
			if e != "" && !slices.Contains(out, e) && len(out) < maxReportedEndpoints {
				out = append(out, e)
			}
		}
	}
	return out
}

// The control plane admits a burst of endpoint changes from one device and
// then 4 a minute. Staying at that steady rate keeps a device inside its
// budget without knowing how much of the burst is left.
const (
	endpointChangeWindow     = time.Minute
	endpointChangesPerWindow = 4
	// endpointHold is the wait after a refused report that named none.
	endpointHold = time.Minute
)

// endpointReports is what the endpoint loop remembers between reports.
type endpointReports struct {
	now       func() time.Time // nil reads the wall clock
	accepted  []string         // sorted list the control plane last accepted
	known     bool             // accepted holds a report
	changes   []time.Time      // changed reports sent within the last window
	holdUntil time.Time        // the control plane asked for no report before this
}

// admit reports whether list may be sent at now, and counts it when it is a
// change. Repeating the accepted list is the device's sign of life and is
// never a change; a change beyond the budget waits for a later round.
func (e *endpointReports) admit(list []string, now time.Time) bool {
	if now.Before(e.holdUntil) {
		return false
	}
	if e.known && slices.Equal(list, e.accepted) {
		return true
	}
	recent := e.changes[:0]
	for _, at := range e.changes {
		if now.Sub(at) < endpointChangeWindow {
			recent = append(recent, at)
		}
	}
	e.changes = recent
	if len(e.changes) >= endpointChangesPerWindow {
		return false
	}
	e.changes = append(e.changes, now)
	return true
}

// reportEndpoints sends one discovered endpoint list to the control plane,
// no more often than the control plane accepts changes from one device.
func (d *Daemon) reportEndpoints(ctx context.Context, out []string) {
	slices.Sort(out)
	out = slices.Compact(out)
	e := &d.endpoints
	now := time.Now()
	if e.now != nil {
		now = e.now()
	}
	if !e.admit(out, now) {
		return
	}
	err := d.client().ReportEndpoints(ctx, out)
	if controlclient.RateLimited(err) {
		// The last accepted endpoints stay in force and the control plane
		// was reached: this is its pacing, not a failure to show, and it
		// says nothing about this device's authorization.
		wait := askedWait(err, endpointHold)
		e.holdUntil = now.Add(wait)
		log.Printf("mnetd: the control plane limited endpoint reports; next report in %s", wait.Round(time.Second))
		d.clearErr(endpointReportError)
		return
	}
	if err != nil {
		if ctx.Err() != nil {
			return // Down canceled the report; that is not a failure to show
		}
		d.setErr(fmt.Errorf(endpointReportError+"%w", err))
		return
	}
	e.accepted, e.known = out, true
	// This recurring report recovered: stop showing its own earlier failure.
	d.clearErr(endpointReportError)
}

const endpointReportError = "report endpoints: "

// stunLookupBudget bounds name resolution for one discovery round.
const stunLookupBudget = 2 * time.Second

// sendStunProbes resolves server names under the loop context before writing
// from the WireGuard socket. The socket write's own resolution cannot be
// canceled: with DNS silently dropped it held this loop, and so Down or a
// service stop, for the system resolver's whole retry budget per server.
// req4 goes to each server's first IPv4 address and req6, unless nil, to its
// first IPv6 address, from the socket of that family.
func (d *Daemon) sendStunProbes(ctx context.Context, req4, req6 []byte) {
	lookup, cancel := context.WithTimeout(ctx, stunLookupBudget)
	defer cancel()
	network := "ip4"
	if req6 != nil {
		network = "ip"
	}
	for _, srv := range stun.DefaultServers {
		host, port, err := net.SplitHostPort(srv)
		if err != nil {
			continue
		}
		addrs, err := net.DefaultResolver.LookupNetIP(lookup, network, host)
		if err != nil {
			continue
		}
		sent4, sent6 := false, req6 == nil
		for _, a := range addrs {
			a = a.Unmap()
			switch {
			case a.Is4() && !sent4:
				sent4 = true
				_ = d.bind.WriteStun(req4, net.JoinHostPort(a.String(), port))
			case a.Is6() && !sent6:
				sent6 = true
				_ = d.bind.WriteStun(req6, net.JoinHostPort(a.String(), port))
			}
		}
	}
}

// startStunProbe prunes even when every STUN server is silent. Waiting for
// onStun to prune leaves unanswered transactions growing on offline networks.
// A new round forgets what the last one found.
func (d *Daemon) startStunProbe(txid stun.TxID, now time.Time) {
	d.stunMu.Lock()
	defer d.stunMu.Unlock()
	d.expireStunLocked(now)
	d.stunResult, d.stunResult6 = "", ""
	d.stunTx[txid] = now
}

// expireStunLocked requires stunMu.
func (d *Daemon) expireStunLocked(now time.Time) {
	for txid, at := range d.stunTx {
		if now.Sub(at) > 10*time.Second {
			delete(d.stunTx, txid)
		}
	}
}

// onStun handles intercepted STUN responses from the bind. The answer's
// family says which result it is.
func (d *Daemon) onStun(msg []byte) {
	d.stunMu.Lock()
	defer d.stunMu.Unlock()
	d.expireStunLocked(time.Now())
	for txid := range d.stunTx {
		if ep, err := stun.ParseResponse(msg, txid); err == nil {
			if ap, perr := netip.ParseAddrPort(ep); perr == nil && ap.Addr().Unmap().Is6() {
				d.stunResult6 = ep
			} else {
				d.stunResult = ep
			}
			delete(d.stunTx, txid)
			return
		}
	}
}

// peerStats is parsed device IPC output for one peer.
type peerStats struct {
	endpoint  string
	handshake int64 // unix time
	rx, tx    int64
	keepalive int64
}

// stats reads every peer's counters from the device.
func (d *Daemon) stats() map[string]*peerStats {
	d.deviceMu.RLock()
	defer d.deviceMu.RUnlock()
	out := map[string]*peerStats{}
	if d.dev == nil {
		return out
	}
	var buf bytes.Buffer
	if err := d.dev.IpcGetOperation(&buf); err != nil {
		return out
	}
	return parsePeerStats(buf.String())
}

func parsePeerStats(raw string) map[string]*peerStats {
	out := map[string]*peerStats{}
	var cur *peerStats
	var curKey string
	for _, line := range strings.Split(raw, "\n") {
		k, v, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		switch k {
		case "public_key":
			raw, err := hex.DecodeString(v)
			if err != nil || len(raw) != 32 {
				cur = nil
				continue
			}
			curKey = base64.StdEncoding.EncodeToString(raw)
			cur = &peerStats{}
			out[curKey] = cur
		case "endpoint":
			if cur != nil {
				cur.endpoint = v
			}
		case "last_handshake_time_sec":
			if cur != nil {
				cur.handshake, _ = strconv.ParseInt(v, 10, 64)
			}
		case "rx_bytes":
			if cur != nil {
				cur.rx, _ = strconv.ParseInt(v, 10, 64)
			}
		case "tx_bytes":
			if cur != nil {
				cur.tx, _ = strconv.ParseInt(v, 10, 64)
			}
		case "persistent_keepalive_interval":
			if cur != nil {
				cur.keepalive, _ = strconv.ParseInt(v, 10, 64)
			}
		}
	}
	return out
}

// restartPaths begins path selection anew for a new device, which has a new
// port and no session. A peer that was on a direct path may have restarted
// too: kept there, its data went to an address that is gone. It starts on the
// relay like the others, and pathLoop probes its address at once. The time of
// the last probe says nothing about the new port, and kept a peer from being
// probed for up to 90 seconds.
func (d *Daemon) restartPaths() {
	d.peersMu.Lock()
	defer d.peersMu.Unlock()
	for _, st := range d.peers {
		st.probe = !st.onRelay
		st.onRelay = true
		st.lastSwitch, st.lastDirectTry = time.Time{}, time.Time{}
	}
}

// pathSpread is added at random to the five seconds between two looks at the
// paths. Two devices started together would otherwise probe each other at the
// same moment every time, and two handshakes that cross end each other.
const pathSpread = time.Second

func pathWait() time.Duration { return 5*time.Second + spread(pathSpread) }

// pathLoop moves peers between direct endpoints and the relay.
func (d *Daemon) pathLoop(ctx context.Context) {
	// Those of restartPaths. The relay connects only now, so there is no
	// handshake on it that they could spoil.
	d.sendHeldProbes()
	for {
		waitContext(ctx, pathWait())
		if ctx.Err() != nil {
			return
		}
		if d.dev == nil {
			continue
		}
		if !d.selectPaths(d.stats(), time.Now()) {
			continue
		}
		d.refreshPaths()
		if d.probesHeld() {
			waitContext(ctx, relayHandshakeWait)
			if ctx.Err() != nil {
				return
			}
			d.sendHeldProbes()
		}
	}
}

// relayHandshakeWait is how long a probe is held for a peer without a
// session. Writing the configuration (applyMapLocked) has WireGuard send the
// handshake it could not send before, over the relay. A probe right behind it
// would replace it, so that its answer is refused, and is refused itself by
// the peer, which takes one initiation in 20 milliseconds: neither path would
// come up. A relay that takes longer than this loses the handshake as before,
// and one that is down does not keep the direct addresses from being tried.
const relayHandshakeWait = time.Second

// hasSession reports whether WireGuard still has keys to send to the peer
// with, so that it has no handshake waiting to be sent.
func hasSession(s *peerStats, now time.Time) bool {
	return s != nil && s.handshake > 0 && now.Unix()-s.handshake < int64(device.RejectAfterTime/time.Second)
}

// probesHeld reports whether applyMapLocked left a probe to be sent later.
func (d *Daemon) probesHeld() bool {
	d.peersMu.Lock()
	defer d.peersMu.Unlock()
	for _, st := range d.peers {
		if st.probe && st.onRelay && len(st.node.Endpoints) > 0 {
			return true
		}
	}
	return false
}

// sendHeldProbes sends the probes that waited for a handshake over the relay.
func (d *Daemon) sendHeldProbes() {
	d.applyMu.Lock()
	defer d.applyMu.Unlock()
	d.deviceMu.RLock()
	defer d.deviceMu.RUnlock()
	var held []directProbe
	d.peersMu.Lock()
	for pk, st := range d.peers {
		if !st.probe || !st.onRelay || len(st.node.Endpoints) == 0 {
			continue
		}
		st.probe = false
		if st.punching {
			continue // the punch probes the same addresses
		}
		raw, err := base64.StdEncoding.DecodeString(pk)
		if err != nil || len(raw) != len(device.NoisePublicKey{}) {
			continue
		}
		held = append(held, directProbe{key: device.NoisePublicKey(raw), to: slices.Clone(st.node.Endpoints)})
	}
	d.peersMu.Unlock()
	for _, probe := range held {
		d.probeDirect(probe)
	}
}

// relayLoop keeps the relay socket connected.
func (d *Daemon) relayLoop(ctx context.Context) {
	changes := d.networkChanges()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		cc := d.client()
		if d.dev == nil || cc == nil {
			waitContext(ctx, time.Second)
			continue
		}
		var r *controlclient.Relay
		var err error
		moved := untilChange(ctx, changes, func(ctx context.Context) { r, err = cc.DialRelay(ctx, d.state.PublicKey, d.bind.Inject) })
		if moved {
			// Dialled across a change of network. Whatever came of it
			// belongs to the old one.
			if r != nil {
				r.Close()
				<-r.Done()
			}
			continue
		}
		if err != nil {
			if errors.Is(err, controlclient.ErrForbidden) {
				d.setPaused(true)
				d.denyMap(&netmap.Map{})
				waitContext(ctx, 3*time.Second)
				continue
			}
			if errors.Is(err, controlclient.ErrUnauthorized) {
				d.rejoin(ctx, cc)
				continue
			}
			log.Printf("mnetd: relay dial failed: %v (retrying)", err)
			pause(ctx, changes, 3*time.Second+spread(retrySpread))
			continue
		}
		d.mu.Lock()
		d.relay = r
		d.mu.Unlock()
		d.bind.SetRelaySender(r.Send)
		log.Printf("mnetd: relay connected")
		select {
		case <-ctx.Done():
			r.Close()
			return
		case <-r.Done():
			d.bind.SetRelaySender(nil)
			pause(ctx, changes, 2*time.Second)
		case <-changes:
			// This connection was opened on the network the machine has
			// left. It would say nothing until its read window ran out;
			// close it and dial on the new network now.
			d.bind.SetRelaySender(nil)
			r.Close()
			<-r.Done()
		}
	}
}

// PeerStatuses renders the current peer table, including devices that may
// view this one but not the other way round. Status leaves those out.
func (d *Daemon) PeerStatuses() []PeerStatus {
	return renderPeerStatuses(d.currentMap(), d.stats(), time.Now())
}

// ReachedDirectly reports whether peers say that the peer at addr is reached
// without the relay. A peer that is not there, or has no path yet, is not.
func ReachedDirectly(peers []PeerStatus, addr net.Addr) bool {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || tcp == nil {
		return false
	}
	ip := tcp.IP.String()
	for _, p := range peers {
		if p.IPv4 == ip && p.Endpoint != "" && !p.Relay {
			return true
		}
	}
	return false
}

// Render evidence, not assumed reachability. A missing device/stat entry has
// no handshake age. Future timestamps after a wall-clock step cannot be called
// online. Invalid map keys were never usable WG peers and must not panic here.
func renderPeerStatuses(m *netmap.Map, stats map[string]*peerStats, now time.Time) []PeerStatus {
	var out []PeerStatus
	if m == nil {
		return out
	}
	for _, p := range m.Peers {
		raw, err := base64.StdEncoding.Strict().DecodeString(p.PubKey)
		if err != nil || len(raw) != 32 || base64.StdEncoding.EncodeToString(raw) != p.PubKey {
			continue
		}
		ps := PeerStatus{Name: p.Name, IPv4: p.IPv4, FQDN: p.FQDN(m.Network.Name), PubKeyShort: p.PubKey[:12] + "...", LastHandshake: -1, HandshakeState: "unavailable",
			OwnerID: p.OwnerID, OwnerName: p.OwnerName, DeviceName: p.DeviceName, Platform: p.Platform,
			DeviceID: p.DeviceID, YourAccess: p.YourAccess, TheirAccess: p.TheirAccess, AlwaysForMe: p.AlwaysForMe}
		if !p.LastSeen.IsZero() {
			ps.LastSeenMS = p.LastSeen.UnixMilli()
		}
		if s := stats[p.PubKey]; s != nil {
			ps.Endpoint = s.endpoint
			ps.Relay = strings.HasPrefix(s.endpoint, bind.RelayPrefix)
			ps.Rx, ps.Tx = s.rx, s.tx
			switch {
			case s.handshake <= 0:
				ps.HandshakeState = "never"
			case s.handshake > now.Unix():
				ps.HandshakeState = "clock-skew"
			default:
				ps.LastHandshake = now.Unix() - s.handshake
				ps.Online = ps.LastHandshake < 180
				ps.HandshakeState = "stale"
				if ps.Online {
					ps.HandshakeState = "recent"
				}
			}
		}
		out = append(out, ps)
	}
	return out
}

// firstContactWait is how long a new peer is left to complete its first
// handshake over the relay before a direct probe can replace it.
const firstContactWait = 6 * time.Second

// selectPaths opens a bounded 30-second direct-probe window, then backs
// off for 90 seconds. Authenticated relay traffic can roam the WG endpoint
// back while a probe is pending, so a healthy relay is not direct success.
//
// A peer on the relay keeps its data there during a window: each probe is
// one handshake sent to a direct address (probeDirect), and WireGuard moves
// the peer to that address only if it answers. So is a peer that WireGuard has
// moved to the relay itself, because its packets came from there: it may have
// restarted, and its old address leads nowhere. A peer on a direct path that
// has gone quiet is probed on that path, as before, and falls back to the
// relay when the window ends.
func (d *Daemon) selectPaths(stats map[string]*peerStats, now time.Time) bool {
	changed := false
	d.peersMu.Lock()
	defer d.peersMu.Unlock()
	for pk, st := range d.peers {
		s := stats[pk]
		healthy := s != nil && s.handshake > 0 && now.Unix()-s.handshake < 90
		direct := s != nil && s.endpoint != "" && !strings.HasPrefix(s.endpoint, bind.RelayPrefix)
		if healthy && direct {
			if st.onRelay {
				st.onRelay = false
				changed = true
			}
			continue
		}
		if len(st.node.Endpoints) == 0 {
			if !st.onRelay {
				st.onRelay = true
				st.lastSwitch = now
				changed = true
			}
			continue
		}
		if !st.onRelay && s != nil && strings.HasPrefix(s.endpoint, bind.RelayPrefix) {
			st.onRelay = true
			changed = true
		}
		if st.onRelay {
			// A new peer is first left to finish its first handshake over the
			// relay, which a probe's handshake would replace.
			if !st.seen.IsZero() && (s == nil || s.handshake <= 0) && now.Sub(st.seen) < firstContactWait {
				continue
			}
			elapsed := now.Sub(st.lastDirectTry)
			if st.lastDirectTry.IsZero() || elapsed > 90*time.Second {
				st.probe = true
				st.lastDirectTry = now
				st.lastSwitch = now
				changed = true
			} else if elapsed <= 30*time.Second && now.Sub(st.lastSwitch) >= 5*time.Second {
				st.cycle++
				st.probe = true
				st.lastSwitch = now
				changed = true
			}
			continue
		}
		elapsed := now.Sub(st.lastDirectTry)
		if st.lastDirectTry.IsZero() || elapsed > 90*time.Second {
			st.onRelay = false
			st.probe = true
			st.lastDirectTry = now
			st.lastSwitch = now
			changed = true
			continue
		}
		if elapsed <= 30*time.Second {
			if !st.onRelay && now.Sub(st.lastSwitch) >= 5*time.Second {
				st.cycle++
				st.probe = true
				st.lastSwitch = now
				changed = true
			}
		} else if !st.onRelay {
			st.onRelay = true
			st.lastSwitch = now
			changed = true
		}
	}
	return changed
}
