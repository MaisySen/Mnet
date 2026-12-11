package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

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
	LastError   string          `json:"last_error,omitempty"`
	Peers       []PeerStatus    `json:"peers,omitempty"`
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
	snapshotMap := d.lastMap
	if snapshotMap != nil {
		st.IPv4 = snapshotMap.Self.IPv4
		// An authorization withdrawal applies an empty map: keep the saved
		// join target rather than a blank name.
		if snapshotMap.Network.Name != "" {
			st.Network = snapshotMap.Network.Name
		}
	}
	d.mu.Unlock()
	st.DNSReady = d.dns != nil && d.dns.Ready()
	if d.localDNS != nil {
		st.DNSPackets = d.localDNS.Diagnostics()
	}
	d.applyMu.Unlock()
	// Device counters are later observations, but peer identities must belong to
	// the same immutable map as the node snapshot. Do not hold the application
	// barrier over device IPC or block revocation on a diagnostic read.
	st.Peers = renderPeerStatuses(snapshotMap, d.stats(), time.Now())
	return st
}

// Only fixed categories may cross public diagnostic boundaries.
func dnsFailureCategory(detail string) string {
	switch {
	case detail == "":
		return "none"
	case strings.Contains(detail, "permission denied") || strings.Contains(detail, "operation not permitted"):
		return "permission"
	case strings.Contains(detail, "cannot assign requested address"):
		return "address"
	case strings.Contains(detail, "address already in use"):
		return "occupied"
	default:
		return "other"
	}
}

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
func (d *Daemon) ServeLocalAPIContext(ctx context.Context, ready chan<- error) error {
	notify := func(err error) {
		if ready != nil {
			ready <- err
		}
	}
	token, err := localapi.EnsureToken(d.cfg.StateDir)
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
	server := &http.Server{Handler: d.localAPIHandler(token), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	stopped := make(chan struct{})
	defer close(stopped)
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

// localAPIHandler is shared by the bound server and HTTP lifecycle regressions.
func (d *Daemon) localAPIHandler(token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/localapi/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(d.Status())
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
	return localapi.RequireToken(token, mux)
}

// UpReported runs one startup like a local API Up request: a failure is
// logged and published in Status.LastError rather than returned, so local
// status and `mnet wait` can observe a failed unattended start. A Down that
// arrives first retires it.
func (d *Daemon) UpReported(server, network, nodeName, authKey string) {
	d.mu.Lock()
	generation := d.stopGeneration
	d.mu.Unlock()
	d.runLocalUp(localUpRequest{Server: server, Network: network, Name: nodeName, AuthKey: authKey}, generation)
}

// runLocalUp owns routing plus startup as one lifecycle operation. Down
// invalidates an acknowledged but unstarted worker before waiting for it.
func (d *Daemon) runLocalUp(req localUpRequest, generation uint64) {
	d.lifecycleMu.Lock()
	defer d.lifecycleMu.Unlock()
	d.mu.Lock()
	retired := generation != d.stopGeneration
	d.mu.Unlock()
	if retired {
		return
	}
	if req.ResetRouting {
		if err := d.SetRouting(false, nil, ""); err != nil {
			d.setErr(fmt.Errorf("reset routing: %w", err))
			return
		}
	}
	if req.AdvertiseExit || len(req.AdvertiseRoutes) > 0 || req.UseExitNode != "" {
		if err := d.RequestRouting(req.AdvertiseExit, req.AdvertiseRoutes, req.UseExitNode); err != nil {
			d.setErr(fmt.Errorf("routing: %w", err))
			return
		}
	}
	if err := d.upLocked(req.Server, req.Network, req.Name, req.AuthKey, &generation); err != nil {
		d.mu.Lock()
		retired = generation != d.stopGeneration
		d.mu.Unlock()
		if retired {
			// Down canceled this admitted startup. Its cancellation result is
			// the requested stop, not a startup failure to show in status.
			return
		}
		var started alreadyStartedError
		if errors.As(err, &started) && d.repeatsSavedTarget(req) {
			// Repeating Up for the target already starting or running changes
			// nothing and is not a failure of that attempt.
			log.Printf("mnetd: up: %v; repeated request left it unchanged", err)
			return
		}
		d.setErr(fmt.Errorf("up: %w", err))
	}
}

// repeatsSavedTarget reports whether a local Up names nothing other than the
// saved target. An enrollment key is not part of the target.
func (d *Daemon) repeatsSavedTarget(req localUpRequest) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return (req.Server == "" || strings.TrimRight(req.Server, "/") == strings.TrimRight(d.state.Server, "/")) &&
		(req.Network == "" || req.Network == d.state.Network) &&
		(req.Name == "" || req.Name == d.state.NodeName)
}
