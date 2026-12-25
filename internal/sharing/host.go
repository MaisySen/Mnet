// Package sharing is what a device keeps for itself about who may use it:
// the Always allow list, which exists nowhere else, permissions its owner
// lowered here that the others have not confirmed yet, and what it still has
// to report. One Host serves every part of a process that works on the same
// state directory, so a change made by the app counts for the engine at once.
//
// The rules for Always allow (contract section 8): an entry admits nobody
// while anything is missing or unclear, and is deleted or lowered only by the
// owner here, by its end, or by a complete and current word from Multies.
package sharing

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/privatefs"
)

const (
	alwaysFile  = "always.json"
	reportsFile = "reports.json"
	viewFile    = "sharing.json"

	// MaxPersonAlways is the longest Always allow for another person.
	MaxPersonAlways = 90 * 24 * time.Hour
	maxEntries      = access.MaxGrants
	// clockSlack is how far back the clock may be set by itself, as when it
	// is corrected from the network, without entries with an end being held.
	clockSlack = time.Minute
	// seenEvery is how often the time is written down for entries with an end.
	seenEvery = time.Minute
	// loweredFor is how long a confirmed lowering still limits a newer
	// sharing that says more: longer than the minute check, so an older
	// answer on its way cannot raise it again for a moment.
	loweredFor = 2 * time.Minute

	// controlNow is what Control includes in this version: live touch, typing,
	// Back, Home, Recents and the notification shade. Lists written before
	// that say nothing (0): control was tap and scroll. Raise it when Control
	// comes to include more, and what was given before is asked for again.
	controlNow = 2
)

// Credential is what the device proves itself with to the control server.
type Credential struct{ Server, NodeID, Token string }

// Peer is one paired device as the host sees it.
type Peer struct {
	access.Device
	Key        string // WireGuard public key
	OwnerName  string
	DeviceName string
}

// entry is one Always allow.
type entry struct {
	Kind  string   `json:"kind"`
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Level string   `json:"level"`
	Until *int64   `json:"until"` // Unix milliseconds, null for no end
	Keys  []string `json:"keys"`  // the devices it covers
	Seen  int64    `json:"seen"`  // the latest time known, Unix milliseconds
	// Includes is the controlNow of the version that gave Control.
	Includes int `json:"includes,omitempty"`
	// Again: Control was given when it included less, so this is View until
	// the owner gives it again.
	Again bool `json:"control_again,omitempty"`

	// While running: the time when this entry was loaded or made, and how
	// long the process had been running then. Time moves on from there
	// whatever is done to the clock.
	base int64
	at   time.Duration
	back bool // the clock was behind Seen when it was loaded
}

// lowered is a grant its owner lowered on this device.
type lowered struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Level string `json:"level"`
	Rev   int64  `json:"rev"`  // the sharing known then
	Sent  bool   `json:"sent"` // Multies has it
	at    time.Duration
	// sentBy is how many requests had begun when Multies confirmed it. One
	// begun later is answered with what is shared after it.
	sentBy uint64
}

// answered reports whether the view is from after Multies had l. The view then
// says better than l what is shared, for showing only: what counts follows the
// map, which may be older (settleLocked).
func (h *Host) answered(l *lowered) bool { return l.Sent && h.viewOf > l.sentBy }

type savedState struct {
	V      int    `json:"v"`
	Server string `json:"server"`
	Node   string `json:"node"`
	Device string `json:"device"` // the enrollment
	Rev    int64  `json:"rev"`    // the highest sharing revision seen
	// Grants are what was shared at Rev.
	Grants  []access.Grant `json:"grants"`
	Stop    int64          `json:"stop"` // the highest always_stop seen
	Paused  bool           `json:"paused"`
	Entries []entry        `json:"entries"`
	Lowered []lowered      `json:"lowered,omitempty"`
}

// Host is one state directory's sharing. Its methods work on a nil Host,
// which shares nothing.
type Host struct {
	dir         string
	credentials func() (Credential, bool)
	wall        func() time.Time
	running     func() time.Duration

	opMu sync.Mutex // one request of the owner at a time

	// filesMu orders writes to the directory. It may be taken while mu is
	// held, never the other way round, and mu is not held during a write:
	// every packet, tap and admission waits for mu.
	filesMu sync.Mutex
	asked   uint64 // writes of the state asked for; under mu
	written uint64 // the latest one on disk; under filesMu

	mu        sync.Mutex
	state     savedState
	savedAt   time.Duration
	live      bool            // the latest word on sharing is complete and current
	known     *netmap.Sharing // the latest complete one
	self      access.Device
	peers     []Peer
	view      *netmap.DeviceView
	viewFresh bool
	viewNewer bool        // the view is from after the last change of known
	requests  uint64      // requests begun
	viewOf    uint64      // the request the view answers
	timer     *time.Timer // the next Tick, nil when none is planned
	retrying  bool        // timer is there because a save failed
	unsaved   bool        // the disk does not hold the latest list
	saveFails int         // saves failed in a row
	closed    bool
	listeners map[int]func()
	nextID    int
	reports   reporter
}

var (
	hostsMu sync.Mutex
	hosts   = map[string]*Host{}
)

// Open returns the process's Host for dir. credentials is asked whenever one
// is needed.
func Open(dir string, credentials func() (Credential, bool)) *Host {
	key := dir
	if abs, err := filepath.Abs(dir); err == nil {
		key = filepath.Clean(abs)
	}
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	hostsMu.Lock()
	defer hostsMu.Unlock()
	if h := hosts[key]; h != nil {
		return h
	}
	h := newHost(dir, credentials, time.Now, bootclock.Running)
	hosts[key] = h
	return h
}

func newHost(dir string, credentials func() (Credential, bool), wall func() time.Time, running func() time.Duration) *Host {
	h := &Host{dir: dir, credentials: credentials, wall: wall, running: running, listeners: map[int]func(){}}
	h.state = savedState{V: 1}
	var s savedState
	if readJSON(filepath.Join(dir, alwaysFile), &s) && s.V == 1 {
		h.state = s
	}
	now, at := wall().UnixMilli(), running()
	kept := h.state.Entries[:0]
	for _, e := range h.state.Entries {
		if !e.wellFormed() {
			continue
		}
		if access.Parse(e.Level) >= access.Control && e.Includes < controlNow {
			// Nobody agreed to what Control is now. Here and not in the app,
			// because a viewer may come before the app is opened.
			e.Level, e.Again = access.View.String(), true
		}
		e.base, e.at, e.back = max(now, e.Seen), at, now+clockSlack.Milliseconds() < e.Seen
		kept = append(kept, e)
	}
	h.state.Entries = kept
	for i := range h.state.Lowered {
		h.state.Lowered[i].at = at
	}
	var v netmap.DeviceView
	if readJSON(filepath.Join(dir, viewFile), &v) && v.Device.ID != "" {
		v.Tidy()
		h.view = &v
	}
	h.mu.Lock()
	h.armLocked()
	h.mu.Unlock()
	h.reports.load(dir)
	if h.state.Device != "" {
		// Whatever the last run did not get to tell, or to write down that it
		// had to: what was lowered here, and the list as it is.
		for _, l := range h.state.Lowered {
			if !l.Sent {
				h.reports.putLocked(report{Op: "grant", Body: netmap.SharingOp{Op: "grant", Kind: l.Kind, TargetID: l.ID, Level: l.Level}})
			}
		}
		h.reports.putLocked(report{Op: "always"})
	}
	return h
}

// readJSON reads a private file. One that cannot be read is as good as none:
// nothing is allowed by what is missing.
func readJSON(path string, out any) bool {
	if _, err := os.Lstat(path); err != nil {
		return false
	}
	if err := privatefs.ProtectFile(path); err != nil {
		return false
	}
	b, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(b, out) == nil
}

func writeJSON(dir, name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(dir, name, b)
}

func writeFile(dir, name string, b []byte) error {
	if err := privatefs.EnsureDir(dir); err != nil {
		return err
	}
	return privatefs.WriteFile(filepath.Join(dir, name), b)
}

func validKey(k string) bool {
	b, err := base64.StdEncoding.Strict().DecodeString(k)
	return err == nil && len(b) == 32
}

func (e *entry) wellFormed() bool {
	if (e.Kind != access.KindDevice && e.Kind != access.KindPerson) || !access.ValidID(e.ID) || access.Parse(e.Level) < access.View || len(e.Keys) == 0 || e.Until != nil && *e.Until <= 0 {
		return false
	}
	for _, k := range e.Keys {
		if !validKey(k) {
			return false
		}
	}
	return e.Until != nil || e.Kind == access.KindDevice
}

// timeOf is the time as far as e is concerned: never earlier than it has
// been, however the clock is set.
func (h *Host) timeOf(e *entry) int64 {
	return max(e.base+(h.running()-e.at).Milliseconds(), h.wall().UnixMilli())
}

func (h *Host) expired(e *entry) bool { return e.Until != nil && h.timeOf(e) >= *e.Until }

// doubtful reports an entry with an end that was loaded while the clock was
// behind the time already reached. How long the device was off is then not
// known, so it waits until the clock is right again.
func (h *Host) doubtful(e *entry) bool {
	if e.Until == nil || !e.back {
		return false
	}
	if h.wall().Add(clockSlack).UnixMilli() >= e.base {
		e.back = false
	}
	return e.back
}

// saveLocked writes the state as it is now. Caller holds mu, which is let go
// during the write and held again on return: what was changed before it
// counts already. Of two writes at once the later state stays.
func (h *Host) saveLocked() error {
	for i := range h.state.Entries {
		h.state.Entries[i].Seen = h.timeOf(&h.state.Entries[i])
	}
	h.savedAt = h.running()
	b, err := json.MarshalIndent(&h.state, "", "  ")
	if err != nil {
		return err
	}
	h.asked++
	if err = h.writeLocked(b, h.asked); err == nil {
		h.unsaved, h.saveFails = false, 0
	}
	h.armLocked()
	return err
}

// writeLocked puts the state's n-th version on disk, without mu.
func (h *Host) writeLocked(b []byte, n uint64) error {
	h.mu.Unlock()
	defer h.mu.Lock()
	h.filesMu.Lock()
	defer h.filesMu.Unlock()
	if n <= h.written {
		return nil // a later state is there
	}
	if err := writeFile(h.dir, alwaysFile, b); err != nil {
		return err
	}
	h.written = n
	return nil
}

// saveAgain is the wait before a list that could not be saved is tried again.
// It doubles with every further failure, up to seenEvery.
const saveAgain = 2 * time.Second

func (h *Host) timedLocked() bool {
	return slices.ContainsFunc(h.state.Entries, func(e entry) bool { return e.Until != nil })
}

// armLocked plans the next Tick: every minute while an entry has an end, maps
// or not, since what is on disk is all that is left of it after a restart, and
// sooner after a failed save. There is one timer. One that is pending is only
// replaced when a failed save wants an earlier one than the minute's.
func (h *Host) armLocked() {
	if h.closed || !h.timedLocked() && !h.unsaved {
		return
	}
	wait := seenEvery
	if h.unsaved {
		wait = min(saveAgain<<min(max(h.saveFails-1, 0), 8), seenEvery)
	}
	if h.timer != nil && (!h.unsaved || h.retrying || !h.timer.Stop()) {
		return
	}
	h.retrying = h.unsaved
	var t *time.Timer
	t = time.AfterFunc(wait, func() {
		h.mu.Lock()
		if h.timer == t {
			h.timer, h.retrying = nil, false
		}
		h.mu.Unlock()
		h.Tick()
	})
	h.timer = t
}

// Tick drops entries that have ended and writes the time down for the others.
func (h *Host) Tick() {
	h.mu.Lock()
	if h.closed || !h.timedLocked() && !h.unsaved {
		h.mu.Unlock()
		return
	}
	ended := h.fitLocked()
	err := h.saveLessLocked()
	h.mu.Unlock()
	if err != nil {
		log.Printf("mnet: %v", err)
	}
	if ended {
		h.changed()
	}
}

// saveLessLocked writes a state that allows less than the one on disk. If
// that fails the old one must not come back with the next start.
func (h *Host) saveLessLocked() error {
	err := h.saveLocked()
	if err == nil {
		return nil
	}
	log.Printf("mnet: what this device shares could not be saved; removing the old list instead")
	h.unsaved = true
	h.saveFails++
	h.armLocked()
	h.filesMu.Lock()
	defer h.filesMu.Unlock()
	if rm := os.Remove(filepath.Join(h.dir, alwaysFile)); rm == nil || errors.Is(rm, os.ErrNotExist) {
		return nil // nothing is allowed by what is missing
	}
	return errNotSaved
}

// OnChange calls f after every change of grants, Always allow or its pause,
// and whenever Always allow starts or stops counting. f must not block. The
// returned function ends it.
func (h *Host) OnChange(f func()) (cancel func()) {
	if h == nil {
		return func() {}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	id := h.nextID
	h.nextID++
	h.listeners[id] = f
	return func() {
		h.mu.Lock()
		delete(h.listeners, id)
		h.mu.Unlock()
	}
}

// changed calls the listeners. Caller holds no lock.
func (h *Host) changed() {
	h.mu.Lock()
	list := make([]func(), 0, len(h.listeners))
	for _, f := range h.listeners {
		list = append(list, f)
	}
	h.mu.Unlock()
	for _, f := range list {
		f()
	}
}

// Observation is one map from the control server.
type Observation struct {
	Server, NodeID string
	Self           access.Device
	// Marked: the map says its server knows permissions.
	Marked  bool
	Sharing *netmap.Sharing
	Peers   []Peer
}

// Observe takes the latest map. One that is complete and current decides
// about the entries; anything else only stops them from counting.
func (h *Host) Observe(o Observation) {
	if h == nil {
		return
	}
	h.mu.Lock()
	wasLive := h.live
	h.bindLocked(o.Server, o.NodeID)
	if o.clear() && h.state.Device != "" && h.state.Device != o.Self.ID {
		// The same device has joined again under a new enrollment, with its
		// key and place. That one starts clean: the entries, what was lowered,
		// what was still to report and the revisions were the old one's.
		h.clearLocked()
		h.bindLocked(o.Server, o.NodeID)
	}
	h.live = h.acceptLocked(o)
	changes := h.live != wasLive
	if h.live {
		before, peers := h.known, h.peers
		h.known, h.self, h.peers = o.Sharing.Clone(), o.Self, append([]Peer(nil), o.Peers...)
		if before == nil || before.Rev != h.known.Rev || before.AlwaysAllowed != h.known.AlwaysAllowed {
			changes, h.viewNewer = true, false
		}
		changes = changes || !slices.Equal(peers, h.peers)
		changes = h.settleLocked() || changes
	}
	marked := o.Marked
	h.mu.Unlock()
	if marked {
		h.reports.kick(h)
	}
	if changes {
		h.changed()
	}
}

// Suspend is for when there is no map to go by: nothing counts until the
// next one, and nothing is deleted.
func (h *Host) Suspend() {
	if h == nil {
		return
	}
	h.mu.Lock()
	was := h.live
	h.live = false
	h.mu.Unlock()
	if was {
		h.changed()
	}
}

// bindLocked ties the state to one membership. What was allowed in another
// network, or before signing out, is gone.
func (h *Host) bindLocked(server, node string) {
	server = strings.TrimRight(server, "/")
	if h.state.Server == server && h.state.Node == node {
		return
	}
	if h.state.Node != "" {
		h.clearLocked()
	}
	h.state.Server, h.state.Node = server, node
	// Written down now, so that nothing queued from here on can be taken for
	// another membership's after a restart.
	_ = h.saveLocked()
}

// clear reports whether o says completely what its device shares.
func (o Observation) clear() bool {
	return o.Marked && o.Self.ID != "" && o.Self.OwnerID != "" && o.Sharing != nil && !o.Sharing.Malformed
}

// acceptLocked reports whether o may decide about the entries.
func (h *Host) acceptLocked(o Observation) bool {
	return o.clear() && o.Sharing.Rev >= h.state.Rev &&
		(h.state.Device == "" || h.state.Device == o.Self.ID)
}

// settleLocked applies the sharing just accepted to the entries and the
// lowered grants, and reports whether anything changed.
func (h *Host) settleLocked() bool {
	s := h.known
	dirty := s.Rev != h.state.Rev || h.state.Device != h.self.ID
	dirty = dirty || !slices.Equal(h.state.Grants, s.Grants)
	h.state.Rev, h.state.Device = s.Rev, h.self.ID
	h.state.Grants = append([]access.Grant{}, s.Grants...)

	kept := h.state.Lowered[:0]
	for _, l := range h.state.Lowered {
		given := access.None
		for _, g := range s.Grants {
			if g.Kind == l.Kind && g.ID == l.ID {
				given = access.Parse(g.Level)
			}
		}
		if given <= access.Parse(l.Level) || l.Sent && s.Rev > l.Rev && h.running()-l.at > loweredFor {
			dirty = true
			continue
		}
		kept = append(kept, l)
	}
	h.state.Lowered = kept

	before := h.copyLocked()
	if s.AlwaysStop > h.state.Stop {
		h.state.Stop, h.state.Entries, dirty = s.AlwaysStop, nil, true
	}
	if !s.AlwaysAllowed && len(h.state.Entries) > 0 {
		h.state.Entries, dirty = nil, true
	}
	for i := range h.state.Entries {
		e := &h.state.Entries[i]
		// The same device under a new enrollment: the key says it is the same.
		for _, p := range h.peers {
			if e.Kind == access.KindDevice && p.OwnerID == h.self.OwnerID && p.ID != e.ID && slices.Contains(e.Keys, p.Key) {
				e.ID, dirty = p.ID, true
			}
		}
	}
	fitted := h.fitLocked()
	dirty = fitted || dirty
	less := !sameCopy(before, h.copyLocked())
	if less {
		h.reports.add(h, report{Op: "always"})
	}
	if dirty || h.timedLocked() && h.running()-h.savedAt >= seenEvery {
		if err := h.saveLessLocked(); err != nil {
			log.Printf("mnet: %v", err)
		}
	}
	return less || fitted
}

// fitLocked drops entries that have ended and those whose grant is gone, and
// lowers those above their grant. It does nothing about grants until a
// sharing is known.
func (h *Host) fitLocked() bool {
	dirty := false
	kept := h.state.Entries[:0]
	for _, e := range h.state.Entries {
		if h.expired(&e) {
			dirty = true
			continue
		}
		if h.known != nil {
			given := h.targetLocked(e.Kind, e.ID)
			level := min(access.Parse(e.Level), given)
			if level < access.View {
				dirty = true
				continue
			}
			if level.String() != e.Level {
				e.Level, dirty = level.String(), true
			}
			if e.Again && given < access.Control {
				e.Again, dirty = false, true // Control is not shared any more
			}
		}
		kept = append(kept, e)
	}
	clear(h.state.Entries[len(kept):])
	h.state.Entries = kept
	if len(kept) == 0 && h.state.Paused {
		h.state.Paused, dirty = false, true // nothing is left to pause
	}
	return dirty
}

// targetLocked is what the grants in force give to the target of an entry.
func (h *Host) targetLocked(kind, id string) access.Level {
	return target(h.self, kind, id, h.limitLocked(h.known.Grants))
}

func target(self access.Device, kind, id string, grants []access.Grant) access.Level {
	viewer := access.Device{ID: id, OwnerID: self.OwnerID}
	if kind == access.KindPerson {
		if id == self.OwnerID {
			return access.None
		}
		viewer = access.Device{ID: "any", OwnerID: id}
	}
	return access.Of(viewer, self, grants)
}

func (h *Host) limitLocked(grants []access.Grant) []access.Grant {
	if len(h.state.Lowered) == 0 {
		return grants
	}
	out := append([]access.Grant(nil), grants...)
	for i := range out {
		for _, l := range h.state.Lowered {
			if l.Kind == out[i].Kind && l.ID == out[i].ID {
				out[i].Level = min(access.Parse(out[i].Level), access.Parse(l.Level)).String()
			}
		}
	}
	return out
}

// Limit is grants as they count on this device: what the owner lowered here
// counts before anyone else has heard of it.
func (h *Host) Limit(grants []access.Grant) []access.Grant {
	if h == nil {
		return grants
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.limitLocked(grants)
}

// Level is what viewer may do with this device by the sharing in a map. A map
// with an older revision than the highest seen never gives more than that one
// did, and what the owner lowered here counts in any case.
func (h *Host) Level(viewer, self access.Device, s *netmap.Sharing) access.Level {
	if s == nil || s.Malformed {
		return access.None
	}
	if h == nil {
		return access.Of(viewer, self, s.Grants)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	level := access.Of(viewer, self, h.limitLocked(s.Grants))
	if h.state.Device == self.ID && s.Rev < h.state.Rev {
		level = min(level, access.Of(viewer, self, h.limitLocked(h.state.Grants)))
	}
	return level
}

// Admission is an entry that lets a viewer in without asking.
type Admission struct {
	Level   access.Level
	UntilMS int64 // 0 for no end
}

// Admit looks for an entry that lets p in without anyone being asked.
func (h *Host) Admit(p Peer) (Admission, bool) {
	if h == nil {
		return Admission{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.live || h.known == nil || !h.known.AlwaysAllowed {
		return Admission{}, false
	}
	return h.coversLocked(p)
}

// Holds reports whether an entry still covers p, for a session that began
// without asking. It does not ask whether the latest word from Multies is
// clear: a session does not end because something cannot be reached.
func (h *Host) Holds(p Peer) (Admission, bool) {
	if h == nil {
		return Admission{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.coversLocked(p)
}

func (h *Host) coversLocked(p Peer) (best Admission, ok bool) {
	if h.state.Paused || h.known == nil || p.OwnerID == "" || !validKey(p.Key) {
		return Admission{}, false
	}
	allowed := access.Of(p.Device, h.self, h.limitLocked(h.known.Grants))
	for i := range h.state.Entries {
		e := &h.state.Entries[i]
		whose := e.Kind == access.KindDevice && p.OwnerID == h.self.OwnerID || e.Kind == access.KindPerson && p.OwnerID != h.self.OwnerID && p.OwnerID == e.ID
		if h.expired(e) {
			go h.Tick() // written down now: a restart must not bring it back
			continue
		}
		if !whose || !slices.Contains(e.Keys, p.Key) || h.doubtful(e) {
			continue
		}
		if level := min(access.Parse(e.Level), allowed); level >= access.View && level > best.Level {
			best, ok = Admission{Level: level}, true
			if e.Until != nil {
				best.UntilMS = *e.Until
			}
		}
	}
	return best, ok
}

// Pause stops Always allow until Resume. It counts at once and needs nobody.
func (h *Host) Pause() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	if h.state.Paused || len(h.state.Entries) == 0 {
		h.mu.Unlock()
		return nil
	}
	h.state.Paused = true
	err := h.saveLessLocked()
	h.mu.Unlock()
	h.reports.add(h, report{Op: "always"})
	h.changed()
	return err
}

// ClearAlways deletes an entry. It counts at once and works offline.
func (h *Host) ClearAlways(kind, id string) error {
	h.mu.Lock()
	n := len(h.state.Entries)
	h.state.Entries = slices.DeleteFunc(h.state.Entries, func(e entry) bool { return e.Kind == kind && e.ID == id })
	if len(h.state.Entries) == n {
		h.mu.Unlock()
		return nil
	}
	if len(h.state.Entries) == 0 {
		h.state.Paused = false // nothing is left to pause
	}
	err := h.saveLessLocked()
	h.mu.Unlock()
	h.reports.add(h, report{Op: "always"})
	h.changed()
	return err
}

// Close ends reporting; the next Open of the directory makes a new Host. An
// app never needs it: a Host lives as long as its process.
func (h *Host) Close() {
	if h == nil {
		return
	}
	hostsMu.Lock()
	for key, other := range hosts {
		if other == h {
			delete(hosts, key)
		}
	}
	hostsMu.Unlock()
	h.mu.Lock()
	h.closed = true
	if h.timer != nil {
		h.timer.Stop()
	}
	h.mu.Unlock()
	h.reports.close()
}

// Reset forgets everything: the device left its network.
func (h *Host) Reset() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.clearLocked()
	h.state.Server, h.state.Node = "", ""
	h.mu.Unlock()
	h.changed()
}

func (h *Host) clearLocked() {
	h.state = savedState{V: 1}
	h.live, h.known, h.self, h.peers, h.view, h.viewFresh = false, nil, access.Device{}, nil, nil, false
	h.reports.clear()
	h.filesMu.Lock()
	defer h.filesMu.Unlock()
	h.asked++
	h.written = h.asked // a write still under way is of the old membership
	for _, name := range []string{alwaysFile, reportsFile, viewFile} {
		if err := os.Remove(filepath.Join(h.dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			// The new membership is another device to these: they name this
			// one, and are dropped again when they are read.
			log.Printf("mnet: an old sharing file could not be removed")
		}
	}
}

// copyLocked is the list as the others are told about it.
func (h *Host) copyLocked() []netmap.AlwaysCopy {
	out := []netmap.AlwaysCopy{}
	for i := range h.state.Entries {
		e := &h.state.Entries[i]
		if !h.expired(e) {
			out = append(out, netmap.AlwaysCopy{Kind: e.Kind, TargetID: e.ID, Level: e.Level, Until: e.Until})
		}
	}
	return out
}

func sameCopy(a, b []netmap.AlwaysCopy) bool {
	return slices.EqualFunc(a, b, func(x, y netmap.AlwaysCopy) bool {
		return x.Kind == y.Kind && x.TargetID == y.TargetID && x.Level == y.Level && (x.Until == nil) == (y.Until == nil) && (x.Until == nil || *x.Until == *y.Until)
	})
}
