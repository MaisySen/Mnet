package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/version"
)

// Status is the CLI's view of the daemon.
type Status struct {
	DNSPackets  map[string]bool `json:"dns_packets,omitempty"`
	DNSFailure  string          `json:"dns_failure,omitempty"` // fixed non-secret failure category
	DNSError    string          `json:"dns_error,omitempty"`
	DNSReady    bool            `json:"dns_ready"`           // both listeners active, not end-to-end traffic proof
	Interface   string          `json:"interface,omitempty"` // actual managed kernel device, not requested alias
	Status      string          `json:"status"`              // down, preparing, joining, waiting-approval, up, key-expired
	Version     string          `json:"version"`
	Server      string          `json:"server,omitempty"`
	Network     string          `json:"network,omitempty"`
	NodeName    string          `json:"node_name,omitempty"`
	IPv4        string          `json:"ipv4,omitempty"`
	PublicKey   string          `json:"public_key,omitempty"`
	ApprovalURL string          `json:"approval_url,omitempty"`
	// ApprovalHidden: there is an approval link, left out because this
	// status was read with the read-only capability.
	ApprovalHidden bool   `json:"approval_hidden,omitempty"`
	LastError      string `json:"last_error,omitempty"`
	// Warning is about a mesh that runs all the same.
	Warning    string      `json:"warning,omitempty"`
	StartRetry *StartRetry `json:"start_retry,omitempty"` // a failed start that will be tried again
	// Peers leaves out, in a workspace network, devices this one may do
	// nothing with. Seen are devices it may know about but not open.
	Peers []PeerStatus `json:"peers,omitempty"`
	Seen  []SeenStatus `json:"seen,omitempty"`
	// WorkspaceName is the Multies workspace this device's network belongs
	// to, empty for a network joined with an invite.
	WorkspaceName string `json:"workspace_name,omitempty"`
	// Self is who this device is, as the network map names it.
	Self *SelfStatus `json:"self,omitempty"`
	// Removed: this Multies-enrolled device is no longer known to the
	// control plane. It will not rejoin by itself (ErrRemoved).
	Removed bool `json:"removed,omitempty"`
	// Paused: the control plane refuses this device for now (403), as it
	// does while it cannot check Multies. The device keeps its place.
	Paused bool `json:"paused,omitempty"`
}

// SeenStatus is a device this one may know about but not open.
type SeenStatus struct {
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	OwnerID    string `json:"owner_id"`
	OwnerName  string `json:"owner_name"`
	Platform   string `json:"platform"`
	Online     bool   `json:"online"`
	LastSeenMS int64  `json:"last_seen_ms"`
	YourAccess string `json:"your_access"`
}

// SelfStatus is this device as the network map names it.
type SelfStatus struct {
	OwnerID    string `json:"owner_id,omitempty"`
	OwnerName  string `json:"owner_name,omitempty"`
	DeviceName string `json:"device_name,omitempty"`
	Platform   string `json:"platform,omitempty"`
}

// StartRetry describes the pending retry of a start (mnetd -up or mnet up)
// that failed because the control plane was not reached or could not serve
// it yet. LastError holds why.
type StartRetry struct {
	Attempt int   `json:"attempt"` // number of the attempt that runs next; the first retry is 2
	InSec   int64 `json:"in_sec"`  // whole seconds until it starts, rounded up; 0 when due
}

// Status renders current state.
func (d *Daemon) Status() *Status {
	// Map/expiry application publishes device authorization then status under
	// applyMu. Take the same barrier before snapshotting, not after, or a reader
	// can wait for completed removal yet return its earlier cached up state.
	d.applyMu.Lock()
	d.mu.Lock()
	st := &Status{
		Status:      d.status,
		Interface:   d.interfaceName,
		Version:     version.Version,
		Server:      d.state.Server,
		Network:     d.state.Network,
		NodeName:    d.state.NodeName,
		PublicKey:   d.state.PublicKey,
		ApprovalURL: d.approvalURL,
		LastError:   d.lastErr,
		DNSError:    d.dnsErr,
		DNSFailure:  dnsFailureCategory(d.dnsErr),
	}
	if d.status != "down" {
		st.Warning = d.warning
	}
	if r := d.retry; r != nil && r.failures > 0 && d.status == "down" {
		// Rounded up: "in 0s" means due, not most of a second away.
		wait := (time.Until(r.next) + time.Second - 1) / time.Second
		st.StartRetry = &StartRetry{Attempt: r.failures + 1, InSec: max(0, int64(wait))}
	}
	snapshotMap := d.lastMap
	if snapshotMap != nil {
		st.IPv4 = snapshotMap.Self.IPv4
		// An authorization withdrawal applies an empty map: keep the saved
		// join target rather than a blank name.
		if snapshotMap.Network.Name != "" {
			st.Network = snapshotMap.Network.Name
		}
		// The control plane makes names unique in a network: a second "phone"
		// becomes "phone-2". Peers, and a session host checking who a viewer
		// is, know this device by the map's name, not the one it asked for.
		if snapshotMap.Self.Name != "" {
			st.NodeName = snapshotMap.Self.Name
		}
		st.WorkspaceName = snapshotMap.WorkspaceName
		if st.WorkspaceName == "" {
			st.WorkspaceName = snapshotMap.Network.WorkspaceName
		}
		self := snapshotMap.Self
		if self.OwnerID != "" || self.OwnerName != "" || self.DeviceName != "" || self.Platform != "" {
			st.Self = &SelfStatus{OwnerID: self.OwnerID, OwnerName: self.OwnerName, DeviceName: self.DeviceName, Platform: self.Platform}
		}
	}
	st.Removed = d.removed
	// A map that ran out shows the same waiting state as a refusal: the
	// device keeps its place and its peers come back with the next map.
	st.Paused = (d.paused || d.stale) && d.status != "down"
	d.mu.Unlock()
	st.DNSReady = d.dns != nil && d.dns.Ready()
	if d.localDNS != nil {
		st.DNSPackets = d.localDNS.Diagnostics()
	}
	d.applyMu.Unlock()
	// Device counters are later observations, but peer identities must belong to
	// the same immutable map as the node snapshot. Do not hold the application
	// barrier over device IPC or block revocation on a diagnostic read.
	shown, workspace := d.withAccess(snapshotMap)
	st.Peers = renderPeerStatuses(shown, d.stats(), time.Now())
	if workspace {
		st.Peers = slices.DeleteFunc(st.Peers, func(p PeerStatus) bool { return p.YourAccess == access.None.String() })
		for _, s := range shown.Seen {
			seen := SeenStatus{DeviceID: s.ID, DeviceName: s.Name, OwnerID: s.OwnerID, OwnerName: s.OwnerName, Platform: s.Platform, Online: s.Online, YourAccess: access.Parse(s.YourAccess).String()}
			if !s.LastSeen.IsZero() {
				seen.LastSeenMS = s.LastSeen.UnixMilli()
			}
			st.Seen = append(st.Seen, seen)
		}
	}
	return st
}

// Only fixed categories may cross public diagnostic boundaries.
func dnsFailureCategory(detail string) string {
	switch {
	case detail == "":
		return "none"
	case strings.Contains(detail, "permission denied") || strings.Contains(detail, "operation not permitted") ||
		strings.Contains(detail, "forbidden by its access permissions"): // the second line is Windows, as below
		return "permission"
	case strings.Contains(detail, "cannot assign requested address") || strings.Contains(detail, "address is not valid in its context"):
		return "address"
	case strings.Contains(detail, "address already in use") || strings.Contains(detail, "Only one usage of each socket address"):
		return "occupied"
	default:
		return "other"
	}
}

// viewerStopWait is how long a stopping local API waits for the step that
// makes the read-only capability: long enough for a file to be written and
// synced, short enough for the stop of a service.
const viewerStopWait = 2 * time.Second

// WindowsService is the name mnetd is registered under as a Windows service.
const WindowsService = "mnetd"

// SocketPath is where the local API listens.
func SocketPath(stateDir string) (network, addr string) {
	if runtime.GOOS == "windows" {
		return "tcp", "127.0.0.1:47373"
	}
	return "unix", filepath.Join(stateDir, "mnetd.sock")
}

// ServeLocalAPI runs the CLI-facing API until the daemon stops.
func (d *Daemon) ServeLocalAPI() error {
	return d.ServeLocalAPIContext(context.Background(), nil)
}

// ServeLocalAPIContext reports readiness only after binding and closes the
// listener/HTTP handlers when ctx ends. ready receives setup errors too.
// When it returns the read-only capability's step has ended too and writes no
// file any more, unless one of its file operations has blocked for longer
// than viewerStopWait.
func (d *Daemon) ServeLocalAPIContext(ctx context.Context, ready chan<- error) error {
	notify := func(err error) {
		if ready != nil {
			ready <- err
		}
	}
	caps, handler, err := d.prepareLocalAPI()
	if err != nil {
		notify(err)
		return err
	}
	network, addr := SocketPath(d.cfg.StateDir)
	if network == "unix" {
		os.Remove(addr)
		if err := os.MkdirAll(filepath.Dir(addr), 0o700); err != nil {
			notify(err)
			return err
		}
	}
	ln, err := net.Listen(network, addr)
	if err != nil {
		err = fmt.Errorf("local api listen: %w", err)
		notify(err)
		return err
	}
	if network == "unix" {
		os.Chmod(addr, 0o600)
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	stopped := make(chan struct{})
	defer close(stopped)
	viewerCtx, stopViewer := context.WithCancel(ctx)
	retry := d.viewerRetry
	if retry <= 0 {
		retry = time.Minute
	}
	// A read-only capability that cannot be made available now, for example
	// because a program in the session holds its file open, never holds up
	// the local API, nor does a viewer file operation that blocks: the
	// tries run beside the server, which accepts no viewer capability until
	// one succeeds.
	keep := caps.KeepViewer
	if d.testKeepViewer != nil {
		keep = func(ctx context.Context, interval time.Duration, logf func(string, ...any)) {
			d.testKeepViewer(ctx, caps, interval, logf)
		}
	}
	kept := make(chan struct{})
	go func() {
		defer close(kept)
		keep(viewerCtx, retry, log.Printf)
	}()
	defer func() {
		stopViewer()
		select {
		case <-kept:
		case <-time.After(viewerStopWait):
			log.Printf("mnetd: stopping without waiting longer for the read-only local API capability's file")
		}
	}()
	go func() {
		select {
		case <-ctx.Done():
			_ = server.Close()
		case <-stopped:
		}
	}()
	notify(nil)
	err = server.Serve(ln)
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

// prepareLocalAPI makes the full capability, failing closed, and the handler
// that accepts it and the read-only one. The read-only capability is not
// made here: the caller keeps trying for it.
func (d *Daemon) prepareLocalAPI() (*localapi.Capabilities, http.Handler, error) {
	caps, err := localapi.Prepare(d.cfg.StateDir)
	if err != nil {
		return nil, nil, err
	}
	return caps, d.localAPIHandlerFor(caps.Full(), caps.Viewer), nil
}

// localAPIHandlerFor is the bound server's handler. The read-only viewer
// capability, as viewer returns it at each request, is scoped in
// localapi.RequireTokens, in front of every route here: a route added below
// is refused to it unless localapi allows it.
func (d *Daemon) localAPIHandlerFor(token string, viewer func() string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/localapi/status", func(w http.ResponseWriter, r *http.Request) {
		st := d.Status()
		if localapi.ReadOnly(r.Context()) && st.ApprovalURL != "" {
			// The approval link can carry the device's enrollment token, and
			// whoever opens it may approve this device as themselves. On
			// Windows every program in a signed-in session can read the
			// read-only capability.
			st.ApprovalURL, st.ApprovalHidden = "", true
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(st)
	})
	mux.HandleFunc("/localapi/session-peers", d.serveSessionPeers)
	mux.HandleFunc("/localapi/up", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		req, err := decodeLocalUp(json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)))
		if err != nil {
			http.Error(w, "invalid request JSON", http.StatusBadRequest)
			return
		}
		if req.ResetRouting && (req.AdvertiseExit || len(req.AdvertiseRoutes) > 0 || req.UseExitNode != "") {
			http.Error(w, "reset_routing cannot be combined with routing roles", http.StatusBadRequest)
			return
		}
		d.mu.Lock()
		generation := d.stopGeneration
		d.mu.Unlock()
		go d.runLocalUp(req, generation)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "starting"})
	})
	mux.HandleFunc("/localapi/down", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		d.Down()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "down"})
	})
	mux.HandleFunc("/localapi/leave", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		result, err := d.Leave()
		if err != nil {
			// A fixed sentence: the cause can name a path in the state directory.
			log.Printf("mnetd: leave: %v", err)
			http.Error(w, "this device's saved identity could not be removed; check the state directory and try again", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(result)
	})
	return localapi.RequireTokens(token, viewer, mux)
}

// startRetry is one start, from the service or from `mnet up`, and its
// pending retry. The daemon's retry field names the current one; all fields
// are protected by d.mu.
type startRetry struct {
	cancel   chan struct{} // closed when Down, Close, Leave or a later start ends it
	failures int           // attempts that failed without a decision from the control plane
	next     time.Time     // when the next attempt starts
}

// startRetryCap bounds the wait between two attempts of a start.
const startRetryCap = time.Minute

// startRetryBackoff doubles from one second to the cap. jitter in [0,1)
// spreads the wait over the upper half of that step, so devices that lost
// the same control plane at the same moment do not all return together.
func startRetryBackoff(failures int, jitter float64) time.Duration {
	step := time.Second
	for i := 1; i < failures && step < startRetryCap; i++ {
		step *= 2
	}
	if step > startRetryCap {
		step = startRetryCap
	}
	return step/2 + time.Duration(jitter*float64(step/2))
}

// UpReported is the service start (`mnetd -up`): a startup like a local API
// Up request, whose failure is logged and published in Status.LastError
// rather than returned, so local status and `mnet wait` can observe it.
// It returns when the start has succeeded, failed for good or been ended.
func (d *Daemon) UpReported(server, network, nodeName, authKey string) {
	d.mu.Lock()
	generation := d.stopGeneration
	d.mu.Unlock()
	d.startUntilDecided(localUpRequest{Server: server, Network: network, Name: nodeName, AuthKey: authKey}, generation)
}

// runLocalUp is one local API Up request (`mnet up`), acknowledged while
// the daemon was at generation.
func (d *Daemon) runLocalUp(req localUpRequest, generation uint64) {
	if finished := d.testLocalUpFinished; finished != nil {
		defer finished()
	}
	if scheduled := d.testLocalUpScheduled; scheduled != nil {
		scheduled()
	}
	d.startUntilDecided(req, generation)
}

// startUntilDecided makes one start, from the service or from a person, and
// tries it again while the only thing wrong is that the control plane was
// not reached or asked the device to come back later. The person who ran
// `mnet up` on a laptop that is not online yet should not have to run it
// again, and nobody is present at a service start. A refusal, a denied
// approval, unusable configuration and local faults end it at once.
//
// It replaces the start that was being retried before it: the newest
// request decides what the daemon is trying to do. One goroutine makes the
// attempts and waits between them on one timer, so attempts never overlap.
// Down, Close, Leave and a later start end it.
func (d *Daemon) startUntilDecided(req localUpRequest, generation uint64) {
	own := &startRetry{cancel: make(chan struct{})}
	d.mu.Lock()
	if generation != d.stopGeneration {
		// Down came after this start was asked for and retired it.
		d.mu.Unlock()
		return
	}
	d.endStartRetryLocked()
	d.retry = own
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		if d.retry == own {
			d.retry = nil
		}
		d.mu.Unlock()
	}()
	for d.startOnce(req, generation, own) {
		d.mu.Lock()
		wait := time.Until(own.next)
		d.mu.Unlock()
		timer := time.NewTimer(wait)
		select {
		case <-own.cancel:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// endStartRetryLocked ends the current start's retrying, if any. An
// attempt already running finishes as an ordinary start. Requires d.mu.
func (d *Daemon) endStartRetryLocked() {
	if d.retry != nil {
		close(d.retry.cancel)
		d.retry = nil
	}
}

// startOnce owns routing plus startup as one lifecycle operation. Down
// invalidates an acknowledged but unstarted worker before waiting for it,
// and a later start takes own's place. It reports whether another attempt
// has been scheduled.
func (d *Daemon) startOnce(req localUpRequest, generation uint64, own *startRetry) (again bool) {
	d.lifecycleMu.Lock()
	defer d.lifecycleMu.Unlock()
	d.mu.Lock()
	retired := generation != d.stopGeneration || d.retry != own
	d.mu.Unlock()
	if retired {
		return false
	}
	if req.ResetRouting {
		if err := d.SetRouting(false, nil, ""); err != nil {
			return d.failStart(fmt.Errorf("reset routing: %w", err), own)
		}
	}
	if req.AdvertiseExit || len(req.AdvertiseRoutes) > 0 || req.UseExitNode != "" {
		if err := d.RequestRouting(req.AdvertiseExit, req.AdvertiseRoutes, req.UseExitNode); err != nil {
			return d.failStart(fmt.Errorf("routing: %w", err), own)
		}
	}
	if err := d.upLocked(req.Server, req.Network, req.Name, req.AuthKey, &generation); err != nil {
		d.mu.Lock()
		retired = generation != d.stopGeneration
		d.mu.Unlock()
		if retired {
			// Down canceled this admitted startup. Its cancellation result is
			// the requested stop, not a startup failure to show in status.
			return false
		}
		var started alreadyStartedError
		if errors.As(err, &started) && d.repeatsSavedTarget(req) {
			// Repeating Up for the target already starting or running changes
			// nothing and is not a failure of that attempt.
			log.Printf("mnetd: up: %v; repeated request left it unchanged", err)
			return false
		}
		if errors.As(err, &started) {
			// Asked, while running, for a server or network other than the
			// one this device is enrolled in, as an invite for another
			// network does. "already up" alone would read as success.
			d.mu.Lock()
			elsewhere := d.state.validateJoinTarget(req.Server, req.Network)
			d.mu.Unlock()
			if elsewhere != nil {
				err = elsewhere
			}
		}
		return d.failStart(fmt.Errorf("up: %w", err), own)
	}
	return false
}

// failStart publishes a failed start. For one that failed only because the
// control plane was not reached or deferred it, the next attempt is
// scheduled in the same step: status never shows that failure without its
// retry. A start that a later one replaced is not tried again.
func (d *Daemon) failStart(err error, own *startRetry) (again bool) {
	var wait time.Duration
	d.mu.Lock()
	d.lastErr = err.Error()
	if d.retry == own {
		if controlclient.Unreachable(err) {
			own.failures++
			wait = startRetryBackoff(own.failures, rand.Float64())
			if d.retryDelay != nil {
				wait = d.retryDelay(own.failures)
			}
			// A control plane that answered "not now" said when to return.
			wait = askedWait(err, wait)
			own.next = time.Now().Add(wait)
			again = true
		} else {
			d.retry = nil
		}
	}
	d.mu.Unlock()
	if again {
		log.Printf("mnetd: %v; trying again in %s", err, wait.Round(time.Second))
	} else {
		log.Printf("mnetd: %v", err)
	}
	return again
}

// repeatsSavedTarget reports whether a local Up names nothing other than the
// saved target. An enrollment key is not part of the target.
func (d *Daemon) repeatsSavedTarget(req localUpRequest) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return (req.Server == "" || sameServer(req.Server, d.state.Server)) &&
		(req.Network == "" || req.Network == d.state.Network) &&
		(req.Name == "" || joinName(req.Name) == d.state.NodeName)
}
