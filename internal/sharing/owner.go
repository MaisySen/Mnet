package sharing

// What the owner does on this device. Anything that gives more needs an
// answer from Multies first. Anything that gives less counts here at once and
// is then sent.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/netmap"
)

// Sentences the app can show as they are.
var (
	errNotAvailable = errors.New("Not available yet. Try again later.")
	errUnreachable  = errors.New("Can't reach Multies right now. Try again.")
	errBusy         = errors.New("Too many changes at once. Try again in a minute.")
	errNotAllowed   = errors.New("This device is not allowed to do that.")
	errRefused      = errors.New("Multies did not accept this change.")
	errRemoved      = errors.New("This device was removed from its workspace.")
	errNotJoined    = errors.New("This device has not joined a workspace.")
	errNotSaved     = errors.New("This could not be saved on this device. Try again.")
	errBadRequest   = errors.New("That is not something this device can share.")
	errAlwaysWho    = errors.New("Always allow can be given to one device or one person only.")
	errAlwaysEnd    = errors.New("Choose when Always allow ends for this person, at most 90 days away.")
	errAlwaysPast   = errors.New("That time has already passed.")
	errAlwaysOff    = errors.New("Always allow is turned off for this workspace.")
	errAlwaysLevel  = errors.New("Allow this first, then turn on Always allow.")
	errAlwaysDevice = errors.New("That device is not connected to Mnet yet. Open Mnet on it, then try again.")
	errAlwaysNobody = errors.New("This person has no device connected to Mnet yet. Ask them to open Mnet on theirs, then try again.")
	errAlwaysMany   = errors.New("Always allow is on for too many already. Turn one off first.")
)

// sentence turns a failure into something the app can show.
func sentence(err error) error {
	switch status := controlclient.StatusCode(err); {
	case err == nil:
		return nil
	case errors.Is(err, errNotJoined):
		return errNotJoined
	case errors.Is(err, controlclient.ErrNoSharing), status == http.StatusNotFound:
		return errNotAvailable
	case status == http.StatusTooManyRequests:
		return errBusy
	case status == http.StatusUnauthorized:
		return errRemoved
	case status == http.StatusForbidden:
		return errNotAllowed
	case status >= 400 && status < 500:
		return errRefused
	}
	return errUnreachable
}

func removeFile(dir, name string) { _ = os.Remove(filepath.Join(dir, name)) }

func (h *Host) client() (*controlclient.Client, error) {
	c, ok := h.credentials()
	if !ok {
		return nil, errNotJoined
	}
	h.mu.Lock()
	h.bindLocked(c.Server, c.NodeID)
	h.mu.Unlock()
	return &controlclient.Client{Base: c.Server, NodeID: c.NodeID, Token: c.Token}, nil
}

const requestLimit = 30 * time.Second

// request sends op (nil to only ask) and keeps the view that answers it.
func (h *Host) request(ctx context.Context, op *netmap.SharingOp) (*netmap.DeviceView, error) {
	c, err := h.client()
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	h.requests++
	number := h.requests
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	view, err := c.Sharing(ctx, op)
	h.mu.Lock()
	left := h.state.Node != c.NodeID
	if !left {
		if h.viewFresh = err == nil; err == nil {
			h.takeViewLocked(view, number)
			view = h.view
		}
	}
	generation := h.asked
	h.mu.Unlock()
	if left {
		return nil, errNotJoined // left while the answer was on its way
	}
	if err != nil {
		return nil, err
	}
	// Only for showing something at the next start.
	h.filesMu.Lock()
	defer h.filesMu.Unlock()
	if h.written <= generation { // not left since
		_ = writeJSON(h.dir, viewFile, view)
	}
	return view, nil
}

// takeViewLocked keeps the answer to a request, unless one asked for later is
// here already.
func (h *Host) takeViewLocked(view *netmap.DeviceView, number uint64) {
	if number >= h.viewOf {
		h.view, h.viewOf, h.viewNewer = view, number, true
	}
}

// Refresh asks for the latest view.
func (h *Host) Refresh(ctx context.Context) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	_, err := h.request(ctx, nil)
	if err == nil {
		h.reports.kick(h)
	}
	return sentence(err)
}

// ask is a request that only counts once it is answered.
func (h *Host) ask(ctx context.Context, op netmap.SharingOp) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	_, err := h.request(ctx, &op)
	if err == nil {
		h.changed()
	}
	return sentence(err)
}

func (h *Host) Rename(ctx context.Context, name string) error {
	if name = strings.TrimSpace(name); name == "" {
		return errors.New("Enter a name for this device.")
	}
	return h.ask(ctx, netmap.SharingOp{Op: "rename", DeviceName: name})
}

func (h *Host) MarkSeen(ctx context.Context, sessions, joins []string) error {
	return h.ask(ctx, netmap.SharingOp{Op: "seen", Sessions: sessions, Joins: joins})
}

func (h *Host) RemoveDevice(ctx context.Context, id string) error {
	return h.ask(ctx, netmap.SharingOp{Op: "remove", EnrollmentID: id})
}

// grantedLocked is the level the target has as far as this device has heard,
// and what counts here of it. known is false when nothing was heard yet.
func (h *Host) grantedLocked(kind, id string) (heard, counts access.Level, known bool) {
	var grants []access.Grant
	if h.known != nil {
		grants = append(grants, h.known.Grants...)
	}
	if h.view != nil {
		for _, g := range h.view.Grants {
			grants = append(grants, access.Grant{Kind: g.Kind, ID: g.ID, Level: g.Level})
		}
	}
	for _, g := range grants {
		if g.Kind == kind && g.ID == id {
			heard = max(heard, access.Parse(g.Level))
		}
	}
	counts = heard
	for _, l := range h.state.Lowered {
		if l.Kind == kind && l.ID == id {
			counts = min(counts, access.Parse(l.Level))
		}
	}
	return heard, counts, h.known != nil || h.view != nil
}

// SetGrant gives a target a level, or takes it away with "none".
func (h *Host) SetGrant(ctx context.Context, kind, id, level string) error {
	want := access.Parse(level)
	if want == access.None && level != "none" {
		return errBadRequest
	}
	if !access.ValidGrant(access.Grant{Kind: kind, ID: id, Level: max(want, access.See).String()}) {
		return errBadRequest
	}
	h.opMu.Lock()
	defer h.opMu.Unlock()
	op := netmap.SharingOp{Op: "grant", Kind: kind, TargetID: id, Level: level}
	h.mu.Lock()
	heard, counts, known := h.grantedLocked(kind, id)
	h.mu.Unlock()
	// Less than Multies last said, and not more than what counts here.
	if less := known && want < heard && want <= counts || !known && want == access.None; less {
		return h.lower(op, want)
	}
	_, err := h.request(ctx, &op)
	if err != nil {
		return sentence(err)
	}
	// Multies agreed: what was lowered here before no longer holds.
	h.reports.withdraw(kind, id)
	h.mu.Lock()
	h.state.Lowered = slices.DeleteFunc(h.state.Lowered, func(l lowered) bool { return l.Kind == kind && l.ID == id })
	_ = h.saveLocked()
	h.mu.Unlock()
	h.changed()
	return nil
}

// lower takes access away here, now, and queues the message about it. The
// engine's listeners have run when it returns, so the next packet and the
// next tap are judged by it.
func (h *Host) lower(op netmap.SharingOp, want access.Level) error {
	h.mu.Lock()
	if h.state.Node == "" {
		h.mu.Unlock()
		if _, err := h.client(); err != nil {
			return err
		}
		h.mu.Lock()
	}
	rev := h.state.Rev
	h.state.Lowered = slices.DeleteFunc(h.state.Lowered, func(l lowered) bool { return l.Kind == op.Kind && l.ID == op.TargetID })
	h.state.Lowered = append(h.state.Lowered, lowered{Kind: op.Kind, ID: op.TargetID, Level: want.String(), Rev: rev, at: h.running()})
	before := h.copyLocked()
	h.fitLocked()
	less := !sameCopy(before, h.copyLocked())
	h.mu.Unlock()
	h.changed() // in force from here on; the disk comes after
	h.mu.Lock()
	err := h.saveLocked()
	h.mu.Unlock()
	h.reports.add(h, report{Op: "grant", Body: op})
	if less {
		h.reports.add(h, report{Op: "always"})
	}
	if err != nil {
		return errNotSaved
	}
	return nil
}

// alwaysTries is how long a grant just given may take to arrive in the map.
var alwaysTries = []time.Duration{0, 300 * time.Millisecond, 700 * time.Millisecond, time.Second, 2 * time.Second, 2 * time.Second}

// SetAlways turns Always allow on for a device or a person, until untilMS or,
// with 0, until it is turned off. The app has confirmed the owner. It covers
// the devices that are there now.
func (h *Host) SetAlways(ctx context.Context, kind, id, level string, untilMS int64) error {
	want := access.Parse(level)
	if kind != access.KindDevice && kind != access.KindPerson || !access.ValidID(id) {
		return errAlwaysWho
	}
	if want < access.View {
		return errBadRequest
	}
	now := h.wall().UnixMilli()
	if untilMS != 0 && untilMS <= now {
		return errAlwaysPast
	}
	if kind == access.KindPerson && (untilMS == 0 || untilMS > now+MaxPersonAlways.Milliseconds()) {
		return errAlwaysEnd
	}
	h.opMu.Lock()
	defer h.opMu.Unlock()
	c, err := h.client()
	if err != nil {
		return err
	}
	e := entry{Kind: kind, ID: id, Level: level, Includes: controlNow}
	if untilMS != 0 {
		e.Until = &untilMS
	}
	// The map is what later decides about the entry, so it is what has to
	// allow it now. A grant given a moment ago may still be on its way.
	for i := range alwaysTries {
		select {
		case <-ctx.Done():
			return errUnreachable
		case <-time.After(alwaysTries[i]):
		}
		asked, cancel := context.WithTimeout(ctx, requestLimit)
		m, mapErr := c.Map(asked)
		cancel()
		if mapErr != nil {
			return sentence(mapErr)
		}
		if err = h.prepare(&e, want, m); err == nil || errors.Is(err, errNotAvailable) || errors.Is(err, errAlwaysOff) {
			break
		}
	}
	if err != nil {
		// Why, for the device's own log: the person only sees one sentence.
		log.Printf("mnet: Always allow for a %s was not turned on: %v", kind, err)
		return err
	}

	// Multies has to agree, and then the list here is changed.
	h.mu.Lock()
	next := slices.DeleteFunc(slices.Clone(h.state.Entries), func(x entry) bool { return x.Kind == kind && x.ID == id })
	if len(next) >= maxEntries {
		h.mu.Unlock()
		return errAlwaysMany
	}
	e.base, e.at = h.wall().UnixMilli(), h.running()
	next = append(next, e)
	before := h.state.Entries
	h.state.Entries = next
	list, paused, stop := h.copyLocked(), h.state.Paused, h.state.Stop
	h.state.Entries = before
	h.mu.Unlock()
	if _, err := h.request(ctx, &netmap.SharingOp{Op: "always", Always: &list, Paused: &paused, StopSeen: &stop}); err != nil {
		return sentence(err)
	}
	h.mu.Lock()
	// Whatever was taken away while Multies was asked stays taken away.
	current := slices.DeleteFunc(slices.Clone(h.state.Entries), func(x entry) bool { return x.Kind == kind && x.ID == id })
	gone := h.state.Node != c.NodeID || h.state.Stop != stop || h.known != nil && (!h.known.AlwaysAllowed || h.targetLocked(kind, id) < want)
	if !gone {
		h.state.Entries = append(current, e)
		if h.saveLocked() != nil {
			h.state.Entries = slices.DeleteFunc(h.state.Entries, func(x entry) bool { return x.Kind == kind && x.ID == id })
			gone, err = true, errNotSaved
		}
	} else {
		err = errRefused
	}
	h.mu.Unlock()
	if gone {
		h.reports.add(h, report{Op: "always"})
	}
	h.changed()
	return err
}

// prepare checks an entry against a map and fills in whom it covers.
func (h *Host) prepare(e *entry, want access.Level, m *netmap.Map) error {
	self := access.Device{ID: m.Self.DeviceID, OwnerID: m.Self.OwnerID, Platform: m.Self.Platform}
	if m.Access < 1 {
		return errNotAvailable
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := m.Self.Sharing
	if !h.acceptLocked(Observation{Marked: true, Self: self, Sharing: s}) {
		return errUnreachable
	}
	// This map may be ahead of the one the engine has. From here on its
	// sharing is the latest known, so that the older one, if it comes again,
	// is seen to be old and does not take the new entry away.
	h.known, h.self = s.Clone(), self
	h.settleLocked()
	if !s.AlwaysAllowed {
		return errAlwaysOff
	}
	keys, name := []string{}, ""
	for _, p := range m.Peers {
		mine := p.OwnerID != "" && p.OwnerID == self.OwnerID
		covered := e.Kind == access.KindDevice && mine && p.DeviceID == e.ID || e.Kind == access.KindPerson && !mine && p.OwnerID == e.ID
		if !covered || !validKey(p.PubKey) || slices.Contains(keys, p.PubKey) {
			continue
		}
		viewer := access.Device{ID: p.DeviceID, OwnerID: p.OwnerID}
		if min(access.Parse(p.TheirAccess), access.Of(viewer, self, h.limitLocked(s.Grants))) < want {
			continue
		}
		keys = append(keys, p.PubKey)
		if name = p.OwnerName; mine {
			name = p.DeviceName
		}
	}
	if target(self, e.Kind, e.ID, h.limitLocked(s.Grants)) < want {
		return errAlwaysLevel
	}
	if len(keys) == 0 && e.Kind == access.KindDevice {
		return errAlwaysDevice
	}
	if len(keys) == 0 {
		return errAlwaysNobody
	}
	e.Keys, e.Name = keys, name
	return nil
}

// ResumeAlways ends a pause. The app has confirmed the owner.
func (h *Host) ResumeAlways(ctx context.Context) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	paused := h.state.Paused
	h.mu.Unlock()
	if !paused {
		return nil
	}
	if _, err := h.request(ctx, nil); err != nil {
		return sentence(err)
	}
	h.mu.Lock()
	h.state.Paused = false
	err := h.saveLocked()
	if err != nil {
		h.state.Paused = true
		h.mu.Unlock()
		return errNotSaved
	}
	h.mu.Unlock()
	h.reports.add(h, report{Op: "always"})
	h.changed()
	return nil
}

// alwaysView is one entry as the app shows it.
type alwaysView struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Level string `json:"level"`
	Until *int64 `json:"until"`
	// NewDevice: this person has a device the entry does not cover.
	NewDevice bool `json:"new_device"`
	// ControlAgain: Control was given when it included less, and is View
	// until the owner gives it again.
	ControlAgain bool `json:"control_again,omitempty"`
}

// nameIn is the name the view has for the target of a grant, or "".
func nameIn(v *netmap.DeviceView, g access.Grant) string {
	for _, p := range v.People {
		if g.Kind == access.KindPerson && p.ID == g.ID {
			return p.Name
		}
	}
	for _, d := range v.Devices {
		if g.Kind == access.KindDevice && d.ID == g.ID {
			return d.Name
		}
	}
	return ""
}

// View is the last device view together with the Always allow list.
func (h *Host) View() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	view := netmap.DeviceView{Device: netmap.ViewDevice{ID: h.self.ID, Platform: h.self.Platform}}
	if h.view != nil {
		view = *h.view
	}
	fromMap := h.known != nil && !h.viewNewer
	if fromMap {
		// Changed in Multies since the view was asked for.
		grants := []netmap.ViewGrant{}
		for _, g := range h.known.Grants {
			grants = append(grants, netmap.ViewGrant{Kind: g.Kind, ID: g.ID, Name: nameIn(&view, g), Level: g.Level})
		}
		view.Grants = grants
		view.Policy.AlwaysAllowed, view.AlwaysStop = h.known.AlwaysAllowed, h.known.AlwaysStop
	}
	view.Tidy()
	grants := []netmap.ViewGrant{}
	for _, g := range view.Grants {
		for i := range h.state.Lowered {
			l := &h.state.Lowered[i]
			if !fromMap && h.answered(l) {
				continue
			}
			if l.Kind == g.Kind && l.ID == g.ID {
				g.Level = min(access.Parse(g.Level), access.Parse(l.Level)).String()
			}
		}
		if g.Level != "none" {
			grants = append(grants, g)
		}
	}
	view.Grants = grants
	out := struct {
		netmap.DeviceView
		Always []alwaysView `json:"always"`
		Paused bool         `json:"paused"`
		// Stale: the last request was not answered, or none was made yet.
		Stale bool `json:"stale"`
		// Suspended: the engine has no clear word to go by, so Always allow
		// admits nobody for now. Nothing is lost.
		Suspended bool `json:"suspended"`
	}{DeviceView: view, Always: []alwaysView{}, Paused: h.state.Paused, Stale: !h.viewFresh, Suspended: !h.live}
	for i := range h.state.Entries {
		e := &h.state.Entries[i]
		if h.expired(e) {
			continue
		}
		a := alwaysView{Kind: e.Kind, ID: e.ID, Name: e.Name, Level: e.Level, Until: e.Until, ControlAgain: e.Again}
		for _, p := range h.peers {
			if e.Kind == access.KindPerson && p.OwnerID == e.ID && !slices.Contains(e.Keys, p.Key) {
				a.NewDevice = true
			}
		}
		out.Always = append(out.Always, a)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "{}"
	}
	return string(b)
}
