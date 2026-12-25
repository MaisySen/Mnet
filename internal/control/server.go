package control

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"fintex.au/mnet/internal/multies"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/privatefs"
	"fintex.au/mnet/internal/relay"
)

// Server is the control plane HTTP server.
type Server struct {
	updates    *appUpdates
	store      *Store
	hub        *relay.Hub
	publicBase string
	origin     string // publicBase as a browser serializes its Origin header
	relayURL   string // public WS URL advertised to clients
	upgrader   websocket.Upgrader
	sessions   map[string]time.Time // admin session token -> expiry
	sessionsMu sync.Mutex

	accounts accountSessions

	oidc         *OIDCProvider // nil: manual approval only
	oidcMu       sync.Mutex
	oidcStates   map[string]oidcState // login state -> waiting node
	oidcStatesMu sync.Mutex

	adminPassword string
	ownPassword   bool // true when generated, so we log it once

	loginLim      *ipLimiters // admin login brute-force protection
	joinLim       *ipLimiters // join flood protection
	endpointLim   *ipLimiters // per device: endpoint changes, each a full state save
	leaveLim      *ipLimiters // per address: devices removing themselves, each a full state save
	startLim      *ipLimiters // login starts: 20 + 60/min over a state's 10 minutes stays under maxPendingOIDCStates
	auditPath     string      // append-only audit log, <store>.audit.jsonl
	auditMaxBytes int64       // rotate to <auditPath>.1 before passing this size; 0: never
	auditMu       sync.Mutex
	clientAddress func(*http.Request) string
	metrics       *metrics

	appURL     string // where the operator says the app is installed from; "" when not given
	inviteHTML string // the invite page, with the app link when appURL is set

	relayAttaching func() // tests only: runs between relay authorization and attach

	// punch asks two devices talking through the relay to try a direct path
	// at the same moment (punch.go).
	punch *punchBook

	multies        *multiesBridge // nil: enrollment through Multies is off
	multiesLim     *ipLimiters    // enrollment begin and finish, per address
	serviceAuthLim *ipLimiters    // failed Multies service authentication, per address
	sharingLim     *ipLimiters    // per device: requests about what it shares, each a call to Multies
	capsLim        *ipLimiters    // per device: changes of its caps, each waking its whole workspace

	// The state kept by Multies (nil store.remote: the state file).
	auditStdout     bool // also write each audit event as one JSON line to standard output
	stateMu         sync.Mutex
	stateCtx        context.Context
	stateFirstReady func()
	stateReadyOnce  sync.Once
}

// ServerOptions configures control-plane request trust.
type ServerOptions struct {
	// TrustedProxyCIDRs lists only reverse proxies that sanitize or append
	// X-Forwarded-For. Empty (the default) trusts no forwarding headers.
	TrustedProxyCIDRs []string
	// AuditMaxBytes is the size the audit log may reach before it is renamed
	// to <log>.1, replacing the one kept before, and started again. Zero
	// means no limit.
	AuditMaxBytes int64
	// AppURL is where the operator says the Mnet app is installed from. It
	// must be an absolute https address with a host and no user name or
	// password. When set, the invite page and the dashboard link to it.
	AppURL string
	// MultiesURL and MultiesSecret turn on enrollment through Multies when
	// both are set. MultiesSecret is shared with Multies: Multies presents it
	// to this server and this server presents it to Multies. It is never
	// logged or shown.
	MultiesURL    string
	MultiesSecret string
	// AppDir is the folder with updates.json and the Android app it names.
	// Empty offers no updates.
	AppDir string
}

// NewServer builds a server with no trusted forwarding proxies.
// An empty adminPassword generates and returns a random one.
func NewServer(store *Store, hub *relay.Hub, publicBase, adminPassword string) (*Server, string, error) {
	return NewServerWithOptions(store, hub, publicBase, adminPassword, ServerOptions{})
}

// NewServerWithOptions validates immutable proxy policy before serving.
func NewServerWithOptions(store *Store, hub *relay.Hub, publicBase, adminPassword string, opts ServerOptions) (*Server, string, error) {
	var trusted []*net.IPNet
	for _, raw := range opts.TrustedProxyCIDRs {
		_, network, err := net.ParseCIDR(strings.TrimSpace(raw))
		if err != nil {
			return nil, "", fmt.Errorf("invalid trusted proxy CIDR %q: %w", raw, err)
		}
		trusted = append(trusted, network)
	}
	if opts.AuditMaxBytes < 0 {
		return nil, "", fmt.Errorf("the audit log size limit cannot be negative; use 0 for no limit")
	}
	appURL, err := cleanAppURL(opts.AppURL)
	if err != nil {
		return nil, "", err
	}
	baseURL, err := url.Parse(publicBase)
	if err != nil || baseURL == nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Hostname() == "" || baseURL.ForceQuery || baseURL.User != nil || baseURL.RawQuery != "" || baseURL.Fragment != "" || (baseURL.Path != "" && baseURL.Path != "/") {
		return nil, "", fmt.Errorf("public base URL must be an absolute http(s) origin without credentials, path, query or fragment")
	}
	publicBase = strings.TrimRight(baseURL.String(), "/")
	// Browsers send a lowercase host and omit the scheme's default port.
	origin := strings.ToLower(baseURL.Hostname())
	if strings.Contains(origin, ":") {
		origin = "[" + origin + "]"
	}
	origin = baseURL.Scheme + "://" + origin
	if port := baseURL.Port(); port != "" && !(baseURL.Scheme == "http" && port == "80") && !(baseURL.Scheme == "https" && port == "443") {
		origin += ":" + port
	}
	generated := ""
	if adminPassword == "" {
		b := make([]byte, 12)
		rand.Read(b)
		generated = base64.RawURLEncoding.EncodeToString(b)
		adminPassword = generated
	}
	s := &Server{
		updates:    &appUpdates{dir: opts.AppDir},
		publicBase: publicBase,
		origin:     origin,
		store:      store,
		hub:        hub,
		punch:      newPunchBook(),
		relayURL:   strings.TrimRight(publicBase, "/") + "/api/relay/ws",
		upgrader: websocket.Upgrader{
			CheckOrigin: func(*http.Request) bool { return true },
		},
		sessions:      map[string]time.Time{},
		oidcStates:    map[string]oidcState{},
		adminPassword: adminPassword,
		loginLim:      newIPLimiters(10, 5),
		joinLim:       newIPLimiters(60, 20),
		startLim:      newIPLimiters(60, 20),
		endpointLim:   newIPLimiters(endpointChangesPerMinute, endpointChangeBurst),
		leaveLim:      newIPLimiters(60, 20),
		auditPath:     store.Path() + ".audit.jsonl",
		auditMaxBytes: opts.AuditMaxBytes,
		appURL:        appURL,
		inviteHTML:    invitePageFor(appURL),
		metrics:       &metrics{StartedAt: time.Now().UTC()},

		multiesLim:     newIPLimiters(60, 20),
		serviceAuthLim: newIPLimiters(10, 5),
		sharingLim:     newIPLimiters(sharingPerMinute, sharingBurst),
		capsLim:        newIPLimiters(6, 6),
	}
	if opts.MultiesURL != "" && opts.MultiesSecret != "" {
		client, err := multies.NewClient(opts.MultiesURL, opts.MultiesSecret)
		if err != nil {
			return nil, "", fmt.Errorf("multies: %w", err)
		}
		s.multies = newMultiesBridge(client.URL(), opts.MultiesSecret, client, nil)
	}
	if rs := store.remote; rs != nil {
		if s.multies == nil {
			return nil, "", fmt.Errorf("-state-store multies needs -multies-url and the Multies service secret")
		}
		// The host's files do not outlive it: audit events go to standard
		// output too, where the host keeps its logs.
		s.auditStdout = true
		rs.onSuperseded = s.detachAllRelays
		rs.onReload = s.startStateBoot
		rs.onReplaced = func() {
			select {
			case s.multies.kick <- struct{}{}:
			default:
			}
		}
	}
	// Events are dropped, not fatal, when the log cannot be written. Find a
	// log this server will refuse (a link, a directory) before serving.
	if _, err := os.Lstat(s.auditPath); err == nil {
		if err := privatefs.ProtectFile(s.auditPath); err != nil {
			return nil, "", fmt.Errorf("audit log %s must be a private regular file: %w", s.auditPath, err)
		}
	}
	// The same for the file rotation replaces, when this server rotates.
	if kept := s.auditPath + rotatedAuditSuffix; s.auditMaxBytes > 0 {
		if _, err := os.Lstat(kept); err == nil {
			if err := privatefs.ProtectFile(kept); err != nil {
				return nil, "", fmt.Errorf("kept audit log %s must be a private regular file: %w", kept, err)
			}
		}
	}
	s.clientAddress = func(r *http.Request) string { return proxyAddress(r, trusted) }
	onLimited := func() { s.metrics.bump(&s.metrics.RateLimited) }
	for _, lim := range []*ipLimiters{s.loginLim, s.joinLim, s.startLim, s.multiesLim, s.serviceAuthLim} {
		lim.address = s.clientAddress
		lim.onLimit = onLimited
	}
	// Keyed by device, not address: only devices in the store have a bucket.
	s.endpointLim.maxBuckets = math.MaxInt
	s.sharingLim.maxBuckets = math.MaxInt
	s.capsLim.maxBuckets = math.MaxInt
	return s, generated, nil
}

// RelayURL is what clients dial for relayed traffic.
func (s *Server) RelayURL() string { return s.relayURL }

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/api/app/latest", s.handleAppLatest)
	mux.HandleFunc("/app/", s.handleAppFile)
	mux.HandleFunc("/account/", s.handleAccountPage)
	mux.HandleFunc("/account/api/login", s.startLim.limit(s.handleAccountLogin))
	mux.HandleFunc("/account/oidc/callback", s.handleAccountCallback)
	mux.HandleFunc("/account/api/devices", s.handleAccountDevices)
	mux.HandleFunc("/account/api/logout", s.handleAccountLogout)
	mux.HandleFunc("/", s.handleLanding)
	mux.HandleFunc("/admin", s.handleDashboardPage)
	mux.HandleFunc("/admin/", s.handleAdminSubtree)
	mux.HandleFunc("/join/approve", s.handleApprovePage)
	mux.HandleFunc("/invite", s.handleInvitePage)
	mux.HandleFunc("/oidc/start", s.startLim.limit(s.handleOIDCStart))
	mux.HandleFunc("/oidc/callback", s.handleOIDCCallback)
	mux.HandleFunc("/api/join", s.joinLim.limit(s.handleJoin))
	mux.HandleFunc("/api/join/status", s.handleJoinStatus)
	mux.HandleFunc("/api/map", s.handleMap)
	mux.HandleFunc("/api/endpoints", s.handleEndpoints)
	mux.HandleFunc("/api/leave", s.handleLeave)
	mux.HandleFunc("/api/relay/ws", s.handleRelayWS)
	mux.HandleFunc("/api/multies/config", s.handleMultiesConfig)
	mux.HandleFunc("/api/multies/enroll/begin", s.multiesLim.limit(s.handleMultiesBegin))
	mux.HandleFunc("/api/multies/enroll", s.multiesLim.limit(s.handleMultiesEnroll))
	mux.HandleFunc("/api/multies/presence", s.handleMultiesPresence)
	mux.HandleFunc("/api/multies/revoked", s.handleMultiesRevoked)
	mux.HandleFunc("/api/multies/sharing", s.handleMultiesSharing)
	mux.HandleFunc("/api/sharing", s.handleSharing)
	mux.HandleFunc("/admin/api/login", s.loginLim.limit(s.handleAdminLogin))
	mux.HandleFunc("/admin/api/logout", s.adminOnly(s.handleAdminLogout))
	mux.HandleFunc("/admin/api/state", s.adminOnly(s.handleAdminState))
	mux.HandleFunc("/admin/api/networks", s.adminOnly(s.handleAdminNetworks))
	mux.HandleFunc("/admin/api/networks/delete", s.adminOnly(s.handleAdminNetworkDelete))
	mux.HandleFunc("/admin/api/authkeys", s.adminOnly(s.handleAdminAuthKeys))
	mux.HandleFunc("/admin/api/authkeys/delete", s.adminOnly(s.handleAdminAuthKeyDelete))
	mux.HandleFunc("/admin/api/invites", s.adminOnly(s.handleAdminInvite))
	mux.HandleFunc("/admin/api/nodes/approve", s.adminOnly(s.handleAdminNodeApprove))
	mux.HandleFunc("/admin/api/nodes/deny", s.adminOnly(s.handleAdminNodeDeny))
	mux.HandleFunc("/admin/api/nodes/delete", s.adminOnly(s.handleAdminNodeDelete))
	mux.HandleFunc("/admin/api/nodes/routes", s.adminOnly(s.handleAdminNodeRoutes))
	mux.HandleFunc("/admin/api/networks/sso", s.adminOnly(s.handleAdminNetworkSSO))
	mux.HandleFunc("/admin/api/nodes/expire", s.adminOnly(s.handleAdminNodeExpire))
	mux.HandleFunc("/admin/api/memberships", s.adminOnly(s.handleAdminMembership))
	mux.HandleFunc("/admin/api/acl", s.adminOnly(s.handleAdminACL))
	mux.HandleFunc("/admin/api/metrics", s.adminOnly(s.handleAdminMetrics))
	return securityHeaders(s.stateGate(mux))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, netmap.APIError{Error: msg})
}

// writeStoreErr answers a refused admin change. The dashboard reads a 4xx
// as "rejected, nothing changed" and a 5xx as "outcome unknown, inspect
// before retrying", so a change that could not be written to disk must be a
// 500. Its cause stays in the server log.
func writeStoreErr(w http.ResponseWriter, route string, err error, rejected int) {
	if errors.Is(err, ErrNotSaved) {
		log.Printf("%s: %v", route, err)
		writeErr(w, http.StatusInternalServerError, "the change could not be saved and was not applied; check the server log")
		return
	}
	writeErr(w, rejected, err.Error())
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	defer r.Body.Close()
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json: "+err.Error())
		return false
	}
	return true
}

func (s *Server) nodeAuth(r *http.Request) (*netmap.Node, bool) {
	id := r.Header.Get("X-Node-ID")
	tok := r.Header.Get("X-Node-Token")
	if id == "" || tok == "" {
		id = r.URL.Query().Get("node_id")
		tok = r.URL.Query().Get("token")
	}
	n, err := s.store.AuthorizeNode(id, tok)
	if err != nil || n.KeyExpired() {
		return nil, false
	}
	return n, true
}

// Node API

func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	var req netmap.JoinRequest
	if !readJSON(w, r, &req) {
		return
	}
	req.NodeID = r.Header.Get("X-Node-ID")
	req.NodeToken = r.Header.Get("X-Node-Token")
	resp, err := s.store.Join(req, fromJoinOrLeaveRoute)
	if err == ErrPendingFull && s.ExpirePending() > 0 {
		// Requests past their age were still holding the queue.
		resp, err = s.store.Join(req, fromJoinOrLeaveRoute)
	}
	if err != nil {
		// Valid network names and IDs are far shorter; keep the reason readable.
		s.audit(r, "join", req.Name, auditText(req.Network, 64)+": "+err.Error(), false)
		s.metrics.bump(&s.metrics.JoinsFailed)
		switch err {
		case ErrUnauthorized:
			writeErr(w, http.StatusUnauthorized, "existing node requires its saved credential")
		case ErrNotFound:
			writeErr(w, http.StatusNotFound, "network not found")
		case ErrBadAuthKey:
			writeErr(w, http.StatusForbidden, err.Error())
		case ErrBadName:
			writeErr(w, http.StatusBadRequest, "names use lowercase letters, numbers and dashes")
		case ErrBadPubKey:
			writeErr(w, http.StatusBadRequest, err.Error())
		case ErrPendingFull:
			// Not a fault and not this caller's doing: the network holds its
			// limit of unanswered requests. The same route already answers
			// 429 with Retry-After when its rate limit is reached.
			s.metrics.bump(&s.metrics.PendingRefused)
			w.Header().Set("Retry-After", "300")
			writeErr(w, http.StatusTooManyRequests, err.Error()+"; ask the network operator to approve or deny waiting requests, or join with an auth key, then try again")
		case ErrSaveBudget:
			// The state kept by Multies takes a bounded number of saves from
			// joins and leaves. Nothing was changed.
			s.metrics.bump(&s.metrics.RateLimited)
			w.Header().Set("Retry-After", "60")
			writeErr(w, http.StatusTooManyRequests, err.Error())
		default:
			// Allocation and persistence faults can name the operator's
			// state path. Keep the detail in the server and audit logs.
			log.Printf("join: %v", err)
			writeErr(w, http.StatusInternalServerError, "enrollment could not be saved; try again later")
		}
		return
	}
	if node, err := s.store.AuthorizeNode(resp.NodeID, resp.NodeToken); err == nil {
		s.noteCaps(node, r)
	}
	s.audit(r, "join", req.Name, req.Network, true)
	s.metrics.bump(&s.metrics.JoinsOK)
	if !resp.Approved {
		if s.oidcProvider() != nil {
			// SSO login replaces manual approval.
			resp.ApprovalURL = s.publicURL("/oidc/start?node_id=" + resp.NodeID + "&token=" + resp.NodeToken)
		} else {
			resp.ApprovalURL = s.publicURL("/join/approve?node_id=" + resp.NodeID)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleJoinStatus(w http.ResponseWriter, r *http.Request) {
	// The credential comes in the headers the map route uses; the query
	// form is still read for older apps, only when the headers are absent.
	id, tok := r.Header.Get("X-Node-ID"), r.Header.Get("X-Node-Token")
	if id == "" && tok == "" {
		id, tok = r.URL.Query().Get("node_id"), r.URL.Query().Get("token")
	}
	st, err := s.store.JoinStatus(id, tok)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unknown node or token")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleMap(w http.ResponseWriter, r *http.Request) {
	node, ok := s.nodeAuth(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unknown node or token")
		return
	}
	if !node.Approved {
		writeErr(w, http.StatusForbidden, "node not approved yet")
		return
	}
	s.store.Touch(node.ID)
	s.noteCaps(node, r)
	var since int64
	if v := r.URL.Query().Get("since"); v != "" {
		fmt_Sscanf(v, &since)
	}
	// A device that can punch says so on every map request. Its long poll
	// also ends when it is asked to punch; nobody else's does.
	punch := r.URL.Query().Get(netmap.PunchParam) == "1"
	if wait := r.URL.Query().Get("wait"); wait == "1" {
		ctx := r.Context()
		if punch {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			defer cancel()
			defer s.punch.poll(node.NetworkID, node.PubKey, cancel)()
		}
		s.store.WaitForChangeContext(ctx, node.NetworkID, since, 50*time.Second)
		if r.Context().Err() != nil {
			return
		}
		// A long poll that wakes after this server stopped serving its
		// registry says "try again", never a map or a refusal.
		if !s.stateServing() {
			writeStarting(w, s.stateRetryAfter())
			return
		}
	}
	m, err := s.store.Map(node.ID)
	if err != nil {
		if err == ErrUnauthorized {
			writeErr(w, http.StatusUnauthorized, "node no longer authorized")
			return
		}
		if err == ErrMultiesHold {
			// Forbidden, not unauthorized: the device keeps its enrollment,
			// drops its peers and asks again until Multies confirms it.
			writeErr(w, http.StatusForbidden, "Mnet cannot confirm this device with Multies right now. It reconnects by itself when it can.")
			return
		}
		if err == ErrMultiesUnconfirmed {
			// Restored from the stored state and not checked yet: try again.
			w.Header().Set("Retry-After", "5")
			writeErr(w, http.StatusServiceUnavailable, startingMessage)
			return
		}
		// The node was removed while its long poll waited. Say what any
		// later request would say, so the device learns it now.
		writeErr(w, http.StatusUnauthorized, "unknown node or token")
		return
	}
	if len(m.Seen) > 0 && s.hub != nil {
		online := s.hub.OnlineNodes()
		for i := range m.Seen {
			m.Seen[i].Online = online[m.Seen[i].NodeID]
		}
	}
	if punch {
		m.Punch = s.punch.take(node.NetworkID, node.PubKey)
		if r.URL.Query().Get("wait") != "1" {
			s.punch.poll(node.NetworkID, node.PubKey, func() {})()
		}
	}
	m.RelayURL = s.relayURL + "?node_id=" + node.ID + "&token=" + r.URL.Query().Get("token")
	if tok := r.Header.Get("X-Node-Token"); tok != "" {
		m.RelayURL = s.relayURL + "?node_id=" + node.ID + "&token=" + tok
	}
	writeJSON(w, http.StatusOK, m)
}

// fmt_Sscanf avoids pulling fmt into the hot path for one integer.
func fmt_Sscanf(s string, v *int64) {
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int64(c-'0')
	}
	*v = n
}

// A device reports its endpoints every 45 seconds and when its network
// changes, and most reports repeat the stored list. Each real change saves
// the whole state and wakes the device's peers, so one device gets a burst
// for roaming and then a slow refill.
const (
	endpointChangeBurst      = 8
	endpointChangesPerMinute = 4
)

func (s *Server) handleEndpoints(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	node, ok := s.nodeAuth(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unknown node or token")
		return
	}
	// A device nobody has admitted yet has no peers to reach it, and its
	// endpoints would only grow the registry.
	if !node.Approved {
		writeErr(w, http.StatusForbidden, "node not approved yet")
		return
	}
	var up netmap.EndpointsUpdate
	if !readJSON(w, r, &up) {
		return
	}
	err := s.store.SetEndpointsAdmitted(node.ID, up.Endpoints, func() bool { return s.endpointLim.allow(node.ID) })
	if errors.Is(err, ErrEndpointChurn) {
		s.metrics.bump(&s.metrics.RateLimited)
		w.Header().Set("Retry-After", "60")
		writeErr(w, http.StatusTooManyRequests, "endpoints changed too often; the last accepted endpoints are kept, retry later")
		return
	}
	if err != nil {
		log.Printf("endpoints: %v", err)
		writeErr(w, http.StatusInternalServerError, "endpoints could not be saved; try again later")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleLeave removes the calling device from its network: the record, its
// credential and its place in every peer's map, exactly as an operator's
// removal does. The caller is identified the way the endpoints route
// identifies it and answered the same way when it is not a current device.
// No body is read. A device still waiting for approval withdraws its request.
//
// A removal saves the whole state and wakes the device's peers. A device can
// leave once, so the budget is kept per client address: it is the one the
// join route gives the same address, since each leave needs a join first.
func (s *Server) handleLeave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	node, ok := s.nodeAuth(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unknown node or token")
		return
	}
	if !s.leaveLim.allow(limiterKey(s.clientAddress(r))) {
		s.metrics.bump(&s.metrics.RateLimited)
		w.Header().Set("Retry-After", "60")
		writeErr(w, http.StatusTooManyRequests, "too many devices left from this address; this device is still in the network, retry later")
		return
	}
	// A device enrolled through Multies is gone at once, saved or not: the
	// app discards its identity after this answer, so a refusal would leave
	// a device nobody can remove from its side. A removal that is not saved
	// is tried again every check round, and Multies is told it left.
	if enrollment := s.store.DepartMulties(node.ID); enrollment != "" {
		if _, err := s.store.removeNode(node.ID, true); err != nil && !errors.Is(err, ErrNotFound) {
			log.Printf("leave: the removal is not saved yet; the device is gone and the removal is tried again every check round: %v", err)
		}
		s.audit(r, "node_leave", node.Name, node.ID, true)
		s.hub.Detach(node.ID)
		s.multiesLeft([]string{enrollment})
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	removed, err := s.store.removeNode(node.ID, true)
	if errors.Is(err, ErrSaveBudget) {
		s.metrics.bump(&s.metrics.RateLimited)
		w.Header().Set("Retry-After", "60")
		writeErr(w, http.StatusTooManyRequests, err.Error()+"; this device is still in the network")
		return
	}
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			// Removed by someone else since it was authorized: no longer a device.
			writeErr(w, http.StatusUnauthorized, "unknown node or token")
			return
		}
		log.Printf("leave: %v", err)
		writeErr(w, http.StatusInternalServerError, "the device could not be removed; try again later")
		return
	}
	s.audit(r, "node_leave", node.Name, node.ID, true)
	s.hub.Detach(node.ID)
	if removed.EnrollmentID != "" {
		s.multiesLeft([]string{removed.EnrollmentID})
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRelayWS(w http.ResponseWriter, r *http.Request) {
	node, ok := s.nodeAuth(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unknown node or token")
		return
	}
	if !node.Approved {
		writeErr(w, http.StatusForbidden, "node not approved yet")
		return
	}
	if node.EnrollmentID != "" && s.store.MultiesHold() {
		writeErr(w, http.StatusForbidden, "Mnet cannot confirm this device with Multies right now.")
		return
	}
	if node.EnrollmentID != "" && s.store.MultiesUnconfirmed(node.ID) {
		w.Header().Set("Retry-After", "5")
		writeErr(w, http.StatusServiceUnavailable, startingMessage)
		return
	}
	ws, err := relay.Upgrade(&s.upgrader, w, r)
	if err != nil {
		log.Printf("relay upgrade: %v", err)
		return
	}
	s.store.Touch(node.ID)
	if s.relayAttaching != nil {
		s.relayAttaching()
	}
	// The device was authorized before the upgrade round trip. Ask again
	// once the hub can see the connection, so a removal or expiry in
	// between cannot leave an idle socket that reads as a connected device.
	admitted := func() bool { return s.store.RelayAdmitted(node.ID, node.NetworkID, node.PubKey) }
	s.hub.AttachScopedChecked(node.ID, node.NetworkID, node.PubKey, ws, admitted, func(src, dst string, payload []byte) {
		if s.store.RelayAllowed(node.ID, dst) && s.store.ChargeRelay(node.ID, len(payload)+relay.KeyLen) {
			if s.hub.ForwardScopedChecked(node.NetworkID, src, dst, payload, func() bool { return s.store.RelayAllowed(node.ID, dst) }) {
				s.punch.relayed(node.NetworkID, src, dst, len(payload))
			}
		}
	})
}

// Admin auth

func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	if !s.requireAdminJSON(w, r) {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if subtle.ConstantTimeCompare([]byte(body.Password), []byte(s.adminPassword)) != 1 {
		s.audit(r, "admin_login", "admin", "", false)
		s.metrics.bump(&s.metrics.LoginsFailed)
		writeErr(w, http.StatusUnauthorized, "wrong password")
		return
	}
	b := make([]byte, 24)
	rand.Read(b)
	tok := base64.RawURLEncoding.EncodeToString(b)
	now := time.Now()
	exp := now.Add(24 * time.Hour)
	s.sessionsMu.Lock()
	for key, deadline := range s.sessions {
		if !now.Before(deadline) {
			delete(s.sessions, key)
		}
	}
	previous := ""
	if c, err := r.Cookie("mnet_admin"); err == nil {
		if _, found := s.sessions[c.Value]; found {
			previous = c.Value
		}
	}
	if len(s.sessions) >= maxAdminSessions && previous == "" {
		s.sessionsMu.Unlock()
		w.Header().Set("Retry-After", "60")
		writeErr(w, http.StatusTooManyRequests, "too many admin sessions; try again later")
		return
	}
	if previous != "" {
		delete(s.sessions, previous)
	}
	s.sessions[tok] = exp
	s.sessionsMu.Unlock()
	s.audit(r, "admin_login", "admin", "", true)
	s.metrics.bump(&s.metrics.LoginsOK)
	s.adminCookie(w, tok, exp, 0)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("mnet_admin")
		ok := false
		if err == nil {
			s.sessionsMu.Lock()
			exp, found := s.sessions[c.Value]
			ok = found && time.Now().Before(exp)
			if found && !ok {
				delete(s.sessions, c.Value)
			}
			s.sessionsMu.Unlock()
		}
		if !ok {
			writeErr(w, http.StatusUnauthorized, "sign in first")
			return
		}
		// One method changes each route. Some can also be read with GET.
		method, readable := http.MethodPost, false
		switch r.URL.Path {
		case "/admin/api/state", "/admin/api/metrics":
			method = http.MethodGet
		case "/admin/api/acl", "/admin/api/networks/sso":
			method, readable = http.MethodPut, true
		case "/admin/api/memberships":
			readable = true
		}
		if r.Method != method && !(readable && r.Method == http.MethodGet) {
			w.Header().Set("Allow", method)
			writeErr(w, http.StatusMethodNotAllowed, "unsupported admin method")
			return
		}
		if r.Method != http.MethodGet && !s.requireAdminJSON(w, r) {
			return
		}
		next(w, r)
	}
}

// Admin API

func (s *Server) handleAdminState(w http.ResponseWriter, r *http.Request) {
	snap := s.store.Snapshot()
	policy := s.store.PendingPolicy()
	writeJSON(w, http.StatusOK, struct {
		*Snapshot
		Online       map[string]bool `json:"online"` // legacy pubkey view
		OnlineByNode map[string]bool `json:"online_by_node"`
		Pending      pendingState    `json:"pending"`
		AppURL       string          `json:"app_url,omitempty"` // where to get the app, when the operator said
		SSOEnabled   bool            `json:"sso_enabled"`       // devices can be approved by signing in
	}{snap, s.hub.OnlineMap(), s.hub.OnlineNodes(), pendingState{policy.MaxPerNetwork, int64(policy.MaxAge / time.Second), s.store.PendingFullNetworks()}, s.appURL, s.oidcProvider() != nil})
}

// pendingState tells the dashboard which networks refuse new approval
// requests and when unanswered ones are removed. Zero means no bound.
type pendingState struct {
	MaxPerNetwork int      `json:"max_per_network"`
	MaxAgeSeconds int64    `json:"max_age_seconds"`
	FullNetworks  []string `json:"full_networks"` // network IDs at the limit
}

func (s *Server) handleAdminNetworks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	n, err := s.store.CreateNetwork(body.Name)
	if err != nil {
		writeStoreErr(w, "create network", err, http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, n)
}

func (s *Server) handleAdminAuthKeys(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	var body struct {
		NetworkID string `json:"network_id"`
		Note      string `json:"note"`
		Reusable  bool   `json:"reusable"`
		TTLHours  int    `json:"ttl_hours"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	// Zero means no expiry. A negative or overflowing lifetime would reach
	// the store as "no expiry" too, so refuse it instead of minting one.
	if body.TTLHours < 0 || int64(body.TTLHours) > int64(math.MaxInt64/time.Hour) {
		writeErr(w, http.StatusBadRequest, "ttl_hours must be 0 (no expiry) or a positive number of hours")
		return
	}
	if k, ok := s.createAuthKey(w, r, "authkey_create", body.NetworkID, body.Note, body.Reusable, time.Duration(body.TTLHours)*time.Hour); ok {
		writeJSON(w, http.StatusOK, k)
	}
}

// createAuthKey mints a join key for an operator request and records it in
// the audit log under event, with the network and never the key. On refusal
// it has already answered and returns false.
func (s *Server) createAuthKey(w http.ResponseWriter, r *http.Request, event, networkID, note string, reusable bool, ttl time.Duration) (*netmap.AuthKey, bool) {
	k, err := s.store.CreateAuthKey(networkID, note, reusable, ttl)
	if err != nil {
		writeStoreErr(w, "create auth key", err, http.StatusBadRequest)
		return nil, false
	}
	s.audit(r, event, "admin", networkID, true)
	return k, true
}

func (s *Server) handleAdminAuthKeyDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.store.DeleteAuthKey(body.ID); err != nil {
		writeStoreErr(w, "delete auth key", err, http.StatusNotFound)
		return
	}
	s.audit(r, "authkey_delete", "admin", body.ID, true)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminNodeApprove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NodeID string `json:"node_id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.store.ApproveNode(body.NodeID); err != nil {
		writeStoreErr(w, "approve device", err, http.StatusNotFound)
		return
	}
	s.audit(r, "node_approve", "admin", body.NodeID, true)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminNodeDeny(w http.ResponseWriter, r *http.Request) {
	// Deny removes the pending node so a retry gets a fresh slate.
	s.handleAdminNodeDelete(w, r)
}

// handleAdminNodeExpire forces a node's key to expire immediately.
func (s *Server) handleAdminNodeExpire(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NodeID string `json:"node_id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.store.ExpireNode(body.NodeID); err != nil {
		writeStoreErr(w, "expire device", err, http.StatusNotFound)
		return
	}
	s.hub.Detach(body.NodeID)
	s.audit(r, "node_expire", "admin", body.NodeID, true)
	// A Multies-enrolled device comes back only by enrolling again, so an
	// expired one is removed now and Multies is told it left.
	if s.multies != nil {
		s.sweepExpiredMulties(r)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminNodeDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NodeID string `json:"node_id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	// A device enrolled through Multies is gone at once, as when it leaves
	// by itself (see handleLeave); its removal is stored now or by a later
	// check round, and Multies is told.
	if enrollment := s.store.DepartMulties(body.NodeID); enrollment != "" {
		if _, err := s.store.RemoveNode(body.NodeID); err != nil && !errors.Is(err, ErrNotFound) {
			log.Printf("remove device: the removal is not saved yet; the device is gone and the removal is tried again every check round: %v", err)
		}
		s.audit(r, "node_delete", "admin", body.NodeID, true)
		s.hub.Detach(body.NodeID)
		s.multiesLeft([]string{enrollment})
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	removed, err := s.store.RemoveNode(body.NodeID)
	if err != nil {
		writeStoreErr(w, "remove device", err, http.StatusNotFound)
		return
	}
	s.audit(r, "node_delete", "admin", body.NodeID, true)
	s.hub.Detach(body.NodeID)
	if removed.EnrollmentID != "" {
		s.multiesLeft([]string{removed.EnrollmentID})
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleAdminNetworkDelete removes a network that has no devices, with its
// auth keys, sign-in rule and membership grants.
func (s *Server) handleAdminNetworkDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NetworkID string `json:"network_id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	network, err := s.store.DeleteNetwork(body.NetworkID)
	if errors.Is(err, ErrNetworkNotEmpty) {
		writeErr(w, http.StatusConflict, "This network still has devices. Remove its devices first, then remove the network.")
		return
	}
	if err != nil {
		writeStoreErr(w, "remove network", err, http.StatusNotFound)
		return
	}
	s.audit(r, "network_delete", "admin", network.ID+" "+network.Name, true)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleAdminMetrics reports operational counters and fleet size.
func (s *Server) handleAdminMetrics(w http.ResponseWriter, r *http.Request) {
	snap := s.store.Snapshot()
	approved, pending := 0, 0
	for _, n := range snap.Nodes {
		if n.Approved {
			approved++
		} else {
			pending++
		}
	}
	s.metrics.mu.Lock()
	m := metrics{
		StartedAt:    s.metrics.StartedAt,
		JoinsOK:      s.metrics.JoinsOK,
		JoinsFailed:  s.metrics.JoinsFailed,
		LoginsOK:     s.metrics.LoginsOK,
		LoginsFailed: s.metrics.LoginsFailed,
		RateLimited:  s.metrics.RateLimited,

		PendingRefused: s.metrics.PendingRefused,
		PendingExpired: s.metrics.PendingExpired,

		MultiesEnrollOK:       s.metrics.MultiesEnrollOK,
		MultiesEnrollFailed:   s.metrics.MultiesEnrollFailed,
		MultiesRevoked:        s.metrics.MultiesRevoked,
		MultiesRecheckRemoved: s.metrics.MultiesRecheckRemoved,
		MultiesExpiredRemoved: s.metrics.MultiesExpiredRemoved,
		MultiesChecksFailed:   s.metrics.MultiesChecksFailed,
		MultiesLeftSent:       s.metrics.MultiesLeftSent,
		MultiesLeftFailed:     s.metrics.MultiesLeftFailed,
	}
	s.metrics.mu.Unlock()
	state := map[string]any{"state_store": s.store.StateStore(), "state_mode": "ready", "state_generation": int64(0), "state_epoch": int64(0), "state_last_saved_ms": int64(0), "state_save_failures": int64(0), "state_blob_chars": 0, "state_budget_refused": int64(0), "awake_hours_this_month": 0.0}
	if rs := s.store.remote; rs != nil {
		st := rs.status()
		var saved int64
		if !st.LastSaved.IsZero() {
			saved = st.LastSaved.UnixMilli()
		}
		state = map[string]any{
			"state_store":          "multies",
			"state_mode":           st.Mode.String(),
			"state_generation":     st.Generation,
			"state_epoch":          st.Epoch,
			"state_last_saved_ms":  saved,
			"state_save_failures":  st.SaveFailures,
			"state_blob_chars":     st.BlobChars,
			"state_budget_refused": st.BudgetRefused,
			// A lower bound: time between the last save and a hard stop is
			// not counted. Reset when the UTC month changes.
			"awake_hours_this_month": float64(st.Awake.AwakeS/36) / 100,
		}
	}
	use, allowance, saving := s.store.relay.status()
	out := map[string]any{
		// What the relay sent in this UTC month, a lower bound like
		// awake_hours_this_month, and the allowance set for it (0: none).
		"relay_month_bytes":     use.Bytes,
		"relay_allowance_bytes": allowance,
		"relay_saving":          saving,

		"started_at":     m.StartedAt,
		"uptime_seconds": int64(time.Since(m.StartedAt).Seconds()),
		"joins_ok":       m.JoinsOK,
		"joins_failed":   m.JoinsFailed,
		"logins_ok":      m.LoginsOK,
		"logins_failed":  m.LoginsFailed,
		"rate_limited":   m.RateLimited,
		// Requests refused because their network's approval queue was full,
		// and unanswered requests removed after the configured age.
		"joins_refused_pending_full": m.PendingRefused,
		"pending_expired":            m.PendingExpired,
		"networks":                   len(snap.Networks),
		"nodes_approved":             approved,
		"nodes_pending":              pending,
		"nodes_online_now":           len(s.hub.OnlineNodes()),
		// Enrollment through Multies. A check failure is a batch Multies
		// did not answer usably; paused means those devices are on hold.
		"multies_enabled":             s.multies != nil,
		"multies_paused":              s.store.MultiesHold(),
		"multies_enrolls_ok":          m.MultiesEnrollOK,
		"multies_enrolls_failed":      m.MultiesEnrollFailed,
		"multies_revoked":             m.MultiesRevoked,
		"multies_recheck_removed":     m.MultiesRecheckRemoved,
		"multies_expired_removed":     m.MultiesExpiredRemoved,
		"multies_check_failures":      m.MultiesChecksFailed,
		"multies_left_notices_sent":   m.MultiesLeftSent,
		"multies_left_notices_failed": m.MultiesLeftFailed,
	}
	for k, v := range state {
		out[k] = v
	}
	writeJSON(w, http.StatusOK, out)
}
