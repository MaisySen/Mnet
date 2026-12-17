package control

// Enrollment through Multies. A device proves it holds the private half of
// its WireGuard key, Multies says who approved it and for which workspace,
// and the device is registered in that workspace's network. Multies is
// asked again about every such device once a minute; a device it no longer
// allows is removed, and when Multies cannot answer for long enough these
// devices are paused until it can.

import (
	"context"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"fintex.au/mnet/internal/multies"
	"fintex.au/mnet/internal/netmap"
)

const (
	// enrollAttemptLifetime is how long a begun enrollment waits for its proof.
	enrollAttemptLifetime = 120 * time.Second
	// maxEnrollAttempts bounds begun enrollments. When full, new ones are
	// refused until some finish or expire; none is pushed out.
	maxEnrollAttempts = 1024
	// maxEnrollAttemptsPerAddress bounds the begun enrollments one client
	// address holds at once.
	maxEnrollAttemptsPerAddress = 8
	// multiesCallsPerMinute and multiesCallBurst cap the exchange and
	// redeem calls this server makes to Multies, all callers together, so
	// clients with no credential cannot spend Multies' service budget.
	multiesCallsPerMinute = 120
	multiesCallBurst      = 40
	// multiesCallsPerAddress caps those calls per client address, per
	// minute and as a burst: checked before the shared cap.
	multiesCallsPerAddress = 10
	// MultiesCheckInterval is how often Multies is asked about every
	// Multies-enrolled device.
	MultiesCheckInterval = 60 * time.Second
	// MultiesOutageLimit is how long Multies-enrolled devices keep working
	// without a successful check before they are paused.
	MultiesOutageLimit = 15 * time.Minute
	// maxRevokedIDs bounds one revocation notice from Multies.
	maxRevokedIDs = 1000
	// multiesEnrollTimeout bounds the call to Multies during an enrollment.
	multiesEnrollTimeout = 20 * time.Second
)

// multiesService is what the server asks Multies. *multies.Client is the
// real one; tests may supply another.
type multiesService interface {
	multies.Enroller
	Check(ctx context.Context, ids []string) (map[string]multies.CheckResult, error)
	Left(ctx context.Context, ids []string) (int, error)
	Device(ctx context.Context, body any) (*netmap.DeviceView, error)
}

type enrollAttempt struct {
	pubKey  string
	shared  []byte // X25519(server private, device public)
	expires time.Time
	addr    string // the client address that began it, as the limiters key it
}

// multiesBridge is the server's Multies state. nil on the server means the
// feature is off.
type multiesBridge struct {
	url     string // shown to apps by /api/multies/config
	secret  string // what Multies sends as its bearer
	service multiesService
	policy  multies.Policy
	now     func() time.Time

	mu       sync.Mutex
	attempts map[[32]byte]enrollAttempt
	lastOK   time.Time // the last check that reached Multies for every device

	calls     *rate.Limiter // exchange and redeem calls to Multies, all callers
	addrCalls *ipLimiters   // the same calls per client address, checked first

	deviceCalls *fairBudget // service/device calls, all devices together
	views       viewCache   // answers to a device's questions, for a moment

	checking sync.Mutex // one check round at a time
	kick     chan struct{}

	leftDelays  []time.Duration // before each try of a left notice
	leftWG      sync.WaitGroup
	leftPending map[string]bool // enrollments Multies has not yet accepted a left notice for; under mu
}

func newMultiesBridge(url, secret string, service multiesService, now func() time.Time) *multiesBridge {
	if now == nil {
		now = time.Now
	}
	return &multiesBridge{
		url:         url,
		secret:      secret,
		service:     service,
		policy:      multies.Policy{Enroller: service, Now: now},
		now:         now,
		attempts:    map[[32]byte]enrollAttempt{},
		lastOK:      now(), // the outage clock starts when the server does
		kick:        make(chan struct{}, 1),
		leftDelays:  []time.Duration{0, 20 * time.Second, 40 * time.Second},
		leftPending: map[string]bool{},
		calls:       rate.NewLimiter(rate.Every(time.Minute/multiesCallsPerMinute), multiesCallBurst),
		addrCalls:   newIPLimiters(multiesCallsPerAddress, multiesCallsPerAddress),
		deviceCalls: newFairBudget(),
	}
}

// MultiesEnabled reports whether enrollment through Multies is configured.
func (s *Server) MultiesEnabled() bool { return s.multies != nil }

// MultiesURL is the configured Multies address, or "" when off.
func (s *Server) MultiesURL() string {
	if s.multies == nil {
		return ""
	}
	return s.multies.url
}

// begin stores a new attempt for a client address and returns its nonce,
// or false when the pending set, or that address's share of it, is full.
func (b *multiesBridge) begin(pubKey string, shared []byte, addr string) ([]byte, bool) {
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return nil, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	for key, a := range b.attempts {
		if !a.expires.After(now) {
			delete(b.attempts, key)
		}
	}
	if len(b.attempts) >= maxEnrollAttempts {
		return nil, false
	}
	open := 0
	for _, a := range b.attempts {
		if a.addr == addr {
			open++
		}
	}
	if open >= maxEnrollAttemptsPerAddress {
		return nil, false
	}
	b.attempts[sha256.Sum256(nonce)] = enrollAttempt{pubKey: pubKey, shared: shared, expires: now.Add(enrollAttemptLifetime), addr: addr}
	return nonce, true
}

// takeResult is what take decided.
type takeResult int

const (
	attemptTaken       takeResult = iota
	attemptNotProven              // no such attempt, expired, or a wrong key or proof
	attemptAddressBusy            // proven, but this address used its calls; kept
	attemptOverBudget             // proven, but the cap for everyone is reached; kept
)

// take consumes the attempt for nonce when it was begun for pubKey, has not
// expired and proof is HMAC-SHA256 over the raw nonce bytes keyed by the
// X25519 shared secret, and the limits on calls to Multies allow one more:
// first the caller's address's own limit, then the cap for everyone, so a
// request refused for its proof or by its address's limit never uses the
// shared cap. A wrong key or proof leaves the attempt to its owner, and so
// does either limit: only a call that will be made uses it up.
func (b *multiesBridge) take(nonce []byte, pubKey, proof, addr string) takeResult {
	key := sha256.Sum256(nonce)
	b.mu.Lock()
	defer b.mu.Unlock()
	a, ok := b.attempts[key]
	if !ok {
		return attemptNotProven
	}
	now := b.now()
	if !a.expires.After(now) {
		delete(b.attempts, key)
		return attemptNotProven
	}
	if a.pubKey != pubKey || !proofMatches(a.shared, nonce, proof) {
		return attemptNotProven
	}
	giveBack, ok := b.addrCalls.reserve(addr, now)
	if !ok {
		return attemptAddressBusy
	}
	if !b.calls.AllowN(now, 1) {
		giveBack()
		return attemptOverBudget
	}
	delete(b.attempts, key)
	return attemptTaken
}

func proofMatches(shared, nonce []byte, proof string) bool {
	got, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(proof, "="))
	if err != nil || len(got) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, shared)
	mac.Write(nonce)
	return hmac.Equal(got, mac.Sum(nil))
}

// serviceAuthorized checks the bearer Multies sends, in constant time.
func (b *multiesBridge) serviceAuthorized(r *http.Request) bool {
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+b.secret)) == 1
}

// readBody reads at most limit bytes of a request body.
func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	defer r.Body.Close()
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	return raw, err == nil
}

func (s *Server) handleMultiesConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeErr(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	if s.multies == nil {
		writeJSON(w, http.StatusOK, map[string]bool{"enabled": false})
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Enabled    bool   `json:"enabled"`
		MultiesURL string `json:"multies_url"`
	}{true, s.multies.url})
}

func (s *Server) handleMultiesBegin(w http.ResponseWriter, r *http.Request) {
	if s.multies == nil {
		notFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	raw, ok := readBody(w, r, 4<<10)
	var body struct {
		PubKey string `json:"pubkey"`
	}
	if !ok || multies.DecodeStrict(raw, &body) != nil {
		writeErr(w, http.StatusBadRequest, "Send the device's public key as pubkey, and nothing else.")
		return
	}
	shared, ok := x25519Shared(body.PubKey)
	if !ok {
		writeErr(w, http.StatusBadRequest, ErrBadPubKey.Error())
		return
	}
	nonce, ok := s.multies.begin(body.PubKey, shared.secret, limiterKey(s.clientAddress(r)))
	if !ok {
		s.metrics.bump(&s.metrics.RateLimited)
		w.Header().Set("Retry-After", "60")
		writeErr(w, http.StatusTooManyRequests, "Too many devices are joining right now. Try again in a minute.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"nonce":      base64.RawURLEncoding.EncodeToString(nonce),
		"server_key": base64.RawURLEncoding.EncodeToString(shared.serverKey),
	})
}

type x25519Result struct {
	secret    []byte
	serverKey []byte
}

// x25519Shared makes a fresh server key for one attempt and its shared
// secret with the device's WireGuard public key. A key that is not a
// canonical 32-byte value, or a low-order point (all-zero result), fails.
func x25519Shared(pubKey string) (x25519Result, bool) {
	if !validPubKey(pubKey) {
		return x25519Result{}, false
	}
	raw, _ := base64.StdEncoding.DecodeString(pubKey)
	device, err := ecdh.X25519().NewPublicKey(raw)
	if err != nil {
		return x25519Result{}, false
	}
	server, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return x25519Result{}, false
	}
	shared, err := server.ECDH(device)
	if err != nil {
		return x25519Result{}, false
	}
	return x25519Result{secret: shared, serverKey: server.PublicKey().Bytes()}, true
}

// multiesEnrollBody is POST /api/multies/enroll. Exactly one of Handoff and
// AddCode is set.
type multiesEnrollBody struct {
	PubKey     string `json:"pubkey"`
	Name       string `json:"name"`
	DeviceName string `json:"device_name"`
	Platform   string `json:"platform"`
	Nonce      string `json:"nonce"`
	Proof      string `json:"proof"`
	Handoff    *struct {
		Code        string `json:"code"`
		Verifier    string `json:"verifier"`
		WorkspaceID string `json:"workspace_id"`
		State       string `json:"state"`
		Challenge   string `json:"challenge"`
		RedirectURI string `json:"redirect_uri"`
	} `json:"handoff"`
	AddCode string `json:"add_code"`
}

// multiesEnrollResponse is netmap.JoinResponse with the two names the app
// shows.
type multiesEnrollResponse struct {
	netmap.JoinResponse
	WorkspaceName string `json:"workspace_name"`
	OwnerName     string `json:"owner_name"`
}

// Sentences the app may show. None carries anything from Multies.
const (
	enrollUnreadable  = "This request could not be read. Update Mnet and try again."
	enrollOneWay      = "Send either the Multies sign-in or the code from Multies, not both."
	enrollNotProven   = "This device could not be confirmed. Start again."
	enrollNotApproved = "Multies did not approve this device. Start again."
	enrollCodeRefused = "This code no longer works. Make a new one in Multies."
	// Multies answered that an operator has not turned Mnet on for the workspace.
	enrollWorkspaceOff = "Mnet is not turned on for this workspace."
	enrollUnreachable  = "Can't reach Multies right now. Try again."
	enrollNotSaved     = "The device could not be saved. Try again later."
	enrollBusy         = "Too many devices are joining right now. Try again in a minute."
)

func (s *Server) handleMultiesEnroll(w http.ResponseWriter, r *http.Request) {
	b := s.multies
	if b == nil {
		notFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	refuse := func(code int, reason, msg string) {
		s.audit(r, "multies_enroll", "", reason, false)
		s.metrics.bump(&s.metrics.MultiesEnrollFailed)
		if code == http.StatusServiceUnavailable {
			w.Header().Set("Retry-After", "10")
		}
		writeErr(w, code, msg)
	}
	raw, ok := readBody(w, r, 16<<10)
	var body multiesEnrollBody
	if !ok || multies.DecodeStrict(raw, &body) != nil {
		refuse(http.StatusForbidden, "unreadable request", enrollUnreadable)
		return
	}
	if (body.Handoff == nil) == (body.AddCode == "") {
		refuse(http.StatusForbidden, "not exactly one of handoff and add_code", enrollOneWay)
		return
	}
	nonce, err := base64.RawURLEncoding.Strict().DecodeString(body.Nonce)
	if !validPubKey(body.PubKey) || err != nil || len(nonce) != 32 || body.Proof == "" {
		refuse(http.StatusForbidden, "malformed key, nonce or proof", enrollUnreadable)
		return
	}
	pub, _ := base64.StdEncoding.DecodeString(body.PubKey)
	req := multies.EnrollmentRequest{DeviceKey: multies.DeviceKeyFor(pub), DeviceName: body.DeviceName, Platform: body.Platform, AddCode: body.AddCode}
	if h := body.Handoff; h != nil {
		req.Handoff = &multies.Handoff{Code: h.Code, Verifier: h.Verifier, WorkspaceID: h.WorkspaceID, State: h.State, Challenge: h.Challenge, RedirectURI: h.RedirectURI}
	}
	// A request that cannot succeed must not use up the device's attempt.
	if !req.Valid() {
		refuse(http.StatusForbidden, "request out of bounds", enrollUnreadable)
		return
	}
	switch result := b.take(nonce, body.PubKey, body.Proof, limiterKey(s.clientAddress(r))); result {
	case attemptNotProven:
		refuse(http.StatusForbidden, "key possession not proven", enrollNotProven)
		return
	case attemptAddressBusy, attemptOverBudget:
		reason := "over this address's limit on calls to Multies"
		if result == attemptOverBudget {
			reason = "over the cap on calls to Multies for everyone"
		}
		s.audit(r, "multies_enroll", "", reason, false)
		s.metrics.bump(&s.metrics.RateLimited)
		w.Header().Set("Retry-After", "30")
		writeErr(w, http.StatusTooManyRequests, enrollBusy)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), multiesEnrollTimeout)
	enr, err := b.policy.AuthorizeEnrollment(ctx, req)
	cancel()
	if errors.Is(err, multies.ErrUnavailable) {
		refuse(http.StatusServiceUnavailable, "Multies unreachable", enrollUnreachable)
		return
	}
	if errors.Is(err, multies.ErrWorkspaceOff) {
		refuse(http.StatusForbidden, "Mnet not turned on for the workspace", enrollWorkspaceOff)
		return
	}
	if err != nil {
		if body.AddCode != "" {
			refuse(http.StatusForbidden, "Multies refused the add code", enrollCodeRefused)
			return
		}
		refuse(http.StatusForbidden, "Multies did not approve", enrollNotApproved)
		return
	}
	done, err := s.store.EnrollMulties(MultiesEnrollment{
		WorkspaceID: enr.WorkspaceID, WorkspaceName: enr.WorkspaceName, EnrollmentID: enr.EnrollmentID,
		OwnerID: enr.UserID, OwnerName: enr.UserName, DeviceName: enr.DeviceName, Platform: enr.Platform,
		Name: body.Name, PubKey: body.PubKey,
	})
	if err != nil {
		// The cause can name the state path; it stays in the server log.
		log.Printf("multies enroll: %v", err)
		refuse(http.StatusInternalServerError, "not saved", enrollNotSaved)
		return
	}
	if done.Reenrolled {
		// The old credential's relay connection must not outlive it.
		s.hub.Detach(done.Node.ID)
	}
	s.audit(r, "multies_enroll", done.Node.Name, done.Network.Name+": "+enr.EnrollmentID, true)
	s.metrics.bump(&s.metrics.MultiesEnrollOK)
	// A device enrolled during a pause waits for a successful check; ask now.
	select {
	case b.kick <- struct{}{}:
	default:
	}
	writeJSON(w, http.StatusOK, multiesEnrollResponse{JoinResponse: done.Response, WorkspaceName: done.Network.WorkspaceName, OwnerName: done.Node.OwnerName})
}

// serviceGate answers a Multies service call that is off or not
// authenticated. Failed attempts are rate limited per address.
func (s *Server) serviceGate(w http.ResponseWriter, r *http.Request, method string) bool {
	if s.multies == nil {
		notFound(w, r)
		return false
	}
	if r.Method != method {
		writeErr(w, http.StatusMethodNotAllowed, method+" only")
		return false
	}
	if !s.multies.serviceAuthorized(r) {
		if !s.serviceAuthLim.allow(limiterKey(s.clientAddress(r))) {
			s.metrics.bump(&s.metrics.RateLimited)
			w.Header().Set("Retry-After", "60")
			writeErr(w, http.StatusTooManyRequests, "rate limited; retry later")
			return false
		}
		s.audit(r, "multies_service_auth", "", r.URL.Path, false)
		writeErr(w, http.StatusUnauthorized, "the Multies service secret is required")
		return false
	}
	return true
}

var serviceIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

func (s *Server) handleMultiesPresence(w http.ResponseWriter, r *http.Request) {
	if !s.serviceGate(w, r, http.MethodGet) {
		return
	}
	workspace := r.URL.Query().Get("workspace_id")
	if !serviceIDPattern.MatchString(workspace) {
		writeErr(w, http.StatusBadRequest, "workspace_id is required")
		return
	}
	type device struct {
		EnrollmentID string `json:"enrollment_id"`
		Online       bool   `json:"online"`
		LastSeenMS   int64  `json:"last_seen_ms"`
		MeshIP       string `json:"mesh_ip"`
	}
	online := map[string]bool{}
	if s.hub != nil {
		online = s.hub.OnlineNodes()
	}
	devices := []device{}
	for _, d := range s.store.MultiesDevices(workspace) {
		var seen int64
		if !d.LastSeen.IsZero() {
			seen = d.LastSeen.UnixMilli()
		}
		devices = append(devices, device{EnrollmentID: d.EnrollmentID, Online: online[d.NodeID], LastSeenMS: seen, MeshIP: d.IPv4})
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (s *Server) handleMultiesRevoked(w http.ResponseWriter, r *http.Request) {
	if !s.serviceGate(w, r, http.MethodPost) {
		return
	}
	raw, ok := readBody(w, r, 64<<10)
	var body struct {
		EnrollmentIDs []string `json:"enrollment_ids"`
	}
	if !ok || multies.DecodeStrict(raw, &body) != nil || body.EnrollmentIDs == nil || len(body.EnrollmentIDs) > maxRevokedIDs {
		writeErr(w, http.StatusBadRequest, "Send enrollment_ids, a list of at most 1000 enrollment IDs, and nothing else.")
		return
	}
	for _, id := range body.EnrollmentIDs {
		if !serviceIDPattern.MatchString(id) {
			writeErr(w, http.StatusBadRequest, "An enrollment ID is not valid.")
			return
		}
	}
	// Denied at once in memory; the removal is saved now or by a later
	// check round.
	denied := s.store.DenyMulties(body.EnrollmentIDs)
	s.denyNow(r, "multies_revoked_deny", denied)
	removed, err := s.store.RemoveMultiesEnrollments(body.EnrollmentIDs)
	if err != nil {
		log.Printf("multies revoked: removal not saved; the devices stay denied and the next check round tries again: %v", err)
	}
	// Multies asked for this, so it is not told back that they left.
	s.dropRemoved(r, "multies_revoked", removed, &s.metrics.MultiesRevoked)
	writeJSON(w, http.StatusOK, map[string]int{"removed": len(denied)})
}

// denyNow closes the relay connections of devices Multies just denied and
// records each denial.
func (s *Server) denyNow(r *http.Request, event string, denied []RemovedNode) {
	for _, n := range denied {
		if s.hub != nil {
			s.hub.Detach(n.ID)
		}
		s.audit(r, event, n.Name, n.ID+": "+n.EnrollmentID, true)
	}
}

// dropRemoved closes the relay connections of removed devices and records
// each removal.
func (s *Server) dropRemoved(r *http.Request, event string, removed []RemovedNode, counter *int64) {
	for _, n := range removed {
		if s.hub != nil {
			s.hub.Detach(n.ID)
		}
		s.audit(r, event, n.Name, n.ID+": "+n.EnrollmentID, true)
		s.metrics.bump(counter)
	}
}

// RunMultiesRecheck asks Multies about every Multies-enrolled device every
// interval, and right after an enrollment, until ctx ends. It does nothing
// when Multies is not configured.
func (s *Server) RunMultiesRecheck(ctx context.Context, every time.Duration) {
	if s.multies == nil {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		// Not while the state is loading or another server holds it: its
		// removals would be refused, and loading runs its own round.
		if s.stateServing() {
			s.multiesRecheck(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.multies.kick:
		}
	}
}

// multiesRecheck is one round. Devices whose key expired are removed and
// Multies is told they left. Every other Multies-enrolled device is asked
// about in batches of MaxCheckBatch; one is removed only when a 2xx answer
// explicitly says it is not allowed. A batch that gets no usable answer, or
// says allowed for another owner or workspace than the device enrolled
// with, removes nothing and counts as unanswered. When no round has had
// every batch answered for MultiesOutageLimit, these devices are paused
// until one does.
func (s *Server) multiesRecheck(ctx context.Context) {
	b := s.multies
	b.checking.Lock()
	defer b.checking.Unlock()
	now := b.now()
	s.sweepExpiredMulties(nil)

	targets := s.store.MultiesTargets()
	byEnrollment := map[string][]MultiesTarget{}
	var ids []string
	for _, t := range targets {
		if _, seen := byEnrollment[t.EnrollmentID]; !seen {
			ids = append(ids, t.EnrollmentID)
		}
		byEnrollment[t.EnrollmentID] = append(byEnrollment[t.EnrollmentID], t)
	}
	reached := true
	var deny, allowedIDs []string
	sharing := map[string]*multies.Sharing{}
	var renew []MultiesTarget
	for start := 0; start < len(ids); start += multies.MaxCheckBatch {
		batch := ids[start:min(start+multies.MaxCheckBatch, len(ids))]
		results, err := b.service.Check(ctx, batch)
		if err != nil {
			reached = false
			s.metrics.bump(&s.metrics.MultiesChecksFailed)
			log.Printf("multies check: %v", err)
			continue
		}
		unexpected := false
		var allowed []MultiesTarget
		for _, id := range batch {
			result := results[id]
			if !result.Allowed {
				deny = append(deny, id)
				continue
			}
			for _, t := range byEnrollment[id] {
				if result.UserID != t.OwnerID || result.WorkspaceID != t.WorkspaceID {
					unexpected = true
				}
			}
			allowed = append(allowed, byEnrollment[id]...)
		}
		if unexpected {
			// Allowed, but for another owner or workspace than the device
			// enrolled with. Not a decision to act on: the batch counts as
			// unanswered, so a lasting disagreement ends in the pause, and
			// nothing in it is renewed.
			reached = false
			s.metrics.bump(&s.metrics.MultiesChecksFailed)
			log.Printf("multies check: an allowed enrollment names another owner or workspace than it enrolled with")
			continue
		}
		renew = append(renew, allowed...)
		for _, t := range allowed {
			allowedIDs = append(allowedIDs, t.EnrollmentID)
			if sh := results[t.EnrollmentID].Sharing; sh != nil {
				sharing[t.EnrollmentID] = sh
			}
		}
	}
	if len(allowedIDs) > 0 {
		// Allowed again: a denial of these, if any, is over.
		s.store.AllowMulties(allowedIDs)
	}
	if len(deny) > 0 {
		// Denied now, saved or not.
		s.denyNow(nil, "multies_recheck_deny", s.store.DenyMulties(deny))
	}
	// Every denial whose removal is not stored yet is tried again, also when
	// Multies did not answer this round.
	if pending := s.store.DeniedMulties(); len(pending) > 0 {
		removed, err := s.store.RemoveMultiesEnrollments(pending)
		if err != nil {
			log.Printf("multies check: removal not saved; the devices stay denied and it is tried again next round: %v", err)
		}
		// Multies decided this, so it is not told back that they left.
		s.dropRemoved(nil, "multies_recheck_remove", removed, &s.metrics.MultiesRecheckRemoved)
	}
	// Devices that left while their removal could not be stored, and the
	// left notices Multies has not accepted: tried again every round, also
	// when Multies did not answer the checks.
	if removed, err := s.store.RemoveDepartedMulties(); err != nil {
		log.Printf("multies check: the removal of devices that left is not saved; tried again next round: %v", err)
	} else if len(removed) > 0 {
		log.Printf("multies check: stored the removal of %d devices that left", len(removed))
	}
	// Before anybody is confirmed below, so that a restored device never
	// meets a peer its owner has stopped sharing with. Also stores what an
	// earlier round or a notice from Multies could not.
	s.store.ApplySharing(sharing)
	for id := range sharing {
		s.multies.views.forget(id)
	}
	if err := s.store.SaveSharing(); err != nil {
		log.Printf("multies check: what devices share is in force but not saved; tried again next round: %v", err)
	}
	s.retryLeft(ctx)
	if len(renew) > 0 && ctx.Err() == nil {
		// Multies keeps deciding about these devices, so their keys do not
		// run out by age. Saved only when one is in its last half.
		if _, err := s.store.RenewMultiesExpiry(renew); err != nil {
			log.Printf("multies check: key renewal not saved: %v", err)
		}
	}
	// Restored devices are confirmed only by an answer about them: the
	// allowed devices of the batches Multies answered usably, also when the
	// round ran out of time after them.
	s.store.ConfirmMulties(renew)
	if ctx.Err() != nil {
		return
	}
	b.mu.Lock()
	if reached {
		b.lastOK = now
	}
	stale := now.Sub(b.lastOK) >= MultiesOutageLimit
	b.mu.Unlock()
	s.setMultiesHold(stale)
}

func (s *Server) setMultiesHold(hold bool) {
	changed, nodes := s.store.SetMultiesHold(hold)
	if !changed {
		return
	}
	if hold {
		log.Printf("multies: no successful check for %s; devices enrolled through Multies are paused until one succeeds", MultiesOutageLimit)
		s.audit(nil, "multies_hold", "", "devices paused: Multies not confirmed", true)
		for _, id := range nodes {
			if s.hub != nil {
				s.hub.Detach(id)
			}
		}
		return
	}
	log.Printf("multies: check succeeded; devices enrolled through Multies resume")
	s.audit(nil, "multies_resume", "", "devices resumed", true)
}

// sweepExpiredMulties removes Multies-enrolled devices whose key expired
// and tells Multies they left.
func (s *Server) sweepExpiredMulties(r *http.Request) {
	removed, err := s.store.RemoveExpiredMulties()
	if err != nil {
		log.Printf("multies: expired devices not removed: %v", err)
		return
	}
	s.dropRemoved(r, "multies_expired_remove", removed, &s.metrics.MultiesExpiredRemoved)
	var ids []string
	for _, n := range removed {
		ids = append(ids, n.EnrollmentID)
	}
	s.multiesLeft(ids)
}

// multiesLeft tells Multies, in the background, that these enrollments
// ended on the Mnet side. Each batch is tried up to len(leftDelays) times
// at once; one Multies did not answer stays pending and every check round
// tries it again (retryLeft) until Multies accepts it. A refusal is not
// retried.
func (s *Server) multiesLeft(ids []string) {
	b := s.multies
	if b == nil || len(ids) == 0 {
		return
	}
	ids = append([]string(nil), ids...)
	b.leftWG.Add(1)
	go func() {
		defer b.leftWG.Done()
		for start := 0; start < len(ids); start += multies.MaxCheckBatch {
			batch := ids[start:min(start+multies.MaxCheckBatch, len(ids))]
			var err error
			for _, delay := range b.leftDelays {
				if delay > 0 {
					time.Sleep(delay)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				_, err = b.service.Left(ctx, batch)
				cancel()
				if err == nil || !errors.Is(err, multies.ErrUnavailable) {
					break
				}
			}
			if err != nil {
				s.metrics.bump(&s.metrics.MultiesLeftFailed)
				s.audit(nil, "multies_left_notify", "", strings.Join(batch, ","), false)
				if errors.Is(err, multies.ErrUnavailable) {
					log.Printf("multies left: %v; tried again every check round", err)
					b.mu.Lock()
					for _, id := range batch {
						b.leftPending[id] = true
					}
					b.mu.Unlock()
					continue
				}
				log.Printf("multies left: %v", err)
				continue
			}
			s.metrics.bump(&s.metrics.MultiesLeftSent)
		}
	}()
}

func (b *multiesBridge) forgetLeft(ids []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, id := range ids {
		delete(b.leftPending, id)
	}
}

// retryLeft sends every left notice whose first tries Multies did not
// answer, once, in batches. A check round calls it, so a notice is tried
// until Multies accepts it, not only for the first minute.
func (s *Server) retryLeft(ctx context.Context) {
	b := s.multies
	b.mu.Lock()
	pending := make([]string, 0, len(b.leftPending))
	for id := range b.leftPending {
		pending = append(pending, id)
	}
	b.mu.Unlock()
	sort.Strings(pending)
	for start := 0; start < len(pending); start += multies.MaxCheckBatch {
		batch := pending[start:min(start+multies.MaxCheckBatch, len(pending))]
		_, err := b.service.Left(ctx, batch)
		if err != nil && errors.Is(err, multies.ErrUnavailable) {
			log.Printf("multies left: %d notices still not accepted; tried again next round: %v", len(pending), err)
			return
		}
		if err != nil {
			log.Printf("multies left: %v", err)
		} else {
			s.metrics.bump(&s.metrics.MultiesLeftSent)
		}
		b.forgetLeft(batch)
	}
}
