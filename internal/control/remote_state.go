package control

// The registry kept by Multies (-state-store multies, contract Addendum 2).
// The free host this server runs on loses its files on every redeploy,
// restart and idle sleep, so the whole registry is stored in Multies as one
// sealed blob, written through on every durable change.
//
// A change is durable when it changes the registry with each device's
// last_seen and endpoints left out; it is stored before the reply. Other
// changes (volatile) travel with the next durable write, or with a flush
// at most every 10 minutes and once on SIGTERM.
//
// Writes are fenced: each names the generation it replaces, and an instance
// first claims the state (raising the epoch) before it writes or serves.
// An instance whose write meets a newer epoch is superseded; one whose
// write meets another generation reloads.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"fintex.au/mnet/internal/netmap"
)

// stateMode is where the server is with the stored state.
type stateMode int

const (
	// modeLoading: no registry yet, or one being confirmed.
	modeLoading stateMode = iota
	modeReady
	// modeSuperseded: another instance claimed the state.
	modeSuperseded
)

func (m stateMode) String() string {
	switch m {
	case modeReady:
		return "ready"
	case modeSuperseded:
		return "superseded"
	}
	return "loading"
}

const (
	// stateFailFast is how long durable changes fail at once, without
	// asking Multies, after an unreachable answer.
	stateFailFast = 5 * time.Second
	// stateClaimTries bounds claims answered with a conflict in a row.
	stateClaimTries = 3
	// StateFlushInterval is the longest volatile changes wait for a save.
	StateFlushInterval = 10 * time.Minute
	// stateSupersededWait is how long a superseded server answers "try
	// again" before a request makes it load the state again.
	stateSupersededWait = 120 * time.Second
	// stateSaveBudget and stateSaveRefill bound durable saves that begin on
	// POST /api/join and POST /api/leave: 60 at once, then one every 30 s.
	stateSaveBudget = 60
	stateSaveRefill = 30 * time.Second
)

var (
	// ErrSaveBudget refuses a join or leave whose save would exceed the save
	// budget. Nothing was changed.
	ErrSaveBudget = errors.New("too many devices joined or left in a short time; try again in a minute")
	// ErrMultiesUnconfirmed refuses a device restored from the stored state
	// until a check with Multies has confirmed it.
	ErrMultiesUnconfirmed = errors.New("Multies has not confirmed this device since the server started")
	errStateNotServing    = errors.New("this server does not hold the current state right now")
)

var defaultStateBackoff = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

// RemoteStateOptions configures -state-store multies.
type RemoteStateOptions struct {
	MultiesURL    string
	MultiesSecret string
	// Scope names this deployment's state in Multies.
	Scope string
	// Key is MNET_STATE_KEY; PreviousKey is MNET_STATE_KEY_PREVIOUS, read
	// only, or "".
	Key, PreviousKey string
	// DefaultNetwork is created when Multies holds no state and the state
	// file gives no network.
	DefaultNetwork string
	// InitForce is MNET_STATE_INIT_FORCE=1.
	InitForce bool
	// AcceptGeneration is MNET_STATE_ACCEPT_GENERATION: the generation
	// sealed inside a kept blob an operator restored as the newest row.
	// 0 when not set.
	AcceptGeneration int64
}

// usageMeter counts awake seconds in the current UTC month, a lower bound
// carried across restarts in the stored state.
type usageMeter struct {
	month  string
	banked int64
	since  time.Time
}

func (u *usageMeter) at(now time.Time) stateUsage {
	now = now.UTC()
	month := now.Format("2006-01")
	if month != u.month {
		start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		u.month, u.banked = month, 0
		if u.since.Before(start) {
			u.since = start
		}
	}
	awake := u.banked
	if d := now.Sub(u.since); d > 0 {
		awake += int64(d / time.Second)
	}
	return stateUsage{Month: month, AwakeS: awake}
}

// adopt takes the stored count when it is larger than this process's own.
func (u *usageMeter) adopt(saved stateUsage, now time.Time) {
	current := u.at(now)
	if saved.Month == current.Month && saved.AwakeS > current.AwakeS {
		u.banked, u.since = saved.AwakeS, now.UTC()
	}
}

// remoteState is the store's side of -state-store multies. Its mu is a
// leaf: taken after the store's locks, never held during I/O.
type remoteState struct {
	client *stateClient
	keys   stateKeys
	scope  string
	writer string
	now    func() time.Time

	dataPath         string
	defaultNetwork   string
	initForce        bool
	acceptGeneration int64 // MNET_STATE_ACCEPT_GENERATION, 0 when not set
	backoff          []time.Duration
	budget           *rate.Limiter
	maxChars         int // the largest blob sent to grow the registry: stateMaxChars

	mu             sync.Mutex
	mode           stateMode
	loaded         bool // a registry from (or for) the store is held; writes may happen
	claimed        bool
	booting        bool
	generation     int64
	epoch          int64
	savedHash      [32]byte
	lastSavedAt    time.Time
	saveFailures   int64
	blobChars      int
	budgetRefused  int64
	failFastUntil  time.Time
	supersededAt   time.Time
	lastMissingLog time.Time
	lastSizeWarn   time.Time
	usage          usageMeter

	// Signals to the server, each run in its own goroutine: never from
	// under a lock it might need.
	onSuperseded func()
	onReload     func()
	onReplaced   func()
}

// NewRemoteStore makes a store whose registry Multies keeps. It starts
// empty and loading; the server loads it (Server.RunStateStore). path is
// the -data path: never written, read once when Multies holds no state,
// and the name the audit log is kept beside.
func NewRemoteStore(path string, o RemoteStateOptions) (*Store, error) {
	if o.MultiesURL == "" || o.MultiesSecret == "" {
		return nil, errors.New("-state-store multies needs -multies-url and the Multies service secret (MNET_MULTIES_SECRET)")
	}
	if o.Key == "" {
		return nil, errors.New("-state-store multies needs MNET_STATE_KEY: 32 random bytes written as base64url without padding")
	}
	current, err := parseStateKey(o.Key)
	if err != nil {
		return nil, fmt.Errorf("MNET_STATE_KEY: %w", err)
	}
	keys := stateKeys{current: current}
	if o.PreviousKey != "" {
		if keys.previous, err = parseStateKey(o.PreviousKey); err != nil {
			return nil, fmt.Errorf("MNET_STATE_KEY_PREVIOUS: %w", err)
		}
	}
	if o.Scope == "" {
		return nil, errors.New("-state-store multies needs -state-scope (or MNET_STATE_SCOPE), the name of this deployment's state in Multies, for example the control server's host name")
	}
	if !ValidStateScope(o.Scope) {
		return nil, errors.New("the state scope must be 1 to 63 lowercase letters, digits, dots and dashes, starting with a letter or digit; set -state-scope")
	}
	client, err := newStateClient(o.MultiesURL, o.MultiesSecret, o.Scope)
	if err != nil {
		return nil, fmt.Errorf("multies: %w", err)
	}
	if o.DefaultNetwork != "" {
		if _, err := cleanName(o.DefaultNetwork); err != nil {
			return nil, fmt.Errorf("-default-network: %w", err)
		}
	}
	s := &Store{
		path:        path,
		pending:     PendingPolicy{MaxPerNetwork: DefaultMaxPendingPerNetwork, MaxAge: DefaultPendingMaxAge},
		changedAt:   map[string]int64{},
		watchers:    map[string]map[chan struct{}]bool{},
		data:        emptyStoreData(),
		unconfirmed: map[string]bool{},
	}
	s.remote = &remoteState{
		client:           client,
		keys:             keys,
		scope:            o.Scope,
		writer:           newStateID(),
		now:              time.Now,
		dataPath:         path,
		defaultNetwork:   o.DefaultNetwork,
		initForce:        o.InitForce,
		acceptGeneration: o.AcceptGeneration,
		backoff:          defaultStateBackoff,
		budget:           rate.NewLimiter(rate.Every(stateSaveRefill), stateSaveBudget),
		maxChars:         stateMaxChars,
		usage:            usageMeter{since: time.Now().UTC()},
	}
	return s, nil
}

// StateStore names the store: "file" or "multies".
func (s *Store) StateStore() string {
	if s.remote == nil {
		return "file"
	}
	return "multies"
}

func (r *remoteState) currentMode() stateMode {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mode
}

// prepareWrite runs under the write lock before a change reads anything:
// a change is allowed only while a registry is held and this server is not
// superseded, and the first change claims the state.
func (r *remoteState) prepareWrite(s *Store) error {
	r.mu.Lock()
	loaded, mode, claimed := r.loaded, r.mode, r.claimed
	r.mu.Unlock()
	if !loaded || mode == modeSuperseded {
		return saveError{errStateNotServing}
	}
	if claimed {
		return nil
	}
	return r.claim(s)
}

// claim stores the registry this server holds with X-Mnet-State-Claim, on
// the generation it loaded. A conflict means another write landed since:
// read again, take that registry, claim again, at most stateClaimTries
// times. Caller holds the write lock and not mu; no change is pending, so
// taking the newer registry loses nothing that was acknowledged.
func (r *remoteState) claim(s *Store) error {
	for attempt := 1; ; attempt++ {
		s.mu.Lock()
		err := r.putLocked(s, putClaim, s.durableHashLocked())
		s.mu.Unlock()
		if err == nil {
			return nil
		}
		if stateKindOf(err) != stateConflict || attempt >= stateClaimTries {
			return saveError{err}
		}
		read, err := r.client.get(context.Background(), false)
		if err != nil {
			return saveError{err}
		}
		if !read.exists {
			return saveError{errStateUnreadable}
		}
		data, usage, _, err := r.open(read)
		if err != nil {
			return saveError{err}
		}
		s.mu.Lock()
		s.replaceLocked(data)
		r.adoptLocked(s, read.generation, read.epoch, usage, len(read.blob))
		s.mu.Unlock()
		r.signal(r.onReplaced)
	}
}

// open decrypts and checks a stored registry. It must have been sealed for
// the generation Multies stores it as. The one exception is the
// generation an operator names in MNET_STATE_ACCEPT_GENERATION to restore
// a kept blob; accepted reports that it was taken that way.
func (r *remoteState) open(read stateRead) (data storeData, usage stateUsage, accepted bool, err error) {
	env, previous, err := openState(r.keys, r.scope, read.blob, read.generation)
	if err != nil && !errors.Is(err, errStateKeyMismatch) && r.acceptGeneration > 0 && r.acceptGeneration != read.generation {
		if named, p, err2 := openState(r.keys, r.scope, read.blob, r.acceptGeneration); err2 == nil {
			log.Printf("state: the newest stored state was sealed as generation %d and is stored as generation %d; loading it because MNET_STATE_ACCEPT_GENERATION names it. Remove that setting once the server is ready", r.acceptGeneration, read.generation)
			env, previous, err, accepted = named, p, nil, true
		}
	}
	if err != nil {
		return storeData{}, stateUsage{}, false, err
	}
	data, err = loadStateData(env.Data)
	if err != nil {
		return storeData{}, stateUsage{}, false, errStateUnreadable
	}
	if previous {
		log.Printf("state: read with MNET_STATE_KEY_PREVIOUS; the next save uses MNET_STATE_KEY")
	}
	return data, env.Usage, accepted, nil
}

// adoptLocked records that the store now holds the registry stored as
// generation gen (0: nothing stored yet), chars characters sealed. Caller
// holds mu.
func (r *remoteState) adoptLocked(s *Store, gen, epoch int64, usage stateUsage, chars int) {
	hash := [32]byte{}
	if gen > 0 {
		hash = s.durableHashLocked()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation, r.epoch, r.claimed, r.loaded, r.savedHash, r.blobChars = gen, epoch, false, true, hash, chars
	r.usage.adopt(usage, r.now())
}

func (r *remoteState) signal(f func()) {
	if f != nil {
		go f()
	}
}

type putKind int

const (
	putWrite putKind = iota // a normal write, retried once
	putClaim                // a claim, retried once
	putFinal                // the flush on SIGTERM: one try
)

// putLocked stores the registry as the next generation. Caller holds the
// write lock and mu; mu is released while the blob is sealed and sent, and
// held again on return. On success the stored numbers are recorded; on
// failure the caller rolls back. A superseded answer or a conflict on a
// normal write changes the mode and wakes every long poll.
func (r *remoteState) putLocked(s *Store, kind putKind, hash [32]byte) error {
	now := r.now()
	r.mu.Lock()
	base, epoch, failFast, lastChars := r.generation, r.epoch, r.failFastUntil, r.blobChars
	usage := r.usage.at(now)
	r.mu.Unlock()
	// Claims too: otherwise every request to a server that has not claimed
	// yet would wait on the write lock for its own try while Multies is
	// down. Loading clears the window after a successful read.
	if now.Before(failFast) {
		return unreachableState(0, "Multies did not answer a moment ago")
	}
	view := s.storedViewLocked(true)
	data, err := json.Marshal(&view)
	if err != nil {
		return err
	}
	seq := s.volatileSeq
	s.mu.Unlock()
	gen, newEpoch, chars, err := r.send(kind, base, epoch, usage, data, now, lastChars)
	s.mu.Lock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil {
		r.generation, r.epoch = gen, newEpoch
		if kind == putClaim {
			r.claimed = true
		}
		r.savedHash, r.lastSavedAt, r.blobChars = hash, r.now(), chars
		s.savedSeq = seq
		return nil
	}
	r.saveFailures++
	switch stateKindOf(err) {
	case stateUnreachable:
		r.failFastUntil = r.now().Add(stateFailFast)
	case stateSuperseded:
		log.Printf("state: another server has taken over the stored state; this one stops serving and closes its relay connections")
		r.mode, r.supersededAt, r.claimed = modeSuperseded, r.now(), false
		s.bumpAllLocked()
		r.signal(r.onSuperseded)
	case stateConflict:
		if kind != putClaim {
			// An earlier write of this server was stored and its answer
			// lost: what this server holds is behind. Load again.
			log.Printf("state: the stored state is newer than this server's; loading it again")
			r.mode, r.loaded, r.claimed = modeLoading, false, false
			s.bumpAllLocked()
			r.signal(r.onReload)
		}
	}
	return err
}

// send seals and stores data on generation base. lastChars is the size
// of the registry stored last. No lock is held.
func (r *remoteState) send(kind putKind, base, epoch int64, usage stateUsage, data []byte, now time.Time, lastChars int) (int64, int64, int, error) {
	blob, err := sealState(r.keys.current, r.scope, stateEnvelope{Generation: base + 1, SavedAt: now.UnixMilli(), Usage: usage, Data: data})
	if err != nil {
		return 0, 0, 0, err
	}
	chars := len(blob)
	// A registry over the limit never blocks a change that makes it
	// smaller: a removal is still sent, and Multies decides.
	if chars > r.maxChars && chars >= lastChars {
		log.Printf("state: the sealed registry is %d characters, over the %d Multies accepts; the change was not saved", chars, r.maxChars)
		return 0, 0, chars, &stateCallError{Kind: stateRefused, Reason: "the registry is too large to store"}
	}
	if chars >= stateWarnChars {
		r.mu.Lock()
		warn := now.Sub(r.lastSizeWarn) >= time.Hour
		if warn {
			r.lastSizeWarn = now
		}
		r.mu.Unlock()
		if warn {
			log.Printf("state: the sealed registry is %d characters, %d%% of the %d Multies accepts", chars, chars*100/stateMaxChars, stateMaxChars)
		}
	}
	p := statePut{base: base, epoch: epoch, claim: kind == putClaim, writeID: newStateID(), writer: r.writer, blob: blob}
	tries := 2
	if kind == putFinal {
		tries = 1
	}
	var gen, newEpoch int64
	for try := 0; try < tries; try++ {
		gen, newEpoch, err = r.client.put(context.Background(), p)
		if err == nil || stateKindOf(err) != stateUnreachable {
			break
		}
	}
	return gen, newEpoch, chars, err
}

// commitLocked is the remote save of one change. Caller holds the write
// lock and mu. A change that leaves the durable registry as stored is
// volatile and only marks the state for the next save.
func (r *remoteState) commitLocked(s *Store, rollback func(), budgeted bool) error {
	hash := s.durableHashLocked()
	r.mu.Lock()
	same := hash == r.savedHash
	r.mu.Unlock()
	if same {
		s.volatileSeq++
		return nil
	}
	if budgeted && !r.budget.AllowN(r.now(), 1) {
		r.mu.Lock()
		r.budgetRefused++
		r.mu.Unlock()
		rollback()
		return ErrSaveBudget
	}
	if err := r.putLocked(s, putWrite, hash); err != nil {
		// mu was released during the write, so a map or the relay index may
		// have been built from the change. Undo it and make every device
		// fetch its map again.
		rollback()
		s.relayIndex = nil
		s.bumpAllLocked()
		return saveError{err}
	}
	return nil
}

// storedViewLocked is the registry as Multies keeps it: each device's
// endpoints left out (devices report them again within a minute), and its
// last-seen time and caps too unless keepSeen. Caller holds mu.
func (s *Store) storedViewLocked(keepSeen bool) storeData {
	view := s.data
	view.Nodes = make(map[string]*netmap.Node, len(s.data.Nodes))
	for id, n := range s.data.Nodes {
		c := *n
		if !keepSeen {
			c.LastSeen = time.Time{}
		} else {
			c.Caps = s.caps[id]
		}
		c.Endpoints = nil
		view.Nodes[id] = &c
	}
	view.RelayUse = nil
	if keepSeen {
		use, _, _ := s.relay.status()
		view.RelayUse = &use
	}
	return view
}

// durableHashLocked is SHA-256 of the registry with each device's
// last_seen and endpoints left out: what decides whether a change must be
// stored before its reply. Caller holds mu.
func (s *Store) durableHashLocked() [32]byte {
	view := s.storedViewLocked(false)
	h := sha256.New()
	if err := json.NewEncoder(h).Encode(&view); err != nil {
		// Not expected: the same registry is marshalled for every save.
		// A hash nobody stored makes the change durable.
		return sha256.Sum256([]byte(err.Error()))
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

// bumpAllLocked wakes every long poll and changes every network's map
// version. Caller holds mu.
func (s *Store) bumpAllLocked() {
	ids := map[string]bool{}
	for id := range s.data.Networks {
		ids[id] = true
	}
	for id := range s.watchers {
		ids[id] = true
	}
	for id := range ids {
		s.bumpLocked(id)
	}
}

// replaceLocked puts data in place of the registry. Devices enrolled
// through Multies in it start unconfirmed. Caller holds the write lock and
// mu.
func (s *Store) replaceLocked(data storeData) {
	s.relay.adopt(data.RelayUse)
	data.RelayUse = nil
	s.data = data
	s.takeCapsLocked()
	s.pairs = nil
	s.relayIndex = nil
	s.unconfirmed = map[string]bool{}
	for id, n := range s.data.Nodes {
		if n.EnrollmentID != "" {
			s.unconfirmed[id] = true
		}
	}
	s.savedSeq = s.volatileSeq
	s.bumpAllLocked()
}

// loadState puts a registry read from Multies (gen > 0) or made because
// Multies holds none (gen 0) in place, unclaimed.
func (s *Store) loadState(data storeData, gen, epoch int64, usage stateUsage, chars int) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replaceLocked(data)
	s.remote.adoptLocked(s, gen, epoch, usage, chars)
}

// ensureClaimed claims the stored state unless this server already has.
func (s *Store) ensureClaimed() error {
	end, err := s.beginWrite()
	if err != nil {
		return err
	}
	end()
	return nil
}

// FlushState stores volatile changes (last seen times and endpoints) when
// there are any. final is the flush on SIGTERM: one try. It does nothing
// for the state file, which every change already wrote.
func (s *Store) FlushState(final bool) error {
	if s.remote == nil {
		return nil
	}
	s.mu.Lock()
	dirty := s.volatileSeq != s.savedSeq
	s.mu.Unlock()
	if !dirty {
		return nil
	}
	end, err := s.beginWrite()
	if err != nil {
		return err
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.volatileSeq == s.savedSeq {
		return nil
	}
	kind := putWrite
	if final {
		kind = putFinal
	}
	if err := s.remote.putLocked(s, kind, s.durableHashLocked()); err != nil {
		return saveError{err}
	}
	return nil
}

// emptyStoreData is a registry with nothing in it.
func emptyStoreData() storeData {
	return storeData{
		PendingSince: map[string]time.Time{},
		Networks:     map[string]*netmap.Network{},
		Nodes:        map[string]*netmap.Node{},
		AuthKeys:     map[string]*netmap.AuthKey{},
		NodeTokens:   map[string]string{},
		NextIP:       map[string]int{},
	}
}

// initialData is the registry a server starts with when Multies holds
// none: the -data file when it exists and reads as a state, else empty,
// with -default-network when there is no network.
func (r *remoteState) initialData() storeData {
	data := emptyStoreData()
	if b, err := os.ReadFile(r.dataPath); err == nil {
		if loaded, err := loadStateData(b); err == nil {
			log.Printf("state: Multies holds no state; importing the state file")
			data = loaded
		} else {
			log.Printf("state: Multies holds no state and the state file could not be used; starting empty")
		}
	}
	if r.defaultNetwork != "" && len(data.Networks) == 0 {
		name, err := cleanName(r.defaultNetwork)
		if err == nil {
			n := &netmap.Network{ID: newID("net"), Name: name, CreatedAt: time.Now().UTC()}
			data.Networks[n.ID] = n
			log.Printf("state: created default network %q", name)
		}
	}
	return data
}

// loadStateData reads a state object the way Open reads the state file:
// a JSON object, the required maps not null, then the same repairs.
func loadStateData(b []byte) (storeData, error) {
	tmp := &Store{data: emptyStoreData()}
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return storeData{}, fmt.Errorf("store: expected a state object; file was not changed")
	}
	tmp.data.PendingSince = nil
	if err := json.Unmarshal(b, &tmp.data); err != nil {
		return storeData{}, fmt.Errorf("store: corrupt data file: %w", err)
	}
	if err := tmp.validateLoadedShape(); err != nil {
		return storeData{}, err
	}
	if tmp.data.PendingSince == nil {
		tmp.adoptLegacyPendingLocked()
	}
	tmp.pruneRouteApprovalsLocked()
	for _, n := range tmp.data.Nodes {
		if n.Sharing != nil && n.Sharing.Malformed {
			n.Sharing = nil // shares nothing until Multies says again
		}
	}
	return tmp.data, nil
}

// remoteStatus is the state's side of /admin/api/metrics and /healthz.
type remoteStatus struct {
	Mode          stateMode
	Generation    int64
	Epoch         int64
	LastSaved     time.Time
	SaveFailures  int64
	BlobChars     int
	BudgetRefused int64
	Awake         stateUsage
}

func (r *remoteState) status() remoteStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return remoteStatus{Mode: r.mode, Generation: r.generation, Epoch: r.epoch, LastSaved: r.lastSavedAt, SaveFailures: r.saveFailures, BlobChars: r.blobChars, BudgetRefused: r.budgetRefused, Awake: r.usage.at(r.now())}
}
