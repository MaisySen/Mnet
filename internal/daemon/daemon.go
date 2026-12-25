// Package daemon is the Mnet node engine: it owns the WireGuard device,
// keeps the network map applied, discovers endpoints, picks direct or
// relayed paths, and serves the CLI's local API.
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
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"

	"fintex.au/mnet/internal/bind"
	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/dns"
	"fintex.au/mnet/internal/ifacectl"
	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/meshfilter"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/portmap"
	"fintex.au/mnet/internal/sharing"
	"fintex.au/mnet/internal/stun"
)

// MTU fits WireGuard inside one ordinary internet frame.
const MTU = 1280

// Config starts a daemon.
type Config struct {
	StateDir string
	IfName   string // requested TUN name; platform default when empty
	Verbose  bool

	// TUN, when set, is used instead of creating one: mobile VPN APIs
	// hand us an already established tunnel device. The daemon takes
	// ownership and closes it on Down.
	TUN tun.Device
	// ManagedIface says the daemon configures the OS interface itself.
	// Mobile platforms configure it through their VPN APIs instead.
	ManagedIface bool
	// LocalDNS uses a narrow userspace endpoint rather than privileged OS port53.
	LocalDNS bool
}

// Daemon is the running node.
type Daemon struct {
	cfg         Config
	state       *State
	lifecycleMu sync.Mutex
	loops       sync.WaitGroup
	applyMu     sync.Mutex // serialize peer replacement and path refresh
	deviceMu    sync.RWMutex

	mu             sync.Mutex
	status         string // down, preparing, joining, waiting-approval, up, key-expired
	interfaceName  string // actual kernel TUN name; protected by mu
	closed         bool   // permanent disposal boundary; protected by mu
	stopGeneration uint64 // Down retires queued local Up workers; protected by mu

	// Test hooks that force the order of a local Up worker against Down;
	// nil outside tests. Scheduled runs in the worker before it does
	// anything, finished when it is done.
	testLocalUpScheduled func()
	testLocalUpFinished  func()
	// viewerRetry is how often the local API tries again to make the
	// read-only capability available while it is not; zero means a minute.
	viewerRetry time.Duration
	// testKeepViewer replaces the local API's read-only capability keeper
	// in tests; nil otherwise.
	testKeepViewer func(ctx context.Context, caps *localapi.Capabilities, interval time.Duration, logf func(string, ...any))
	// joinMu serializes join and rejoin: the control-plane identity
	// (node id, token, auth key, control client) swaps as one step,
	// never concurrently from two loops.
	joinMu   sync.Mutex
	dev      *device.Device
	tun      tun.Device
	bind     *bind.Bind
	cc       *controlclient.Client
	relay    *controlclient.Relay
	localDNS *dns.Tunnel
	dns      *dns.Server
	subnets  *ifacectl.SubnetRoutes
	serving  *ifacectl.Serving
	cancel   context.CancelFunc

	// meshAddr is the address the interface and DNS listener were given.
	// Protected by applyMu.
	meshAddr string

	// retry is the start that is still being attempted, if any.
	// Protected by mu. retryDelay replaces its backoff in tests.
	retry      *startRetry
	retryDelay func(failures int) time.Duration

	// net is the running start's network-change feed; nil while stopped.
	// netSettle and netWatch replace its settle time and its platform
	// source in tests.
	net       atomic.Pointer[netChanges]
	netSettle time.Duration
	netWatch  func(ctx context.Context, w *addressWatch, changed func())

	// rejoinDenied: this running node's own approval request was denied.
	// Protected by joinMu.
	rejoinDenied bool
	// removed: the control plane no longer knows this Multies-enrolled
	// device. Protected by mu; a new start clears it.
	removed bool
	// paused: the control plane answered 403 to the map or relay, as it does
	// while it cannot check Multies (contract L.7). Not a removal: the device
	// keeps its credential and asks again. Protected by mu.
	paused bool
	// stale: a workspace map ran out (valid_for_s) with no newer one, and
	// its peers were dropped until the next map. Protected by mu.
	stale bool
	// mapReceived and mapValid: when this run last had a map from control,
	// and how long that map may be used without a newer one (zero: for
	// ever). Protected by applyMu.
	mapReceived mapReceipt
	mapValid    time.Duration

	mapChanged  chan struct{} // wake local authorization-expiry guard
	lastMap     *netmap.Map
	approvalURL string
	dnsErr      string
	lastErr     string
	warning     string // about the running mesh, which goes on

	peersMu sync.Mutex
	peers   map[string]*peerTrack

	// sharing is this device's Always allow list, its reports and what its
	// owner lowered here. Nil only in tests.
	sharing *sharing.Host
	// workspace: a map said this is a workspace network. Protected by mu; it
	// stays until the device leaves.
	workspace bool
	// filter decides what of the mesh reaches this device (access.go).
	// guardMu orders changes of its rules; guardSelf is the mesh address the
	// last map gave, protected by guardMu.
	filter    atomic.Pointer[meshfilter.Tunnel]
	guardMu   sync.Mutex
	guardSelf netip.Addr
	// answeredAt is when, by bootclock.Running, the server last answered the
	// map poll and its answer was in force; answered, that it has in this
	// run. Protected by mu. ask makes the poll ask at once.
	answeredAt time.Duration
	answered   bool
	dnsAgain   chan struct{} // the DNS listener did not start: see dnsLoop
	ask        chan struct{}
	forcing    bool      // such a poll is wanted or on its way
	forcedAt   time.Time // when the last one was begun
	// doubtUntil is when, by bootclock.Running, the last doubt of a session
	// is over; 0 once the server has answered. Protected by mu.
	doubtUntil time.Duration
	// ownPrefixes lists this device's interface addresses; tests replace it.
	ownPrefixes func() ([]net.Addr, error)
	// stopSharing ends this node's part in sharing.
	stopSharing func()

	// localAddrs is this device's own list of its addresses, given by the
	// phone app (SetLocalAddresses). Nil until the app gives one; the
	// operating system's interface list is read instead. interfaceAddrs
	// replaces that list in tests.
	localAddrs     atomic.Pointer[[]string]
	interfaceAddrs func() ([]string, error)
	// listen replaces how the WireGuard bind opens its sockets; tests put
	// NAT stand-ins there. Nil outside tests.
	listen bind.ListenFunc
	// portmap asks the router to forward the WireGuard port (portmap.go):
	// nil for the system's gateways, which tests never ask. mapped is the
	// router's forwarded address while a mapping is held; rediscover makes
	// the endpoint loop report at once.
	portmap    *portmap.Client
	mapped     atomic.Pointer[netip.AddrPort]
	rediscover chan struct{}
	// lan holds the /64 of each of this device's unique local IPv6
	// addresses, as the last discovery round found them: a peer's unique
	// local address is tried only inside one of them.
	lan atomic.Pointer[[]netip.Prefix]

	// STUN bookkeeping: the public endpoint the last round found over IPv4,
	// and over IPv6.
	stunMu      sync.Mutex
	stunTx      map[stun.TxID]time.Time
	stunResult  string
	stunResult6 string
	// endpoints paces endpoint reports. Only the endpoint loop uses it.
	endpoints endpointReports
}

// New makes a stopped daemon.
func New(cfg Config) (*Daemon, error) {
	if cfg.IfName == "" {
		cfg.IfName = DefaultInterfaceName()
	}
	if cfg.ManagedIface {
		if err := validateManagedInterface(cfg.IfName, runtime.GOOS); err != nil {
			return nil, err
		}
	}
	st, err := LoadState(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	d := &Daemon{
		cfg:        cfg,
		state:      st,
		status:     "down",
		mapChanged: make(chan struct{}, 1),
		stunTx:     map[stun.TxID]time.Time{},
		peers:      map[string]*peerTrack{},
		sharing:    OpenSharing(cfg.StateDir),
		ask:        make(chan struct{}, 1),
		dnsAgain:   make(chan struct{}, 1),
		rediscover: make(chan struct{}, 1),
	}
	d.stopSharing = d.sharing.OnChange(d.reguard)
	return d, nil
}

// State returns the current persisted state.
func (d *Daemon) State() State {
	d.mu.Lock()
	defer d.mu.Unlock()
	snapshot := *d.state
	snapshot.AdvertiseRoutes = append([]string(nil), d.state.AdvertiseRoutes...)
	return snapshot
}

// SetRouting configures exit-node and subnet-routing roles. advertiseExit
// offers this node as an exit node, routes are subnet CIDRs it serves,
// useExit is a peer name or mesh IP to send internet traffic through.
// Persists; takes effect on the next Up.
func (d *Daemon) SetRouting(advertiseExit bool, routes []string, useExit string) error {
	return d.setRouting(advertiseExit, routes, useExit, false)
}

// RequestRouting is SetRouting for roles a person asks for with a start
// (mnetd flags, a local API Up). Roles that Up would refuse are refused here
// and not saved: a saved unsupported role fails every later start until it
// is reset, for something the person asked for once and never got.
func (d *Daemon) RequestRouting(advertiseExit bool, routes []string, useExit string) error {
	return d.setRouting(advertiseExit, routes, useExit, true)
}

func (d *Daemon) setRouting(advertiseExit bool, routes []string, useExit string, startable bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return fmt.Errorf("node is closed")
	}
	if d.status != "down" {
		return fmt.Errorf("routing changes apply while down; node is %s", d.status)
	}
	if startable && d.unsupportedRouting(advertiseExit, routes, useExit) {
		return errors.New(unsupportedRoutingText + "; the requested routing roles were not saved, start without them for mesh-only mode")
	}
	previousExit, previousRoutes, previousUse := d.state.ExitNode, d.state.AdvertiseRoutes, d.state.UseExitNode
	d.state.ExitNode = advertiseExit
	d.state.AdvertiseRoutes = append([]string(nil), routes...)
	d.state.UseExitNode = useExit
	if err := d.state.Save(d.cfg.StateDir); err != nil {
		d.state.ExitNode, d.state.AdvertiseRoutes, d.state.UseExitNode = previousExit, previousRoutes, previousUse
		return err
	}
	return nil
}

const unsupportedRoutingText = "exit routing and non-Linux/mobile subnet serving are not supported (managed Linux serves private IPv4 subnets only)"

// unsupportedRouting is the one rule for roles this build cannot start with.
func (d *Daemon) unsupportedRouting(advertiseExit bool, routes []string, useExit string) bool {
	return useExit != "" || advertiseExit || (len(routes) > 0 && (!d.cfg.ManagedIface || runtime.GOOS != "linux"))
}

// checkStartupRoutingLocked rejects unsupported roles before enrollment or
// host changes. The caller holds d.mu. Only roles saved by an earlier
// version or by SetRouting reach it, so it names the way to clear them.
func (d *Daemon) checkStartupRoutingLocked() error {
	if d.unsupportedRouting(d.state.ExitNode, d.state.AdvertiseRoutes, d.state.UseExitNode) {
		return errors.New(unsupportedRoutingText + "; the saved routing roles ask for them, clear them with `mnet up --reset-routing` (in the mobile app, clear the exit node) to start in mesh-only mode")
	}
	return nil
}

// alreadyStartedError refuses Up because an earlier attempt owns the node.
type alreadyStartedError struct{ status string }

func (e alreadyStartedError) Error() string { return "already " + e.status }

// Up brings the mesh up. server, network and authKey are only needed on the
// first join; after that the saved state is enough.
func (d *Daemon) Up(server, network, nodeName, authKey string) error {
	d.lifecycleMu.Lock()
	defer d.lifecycleMu.Unlock()
	return d.upLocked(server, network, nodeName, authKey, nil)
}

// upLocked requires lifecycleMu. A local worker must still belong to the
// generation it acknowledged; direct callers do not supply a generation.
func (d *Daemon) upLocked(server, network, nodeName, authKey string, generation *uint64) (err error) {
	d.mu.Lock()
	if generation != nil && *generation != d.stopGeneration {
		d.mu.Unlock()
		return nil
	}
	if d.closed {
		d.mu.Unlock()
		return fmt.Errorf("node is closed")
	}
	if d.status != "down" {
		started := alreadyStartedError{status: d.status}
		d.mu.Unlock()
		return started
	}
	// Publish cancellation with startup admission, before disk or control I/O.
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	defer func() {
		if err != nil {
			cancel()
		}
	}()
	d.status = "joining"
	d.dnsErr = ""
	d.warning = ""
	d.lastErr = "" // start a new attempt; keep any errors raised during it
	routingErr := d.checkStartupRoutingLocked()
	d.mu.Unlock()

	if routingErr != nil {
		d.setDown()
		return routingErr
	}
	// A failed teardown remains owned. Never overwrite its retry handle.
	if d.serving != nil {
		if err := d.serving.Close(); err != nil {
			d.setDown()
			return fmt.Errorf("retry serving cleanup: %w", err)
		}
		d.serving = nil
	}
	// Status can poll during asynchronous startup. Publish identity/config
	// writes under the same lock its snapshot uses.
	if err := func() error {
		d.mu.Lock()
		defer d.mu.Unlock()
		if err := d.state.validateJoinTarget(server, network); err != nil {
			return err
		}
		if err := d.state.EnsureKey(d.cfg.StateDir); err != nil {
			return err
		}
		previousServer, previousNetwork, previousName := d.state.Server, d.state.Network, d.state.NodeName
		published := false
		defer func() {
			if !published {
				d.state.Server, d.state.Network, d.state.NodeName = previousServer, previousNetwork, previousName
			}
		}()
		if server != "" {
			d.state.Server = CurrentServer(server)
		}
		if network != "" {
			d.state.Network = network
		}
		if nodeName != "" {
			d.state.NodeName = nodeName
		}
		if d.state.Server == "" || d.state.Network == "" {
			return fmt.Errorf("need an invite link (or --server and --network) for the first join")
		}
		if d.state.NodeName == "" {
			host, _ := os.Hostname()
			d.state.NodeName = defaultJoinName(host)
		}
		// Also repairs a name saved by an earlier attempt that was refused.
		d.state.NodeName = joinName(d.state.NodeName)
		if err := d.state.Save(d.cfg.StateDir); err != nil {
			return err
		}

		published = true

		return nil
	}(); err != nil {
		d.setDown()
		return err
	}

	if err := d.join(ctx, authKey); err != nil {
		d.setDown()
		cancel()
		return err
	}

	d.cc = &controlclient.Client{
		Base:   d.state.Server,
		NodeID: d.state.NodeID,
		Token:  d.state.NodeToken,
	}

	if err := d.startDevice(); err != nil {
		// A device that was created but not configured or brought up is
		// already closed. Do not leave it installed behind a down status.
		d.stopDevice()
		d.setDown()
		cancel()
		return err
	}

	// First map before the interface gets its address.
	sent := bootclock.Running()
	m, err := d.cc.WaitMap(ctx, 0)
	if err != nil {
		d.stopDevice()
		d.setDown()
		cancel()
		return d.pausedOr(err)
	}
	d.mu.Lock()
	d.lastMap = m
	d.mu.Unlock()
	d.noteMap(m)
	d.observe(m)
	var sizeErr *ifacectl.PacketSizeError // the mesh starts without it, and says so
	if d.cfg.ManagedIface {
		if err := ifacectl.Configure(d.actualInterfaceName(), m.Self.IPv4, MTU); err != nil && !errors.As(err, &sizeErr) {
			d.stopDevice()
			d.setDown()
			cancel()
			return fmt.Errorf("configure interface: %w (need root or admin?)", err)
		}
		d.warnSize(sizeErr)
		d.applyMu.Lock()
		d.meshAddr = m.Self.IPv4
		d.applyMu.Unlock()
	}
	if d.cfg.ManagedIface && runtime.GOOS == "linux" {
		d.subnets = ifacectl.NewSubnetRoutes(d.cfg.IfName)
		if d.subnets == nil {
			d.stopDevice()
			d.setDown()
			cancel()
			return fmt.Errorf("initialize subnet route owner")
		}
	}
	if d.state.ExitNode || len(d.state.AdvertiseRoutes) > 0 {
		var servingErr error
		if d.state.ExitNode || !d.cfg.ManagedIface {
			servingErr = fmt.Errorf("automatic exit/mobile serving is not supported")
		} else {
			d.serving, servingErr = ifacectl.NewServing(d.cfg.IfName)
			if servingErr == nil {
				servingErr = d.serving.Start(d.state.AdvertiseRoutes)
			}
		}
		if servingErr != nil {
			d.stopDevice()
			d.setDown()
			cancel()
			return fmt.Errorf("subnet serving setup: %w", servingErr)
		}
	}
	d.applyMap(m)
	d.noteAnswered(sent)

	// DNS listener readiness is separate from a locally active tunnel. Mobile
	// installs this address as its resolver and must stop if it is unavailable.
	if d.cfg.ManagedIface && d.localDNS == nil {
		d.applyMu.Lock()
		if err := d.listenDNSLocked(m.Self.IPv4); err != nil {
			log.Printf("mnetd: private DNS listener not started; trying again, details stay in local status")
		} else {
			d.dns.Update(m)
		}
		d.applyMu.Unlock()
	} else {
		d.startOtherDNS(m)
	}

	d.mu.Lock()
	d.status = "up"
	if m.Self.KeyExpired() {
		d.status = "key-expired"
	}
	d.mu.Unlock()

	for _, loop := range append(d.watchNetworkChanges(), d.mapLoop, d.endpointLoop, d.pathLoop, d.relayLoop, d.expiryLoop, d.trustLoop, d.dnsLoop, d.portmapLoop) {
		d.loops.Add(1)
		go func(f func(context.Context)) { defer d.loops.Done(); f(ctx) }(loop)
	}
	return nil
}

// startOtherDNS starts the DNS listener of a node that has no interface of
// its own making: in the tunnel for a phone, once and for good.
func (d *Daemon) startOtherDNS(m *netmap.Map) {
	dnsAddress := m.Self.IPv4
	if d.localDNS != nil {
		dnsAddress = dns.LocalIPv4
	}
	dnsSrv, dnsErr := dns.New(dnsAddress)
	if dnsErr == nil {
		dnsSrv.Update(m)
		if d.localDNS != nil {
			dnsErr = d.localDNS.StartDNS(dnsSrv, MTU)
		} else {
			dnsErr = dnsSrv.Start()
		}
	}
	if dnsErr == nil {
		d.applyMu.Lock()
		d.dns = dnsSrv
		d.applyMu.Unlock()
		return
	}
	if dnsSrv != nil {
		dnsSrv.Close()
	}
	d.mu.Lock()
	d.dnsErr = dnsErr.Error()
	d.mu.Unlock()
	log.Printf("mnetd: private DNS listener unavailable; details stay in local status")
}

// watchNetworkChanges installs this start's network-change feed and returns
// the loops that drive it. The other loops subscribe when they start.
func (d *Daemon) watchNetworkChanges() []func(context.Context) {
	settle, watch := d.netSettle, d.netWatch
	if settle == 0 {
		settle = networkSettle
	}
	if watch == nil {
		watch = watchNetwork
	}
	changes := newNetChanges(settle)
	addresses := &addressWatch{read: func() ([]string, error) {
		meshIP := ""
		if m := d.currentMap(); m != nil {
			meshIP = m.Self.IPv4
		}
		return underlayAddresses(meshIP)
	}}
	changes.before = func() {
		log.Printf("mnetd: network changed; reconnecting to the control plane and the relay")
		// The addresses as they are now are the ones recovered onto: the
		// daemon's own later look must not report this change again.
		addresses.rebase()
		// Before any loop asks again: kept connections to the control
		// plane were opened from the old address.
		if cc := d.client(); cc != nil {
			cc.ResetConnections()
		}
	}
	d.net.Store(changes)
	return []func(context.Context){
		changes.run,
		func(ctx context.Context) { watch(ctx, addresses, changes.signal) },
	}
}

// approvalPoll is how often a device waiting for approval asks for the answer.
var approvalPoll = 3 * time.Second

// rejoinPause is the wait after a re-join that failed.
var rejoinPause = func(err error) time.Duration { return askedWait(err, 10*time.Second) }

// controlWaitCap bounds a wait the control plane asks for with Retry-After.
// The header comes from the network and must not park a device for a day.
const controlWaitCap = 10 * time.Minute

// askedWait is the caller's own wait, or the longer one the control plane
// asked for with the reply that produced err, up to controlWaitCap.
func askedWait(err error, own time.Duration) time.Duration {
	asked := controlclient.RetryAfter(err)
	if asked > controlWaitCap {
		asked = controlWaitCap
	}
	if asked > own {
		return asked
	}
	return own
}

// rejoinError prefixes a failed re-join in status until one succeeds.
const rejoinError = "rejoin: "

// errApprovalDenied ends an approval wait whose pending request no longer exists.
var errApprovalDenied = errors.New("approval request was denied or removed on the control plane; start again to submit a new request")

// ErrPaused is a Multies-enrolled device the control plane refuses for now
// (403), as it does while it cannot check Multies (contract L.7). The device
// is not removed: it keeps its credential and starts again later.
var ErrPaused = errors.New("this device is paused while its workspace cannot be checked; it starts again by itself")

// pausedOr wraps a refused first map of a Multies device as ErrPaused.
func (d *Daemon) pausedOr(err error) error {
	d.mu.Lock()
	multies := d.state.Enrollment == EnrollmentMulties
	d.mu.Unlock()
	if multies && errors.Is(err, controlclient.ErrForbidden) {
		d.setPaused(true)
		return fmt.Errorf("first map: %w: %w", ErrPaused, err)
	}
	return fmt.Errorf("first map: %w", err)
}

// ErrRemoved is a Multies-enrolled device whose credential the control plane
// no longer knows: it was removed, or the server lost its state. The device
// does not ask to join again by itself; a new Multies enrollment is needed.
var ErrRemoved = errors.New("this device was removed from its workspace network; join again through Multies")

// join registers and waits for approval when needed.
// postJoin sends one join request.
func (d *Daemon) postJoin(ctx context.Context, authKey string) (*netmap.JoinResponse, error) {
	cc := &controlclient.Client{Base: d.state.Server, NodeID: d.state.NodeID, Token: d.state.NodeToken}
	return cc.Join(ctx, netmap.JoinRequest{
		Network:  d.state.Network,
		Name:     d.state.NodeName,
		PubKey:   d.state.PublicKey,
		AuthKey:  authKey,
		ExitNode: d.state.ExitNode,
		Routes:   d.state.AdvertiseRoutes,
	})
}

func (d *Daemon) join(ctx context.Context, authKey string) error {
	d.joinMu.Lock()
	defer d.joinMu.Unlock()
	d.rejoinDenied = false // a new start may ask for approval again
	d.mu.Lock()
	d.removed = false
	d.paused = false
	multies := d.state.Enrollment == EnrollmentMulties
	d.mu.Unlock()
	if multies {
		return d.checkMultiesLocked(ctx)
	}
	return d.joinLocked(ctx, authKey)
}

// checkMultiesLocked starts a Multies-enrolled device with joinMu held. Its
// credential came approved from the enrollment, so it is checked, never
// posted as a new join: a keyless join for a removed device would only file
// an approval request nobody asked for.
func (d *Daemon) checkMultiesLocked(ctx context.Context) error {
	d.mu.Lock()
	server, nodeID, token := d.state.Server, d.state.NodeID, d.state.NodeToken
	d.mu.Unlock()
	st, err := (&controlclient.Client{Base: server}).JoinStatus(ctx, nodeID, token)
	// A control server that is asleep answers 503 or not at all for about a
	// minute while it starts. Only an answer about this device decides.
	for controlclient.Unreachable(err) && ctx.Err() == nil {
		waitContext(ctx, askedWait(err, 3*time.Second))
		if ctx.Err() != nil {
			break
		}
		st, err = (&controlclient.Client{Base: server}).JoinStatus(ctx, nodeID, token)
	}
	if errors.Is(err, controlclient.ErrUnauthorized) || (err == nil && !st.Approved) {
		d.markRemoved()
		return fmt.Errorf("join: %w", ErrRemoved)
	}
	if err != nil {
		return fmt.Errorf("join: %w", err)
	}
	d.mu.Lock()
	d.cc = &controlclient.Client{Base: server, NodeID: nodeID, Token: token}
	d.mu.Unlock()
	return nil
}

// setPaused records whether the control plane is refusing this device for
// now, for Status.
func (d *Daemon) setPaused(on bool) {
	d.mu.Lock()
	d.paused = on
	d.mu.Unlock()
}

// markRemoved records that the control plane no longer knows this
// Multies-enrolled device, for Status.
func (d *Daemon) markRemoved() {
	d.mu.Lock()
	d.removed = true
	d.mu.Unlock()
}

// joinLocked joins with joinMu already held (rejoin's path).
func (d *Daemon) joinLocked(ctx context.Context, authKey string) error {
	resp, err := d.postJoin(ctx, authKey)
	if errors.Is(err, controlclient.ErrUnauthorized) && d.replaceUnenrolledKey() {
		// The control plane holds a device with this device's key and wants
		// the credential it issued for it. This device has none: an earlier
		// join reached the server and its answer was lost on the way back.
		// That key pair can never be used again, so join as a new device.
		log.Printf("mnetd: the control plane already holds this device's key from a join whose answer never arrived; joining again with a new key")
		resp, err = d.postJoin(ctx, authKey)
	}
	if err != nil && authKey != "" && d.state.NodeID != "" {
		// One-time auth keys are consumed by the first join (Prepare on
		// mobile), so the re-join in Up comes back 403. A node the
		// control plane still knows re-joins fine without a key: the
		// server verifies the saved node credential before preserving identity.
		log.Printf("mnetd: keyed join failed (%v); retrying as known node", err)
		resp, err = d.postJoin(ctx, "")
	}
	if err != nil {
		return fmt.Errorf("join: %w", err)
	}
	d.clearErr(rejoinError) // the request was accepted; approval may still follow
	d.mu.Lock()
	d.state.NodeID = resp.NodeID
	d.state.NodeToken = resp.NodeToken
	if authKey != "" {
		d.state.AuthKey = authKey
	}
	if err := d.state.Save(d.cfg.StateDir); err != nil {
		d.mu.Unlock()
		return fmt.Errorf("enrollment accepted but saving its credential failed; fix local state storage and retry before restarting: %w", err)
	}
	d.cc = &controlclient.Client{
		Base:   d.state.Server,
		NodeID: d.state.NodeID,
		Token:  d.state.NodeToken,
	}
	d.mu.Unlock()
	if resp.Approved {
		return nil
	}
	d.mu.Lock()
	d.status = "waiting-approval"
	d.approvalURL = resp.ApprovalURL
	d.mu.Unlock()
	log.Printf("mnetd: waiting for approval; open the approval URL from local status")
	pause := approvalPoll
	for {
		waitContext(ctx, pause)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pause = approvalPoll
		// An invite-joined device may meet a control server from before the
		// header form; that one is asked once more the old way.
		st, err := (&controlclient.Client{Base: d.state.Server}).InviteJoinStatus(ctx, resp.NodeID, resp.NodeToken)
		if errors.Is(err, controlclient.ErrUnauthorized) {
			// Deny deletes the pending request: its link is dead and no later
			// poll can succeed. Transient failures below keep waiting.
			d.mu.Lock()
			d.approvalURL = ""
			d.mu.Unlock()
			return errApprovalDenied
		}
		if err != nil {
			// A poll the control plane deferred names its own wait.
			pause = askedWait(err, approvalPoll)
			continue
		}
		if st.Approved {
			return nil
		}
	}
}

// replaceUnenrolledKey gives a device that holds no control-plane credential
// a new key pair, and reports whether it did. Nothing was ever issued for
// the old pair to this device, so nothing is lost with it. An enrolled
// device keeps its pair: its credential belongs to that key.
func (d *Daemon) replaceUnenrolledKey() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state.NodeID != "" || d.state.NodeToken != "" || d.state.PrivateKey == "" {
		return false
	}
	private, public := d.state.PrivateKey, d.state.PublicKey
	d.state.PrivateKey, d.state.PublicKey = "", ""
	if err := d.state.EnsureKey(d.cfg.StateDir); err != nil {
		d.state.PrivateKey, d.state.PublicKey = private, public
		return false
	}
	return true
}

// client returns the current control-plane client. join swaps it
// under d.mu, so the loops must read it the same way.
func (d *Daemon) client() *controlclient.Client {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cc
}

// rejoin registers the node again after the control plane stopped
// authorizing it: forgotten (state wipe on the server, deleted node) or
// expired. A saved auth key renews by itself. Without one, the saved node
// credential still submits a fresh approval request, which is the only way an
// expired dashboard-approved device can be approved again.
//
// refused is the client whose request was turned away. The map poll and the
// relay connection each notice the same loss; the loop that arrives after
// the other already replaced that client has nothing left to answer, and
// must not withdraw the map the replacement identity was given.
func (d *Daemon) rejoin(ctx context.Context, refused *controlclient.Client) {
	d.joinMu.Lock()
	defer d.joinMu.Unlock()
	if d.client() != refused {
		return
	}
	// Revocation must stop existing dataplane authorization before waiting
	// for a fresh join/approval.
	d.denyMap(&netmap.Map{})
	d.mu.Lock()
	multies := d.state.Enrollment == EnrollmentMulties
	d.mu.Unlock()
	if multies {
		// Only Multies can bring this device back. Say so once and wait;
		// the app stops the connection when it reads it.
		d.markRemoved()
		d.setErr(fmt.Errorf(rejoinError+"%w", ErrRemoved))
		waitContext(ctx, 30*time.Second)
		return
	}
	if d.rejoinDenied {
		// The request this running node submitted was denied. Do not submit
		// another on every unauthorized poll; the next Up starts over.
		waitContext(ctx, 30*time.Second)
		return
	}
	log.Printf("mnetd: control plane no longer authorizes this node; re-joining")
	// Keep the credential for an expired but still-known identity.
	// A deleted identity can enroll anew using the saved valid auth key.
	if err := d.joinLocked(ctx, d.state.AuthKey); err != nil {
		if errors.Is(err, errApprovalDenied) {
			d.rejoinDenied = true
			d.setErr(fmt.Errorf(rejoinError+"%w", err))
			return
		}
		if ctx.Err() != nil {
			return // Down canceled the re-join; that is not a failure to show
		}
		// The node is running without authorization. Say why it cannot get
		// it back; the control plane's reason names what the user can do.
		d.setErr(fmt.Errorf(rejoinError+"%w", err))
		waitContext(ctx, rejoinPause(err))
	}
}

// clearErr stops showing a recurring operation's own earlier failure once it
// recovered. Any other operation's error stays.
func (d *Daemon) clearErr(prefix string) {
	d.mu.Lock()
	if strings.HasPrefix(d.lastErr, prefix) {
		d.lastErr = ""
	}
	d.mu.Unlock()
}

func (d *Daemon) startDevice() error {
	started := false
	defer func() {
		if !started {
			d.mu.Lock()
			d.interfaceName = ""
			d.mu.Unlock()
		}
	}()
	priv, err := base64DecodeKey(d.state.PrivateKey)
	if err != nil {
		return err
	}
	t := d.cfg.TUN
	d.cfg.TUN = nil // ownership moves from pending slot into this device attempt
	if t == nil {
		var err error
		t, err = tun.CreateTUN(d.cfg.IfName, MTU)
		if err != nil {
			return fmt.Errorf("create tun: %w (need root or admin, and wintun.dll on Windows)", err)
		}
	}
	if d.cfg.ManagedIface {
		name, err := kernelInterfaceName(t, d.cfg.IfName, runtime.GOOS)
		if err != nil {
			t.Close()
			return err
		}
		d.mu.Lock()
		d.interfaceName = name
		d.mu.Unlock()
	}
	if d.cfg.LocalDNS {
		wrapped := dns.NewTunnel(t)
		d.localDNS = wrapped
		t = wrapped
	}
	// Outside the resolver, whose answers stay between it and this device.
	filter := meshfilter.New(t)
	t = filter
	b := bind.New()
	if d.listen != nil {
		b.SetListen(d.listen)
	}
	level := device.LogLevelError
	if d.cfg.Verbose {
		level = device.LogLevelVerbose
	}
	logger := device.NewLogger(level, "mnetd: ")
	dev := device.NewDevice(t, b, logger)
	d.deviceMu.Lock()
	d.tun, d.bind, d.dev = t, b, dev
	d.deviceMu.Unlock()
	d.filter.Store(filter)
	d.restartPaths()
	// A workspace device is closed until its first map says who may come in.
	d.guard(nil)

	b.SetStunHandler(d.onStun)

	conf := "private_key=" + hex.EncodeToString(priv) + "\nlisten_port=0\n"
	if err := dev.IpcSetOperation(bytes.NewBufferString(conf)); err != nil {
		dev.Close()
		return fmt.Errorf("configure device: %w", err)
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		return fmt.Errorf("device up: %w", err)
	}
	started = true
	return nil
}

func (d *Daemon) stopDevice() {
	if pending := d.cfg.TUN; pending != nil {
		d.cfg.TUN = nil
		_ = pending.Close()
	}
	defer func() { d.mu.Lock(); d.interfaceName = ""; d.mu.Unlock() }()
	d.applyMu.Lock()
	defer d.applyMu.Unlock()
	if d.serving != nil {
		if err := d.serving.Close(); err != nil {
			d.setErr(fmt.Errorf("serving cleanup: %w", err))
		} else {
			d.serving = nil
		}
	}
	if d.subnets != nil {
		if err := d.subnets.Close(); err != nil {
			d.setErr(fmt.Errorf("subnet cleanup: %w", err))
		}
		d.subnets = nil
	}
	d.deviceMu.Lock()
	defer d.deviceMu.Unlock()
	if d.dev != nil {
		d.dev.Close()
		d.dev = nil
	}
	// The device owned and closed both; the next start installs its own.
	d.tun, d.bind = nil, nil
	if d.dns != nil {
		d.dns.Close()
		d.dns = nil
	}
	d.meshAddr = ""
	d.localDNS = nil
	d.filter.Store(nil)
}

// Close permanently disposes this node. Unlike Down, later Prepare, Up and
// tunnel injection cannot revive it. Mark first so a concurrent startup either
// sees closed before publishing cancellation or is canceled by Down.
func (d *Daemon) Close() {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	d.Down()
	if d.stopSharing != nil {
		d.stopSharing()
	}
}

// Down tears the mesh down.
func (d *Daemon) Down() {
	d.retire()
	d.lifecycleMu.Lock()
	defer d.lifecycleMu.Unlock()
	d.stopLocked()
}

// retire ends every start that is queued, running or waiting to be tried
// again, without waiting for it. The caller takes lifecycleMu next.
func (d *Daemon) retire() {
	d.mu.Lock()
	d.stopGeneration++
	d.endStartRetryLocked()
	cancel := d.cancel
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// stopLocked stops the running mesh. Requires lifecycleMu, after retire.
func (d *Daemon) stopLocked() {
	// Up may have published its cancellation function after retire read it.
	d.mu.Lock()
	cancel := d.cancel
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	d.loops.Wait()
	d.net.Store(nil)
	d.stopDevice()
	d.setDown()
}

func (d *Daemon) setDown() {
	d.sharing.Suspend()
	d.mu.Lock()
	d.status = "down"
	d.answered = false
	d.cancel = nil
	d.approvalURL = ""
	d.mu.Unlock()
}

// warnSize has the status say what is wrong with the packet size, or with nil
// that nothing is. It is no error of the start: the device is on its network.
func (d *Daemon) warnSize(err *ifacectl.PacketSizeError) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.warning = ""
	if err != nil {
		d.warning = err.Error()
		log.Printf("mnetd: %v", err)
	}
}

func (d *Daemon) setErr(err error) {
	d.mu.Lock()
	d.lastErr = err.Error()
	d.mu.Unlock()
	log.Printf("mnetd: %v", err)
}

func base64DecodeKey(s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != 32 {
		return nil, fmt.Errorf("bad stored key")
	}
	return b, nil
}

func waitContext(ctx context.Context, duration time.Duration) {
	t := time.NewTimer(duration)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
func (d *Daemon) currentMap() *netmap.Map {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastMap
}
