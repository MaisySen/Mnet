package session

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
)

const controlKind = "mnet-control-v1"

// ControlScopePointer grants only atomic pointer actions, never key events or
// button holds. The empty scope retains explicit legacy full-control behavior.
const ControlScopePointer = "pointer-v1"

// ControlReasonHostSetting says why control did not start or ended: the
// host's owner must turn on a setting on that device first (on Android,
// Mnet's Accessibility service). A reason travels only with a declined or
// revoked status. It is a code from a fixed list, never text to show: the
// viewer shows a sentence of its own. Viewers that do not know the field
// ignore it.
const ControlReasonHostSetting = "host-setting"

func knownControlReason(reason string) bool { return reason == ControlReasonHostSetting }

// The kinds of input a host can say it takes: live touch, navigation
// (Back, Home, Recents, Notifications) and typed text. ControlInputKeys is a
// whole keyboard. A host that says nothing takes whatever older viewers send.
const (
	ControlInputTouch = "touch"
	ControlInputNav   = "nav"
	ControlInputText  = "text"
)

// cleanInputs keeps the known input names, in order and without repeats. It
// returns nil when none is left.
func cleanInputs(in []string) []string {
	var out []string
	for _, name := range in {
		if name != ControlInputTouch && name != ControlInputNav && name != ControlInputText && name != ControlInputKeys {
			continue
		}
		dup := false
		for _, have := range out {
			dup = dup || have == name
		}
		if !dup {
			out = append(out, name)
		}
	}
	return out
}

type ControlStatus struct {
	Scope     string `json:"scope,omitempty"`
	PointerV1 bool   `json:"pointer_v1,omitempty"`
	Session   string `json:"session"`
	Request   string `json:"request,omitempty"`
	Revision  uint64 `json:"revision"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
	// Inputs are the kinds of input the host takes (see ControlInput*). Absent
	// from an older host.
	Inputs []string `json:"inputs,omitempty"`
}

// Same reports whether two statuses are identical, Inputs included.
func (s ControlStatus) Same(o ControlStatus) bool {
	if len(s.Inputs) != len(o.Inputs) {
		return false
	}
	for i := range s.Inputs {
		if s.Inputs[i] != o.Inputs[i] {
			return false
		}
	}
	return s.Scope == o.Scope && s.PointerV1 == o.PointerV1 && s.Session == o.Session && s.Request == o.Request && s.Revision == o.Revision && s.State == o.State && s.Reason == o.Reason
}

// copied returns the status with its own Inputs slice.
func (s ControlStatus) copied() ControlStatus {
	s.Inputs = append([]string(nil), s.Inputs...)
	if len(s.Inputs) == 0 {
		s.Inputs = nil
	}
	return s
}

type controlMessage struct {
	// Granted is sent once, when the host opens the channel: it will allow a
	// request without asking anyone. The viewer then makes one by itself.
	Granted   bool     `json:"granted,omitempty"`
	Scope     string   `json:"scope,omitempty"`
	PointerV1 bool     `json:"pointer_v1,omitempty"`
	Kind      string   `json:"kind"`
	Session   string   `json:"session"`
	Request   string   `json:"request,omitempty"`
	Revision  uint64   `json:"revision,omitempty"`
	State     string   `json:"state,omitempty"`
	Reason    string   `json:"reason,omitempty"`
	Inputs    []string `json:"inputs,omitempty"`
}

func controlToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}
func validControlToken(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 16 && hex.EncodeToString(b) == s
}
func isControlStream(s Stream) bool {
	var m struct {
		Kind string `json:"kind"`
	}
	return json.Unmarshal(s.OpenJSON, &m) == nil && m.Kind == controlKind
}

// HostControl is one connection's local-decision gate. Requests never grant
// access; only a bound local Decide can do so. No actor identity comes from JSON.
type HostControl struct {
	ended     bool
	mu        sync.Mutex
	status    ControlStatus
	mux       *Mux
	stream    uint32
	onRequest func(ControlStatus)
	seen      map[string]bool
	// granted, when set, answers a request in place of a person: the owner
	// always allows this viewer to control. One decision made at the host
	// against it ends that for the session.
	granted func() bool
	// last is the state when the connection ended.
	last string
}

// LastState is the state control was in when the connection ended, or is in
// now: what may come back with a viewer that returns.
func (c *HostControl) LastState() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended {
		return c.last
	}
	return c.status.State
}

// NewGrantedHostControl is for a viewer the host's owner always allows to
// control: the channel starts allowed. granted is asked for every request and
// must not block; when it says no the request goes to onRequest as usual.
func NewGrantedHostControl(onRequest func(ControlStatus), granted func() bool) *HostControl {
	c := newHostControl(onRequest, false)
	c.granted = granted
	return c
}

func NewHostControl(onRequest func(ControlStatus)) *HostControl {
	return newHostControl(onRequest, false)
}

// NewHostControlWithPointerScope opts a locally scope-aware host UI into narrow
// pointer requests. Legacy/mobile hosts keep their existing generic negotiation.
func NewHostControlWithPointerScope(onRequest func(ControlStatus)) *HostControl {
	return newHostControl(onRequest, true)
}
func newHostControl(onRequest func(ControlStatus), pointer bool) *HostControl {
	return &HostControl{status: ControlStatus{Session: controlToken(), State: "unavailable", PointerV1: pointer}, onRequest: onRequest, seen: make(map[string]bool)}
}
func (c *HostControl) Snapshot() ControlStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status.copied()
}

// SetInputs says which kinds of input this host takes (touch, nav, text,
// keys);
// unknown names are dropped. It may be called before or after the channel
// starts. When the set changes on a running channel the current status is
// sent again, so a viewer already connected hears it. That raises the
// revision: viewers bind their grant again to the new one, so do not call it
// in the middle of a gesture.
func (c *HostControl) SetInputs(inputs []string) {
	inputs = cleanInputs(inputs)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended || (ControlStatus{Inputs: inputs}).Same(ControlStatus{Inputs: c.status.Inputs}) {
		return
	}
	c.status.Inputs = inputs
	if c.mux != nil {
		_ = c.emitLocked()
	}
}
func (c *HostControl) InputAllowed(ev InputEvent) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended || c.status.State != "allowed" || ev.ControlSession != c.status.Session || ev.ControlRequest != c.status.Request {
		return false
	}
	switch c.status.Scope {
	case "":
		return takesInput(c.status.Inputs, ev)
	case ControlScopePointer:
		return pointerScopeInput(ev)
	default:
		return false
	}
}

// Reject mixed payloads too. Pointer scope has no remote held state to retire.
func pointerScopeInput(ev InputEvent) bool {
	if ev.Kind != "pointer" || ev.Text != "" || ev.ID != 0 || ev.Key != "" || ev.Mods != 0 || ev.FW != 0 || ev.FH != 0 || ev.X < 0 || ev.Y < 0 {
		return false
	}
	switch ev.Action {
	case "move":
		return ev.Button == "" && ev.DX == 0 && ev.DY == 0
	case "click":
		return (ev.Button == "left" || ev.Button == "middle" || ev.Button == "right") && ev.DX == 0 && ev.DY == 0
	case "scroll":
		return ev.Button == "" && ev.X == 0 && ev.Y == 0 && ev.DX == 0 && (ev.DY == -1 || ev.DY == 1)
	default:
		return false
	}
}
func (c *HostControl) emitLocked() error {
	c.status.Revision++
	if c.mux == nil {
		return errors.New("control unavailable")
	}
	err := c.mux.controlJSON(c.stream, controlMessage{Kind: controlKind, Session: c.status.Session, Request: c.status.Request, State: c.status.State, Revision: c.status.Revision, Scope: c.status.Scope, PointerV1: c.status.PointerV1, Reason: c.status.Reason, Inputs: c.status.Inputs})
	if err != nil {
		if !c.ended {
			c.last = c.status.State
		}
		c.ended = true
		c.status.State = "unavailable"
		c.mux.Close()
	}
	return err
}
func (c *HostControl) Start(m *Mux) {
	c.mu.Lock()
	if c.ended || c.mux != nil || c.status.Session == "" {
		c.mu.Unlock()
		return
	}
	c.mux = m
	s, err := m.open(PriInteractive, controlMessage{Kind: controlKind, Session: c.status.Session, PointerV1: c.status.PointerV1, Granted: c.granted != nil}, false)
	if err != nil {
		c.mu.Unlock()
		m.Close()
		return
	}
	c.stream = s.ID
	c.status.State = "available"
	err = c.emitLocked()
	c.mu.Unlock()
	if err != nil {
		m.Close()
		return
	}
	go c.receive(s)
}
func (c *HostControl) receive(s Stream) {
	defer s.release()
	defer s.Mux.Close()
	defer c.End()
	for {
		f, err := s.Recv(0)
		if err != nil {
			return
		}
		var msg controlMessage
		if json.Unmarshal(f.Payload, &msg) != nil || msg.Kind != controlKind {
			return
		}
		c.mu.Lock()
		if c.ended || msg.Session != c.status.Session || !validControlToken(msg.Request) {
			c.mu.Unlock()
			continue
		}
		notify := false
		switch msg.State {
		case "request":
			if msg.Scope != "" && (!c.status.PointerV1 || msg.Scope != ControlScopePointer) {
				c.mu.Unlock()
				continue
			}
			if c.status.State == "pending" || c.status.State == "allowed" || c.status.State == "paused" {
				c.mu.Unlock()
				continue
			}
			// A consumed request cannot be replayed after its decline/revocation.
			if c.seen[msg.Request] {
				c.mu.Unlock()
				continue
			}
			if len(c.seen) >= 256 {
				c.mu.Unlock()
				return
			}
			c.seen[msg.Request] = true
			c.status.Request = msg.Request
			c.status.Scope = msg.Scope
			c.status.State = "pending"
			if c.granted != nil && c.granted() {
				c.status.State = "allowed"
			}
			c.status.Reason = ""
			notify = true
		case "cancel":
			if msg.Request != c.status.Request || (c.status.State != "pending" && c.status.State != "allowed" && c.status.State != "paused") {
				c.mu.Unlock()
				continue
			}
			c.status.State = "declined"
			c.status.Reason = ""
			notify = true
		default:
			c.mu.Unlock()
			continue
		}
		err = c.emitLocked()
		snapshot := c.status
		callback := c.onRequest
		c.mu.Unlock()
		if err != nil {
			return
		}
		if notify && callback != nil {
			callback(snapshot)
		}
	}
}
func (c *HostControl) Decide(sessionID, request string, allow bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended || sessionID != c.status.Session || request == "" || request != c.status.Request || (c.status.State != "pending" && c.status.State != "paused") {
		return errors.New("stale control decision")
	}
	if allow {
		c.status.State = "allowed"
	} else {
		c.status.State, c.granted = "declined", nil
	}
	c.status.Reason = ""
	return c.emitLocked()
}

// Refuse ends this request for a reason from the fixed list: a pending or
// paused request is declined, an allowed one revoked. Viewing goes on.
func (c *HostControl) Refuse(sessionID, request, reason string) error {
	if !knownControlReason(reason) {
		return errors.New("unknown control reason")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended || sessionID != c.status.Session || request == "" || request != c.status.Request {
		return errors.New("stale control decision")
	}
	switch c.status.State {
	case "pending", "paused":
		c.status.State = "declined"
	case "allowed":
		c.status.State = "revoked"
	default:
		return errors.New("stale control decision")
	}
	c.status.Reason, c.granted = reason, nil
	return c.emitLocked()
}
func (c *HostControl) Pause(sessionID, request string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended || sessionID != c.status.Session || request != c.status.Request || c.status.State != "allowed" {
		return errors.New("control is not granted")
	}
	c.status.State, c.granted = "paused", nil
	c.status.Reason = ""
	return c.emitLocked()
}
func (c *HostControl) Revoke(sessionID, request string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended || sessionID != c.status.Session || request == "" || request != c.status.Request {
		return errors.New("stale control revocation")
	}
	c.status.State, c.granted = "revoked", nil
	c.status.Reason = ""
	return c.emitLocked()
}
func (c *HostControl) End() {
	c.mu.Lock()
	if !c.ended {
		c.last = c.status.State
	}
	c.ended = true
	c.status.State = "unavailable"
	c.status.Reason = ""
	c.mu.Unlock()
}

// ViewerControl accepts only host-originated status on the dedicated stream.
// It never treats a viewer request, a chat message or a local UI label as a grant.
type ViewerControl struct {
	ended         bool
	notifyMu      sync.Mutex
	notifying     bool // one callback drain, never a lock across app code
	notifyPending bool // coalesce to the current snapshot, not captured states
	mu            sync.Mutex
	status        ControlStatus
	mux           *Mux
	stream        uint32
	attached      bool
	onStatus      func(ControlStatus)
}

func NewViewerControl(callback func(ControlStatus)) *ViewerControl {
	return &ViewerControl{status: ControlStatus{State: "unavailable"}, onStatus: callback}
}
func (c *ViewerControl) Snapshot() ControlStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status.copied()
}
func (c *ViewerControl) notify() {
	c.notifyMu.Lock()
	c.notifyPending = true
	if c.notifying {
		c.notifyMu.Unlock()
		return
	}
	c.notifying = true
	for c.notifyPending {
		c.notifyPending = false
		c.notifyMu.Unlock()
		// Reentrant Cancel or End queues the latest status for this same drain.
		// Never wait for app code while holding a notification or state lock.
		if c.onStatus != nil {
			c.onStatus(c.Snapshot())
		}
		c.notifyMu.Lock()
	}
	c.notifying = false
	c.notifyMu.Unlock()
}
func (c *ViewerControl) Handle(s Stream) {
	c.mu.Lock()
	var open controlMessage
	if c.ended || c.attached || json.Unmarshal(s.OpenJSON, &open) != nil || !validControlToken(open.Session) {
		c.mu.Unlock()
		s.Mux.Close()
		return
	}
	c.attached = true
	c.mux = s.Mux
	c.stream = s.ID
	c.status.Session = open.Session
	c.status.PointerV1 = open.PointerV1
	granted := open.Granted
	c.mu.Unlock()
	defer s.release()
	defer s.Mux.Close()
	defer c.End()
	for {
		f, err := s.Recv(0)
		if err != nil {
			return
		}
		var msg controlMessage
		if json.Unmarshal(f.Payload, &msg) != nil || msg.Kind != controlKind {
			return
		}
		c.mu.Lock()
		if c.ended || msg.Session != c.status.Session || msg.Revision <= c.status.Revision {
			c.mu.Unlock()
			continue
		}
		switch msg.State {
		case "available", "pending", "allowed", "paused", "declined", "revoked":
		default:
			c.mu.Unlock()
			return
		}
		// Every grant/revoke is bound to our latest request. An unsolicited grant
		// cannot arm viewer input, even from a peer implementing the protocol badly.
		if msg.State != "available" && (msg.Request == "" || msg.Request != c.status.Request || msg.Scope != c.status.Scope) {
			c.mu.Unlock()
			continue
		}
		if msg.State == "available" && c.status.Request != "" {
			c.mu.Unlock()
			continue
		}
		if (msg.State == "allowed" || msg.State == "paused" || msg.State == "pending") && (c.status.State == "declined" || c.status.State == "revoked") {
			c.mu.Unlock()
			continue
		}
		c.status.State = msg.State
		c.status.Revision = msg.Revision
		c.status.Inputs = cleanInputs(msg.Inputs)
		c.status.Reason = ""
		if (msg.State == "declined" || msg.State == "revoked") && knownControlReason(msg.Reason) {
			c.status.Reason = msg.Reason
		}
		c.mu.Unlock()
		c.notify()
		if granted && msg.State == "available" {
			// The host allows it without asking: make the request it needs.
			granted = false
			_ = c.Request()
		}
	}
}
func (c *ViewerControl) Request() error        { return c.request("") }
func (c *ViewerControl) RequestPointer() error { return c.request(ControlScopePointer) }
func (c *ViewerControl) request(scope string) error {
	c.mu.Lock()
	if scope == ControlScopePointer && !c.status.PointerV1 {
		c.mu.Unlock()
		return errors.New("host has no pointer-only permission support")
	}
	if c.ended || !c.attached || c.status.State == "unavailable" || c.status.State == "pending" || c.status.State == "allowed" || c.status.State == "paused" {
		c.mu.Unlock()
		return errors.New("control request unavailable")
	}
	token := controlToken()
	if token == "" {
		c.mu.Unlock()
		return errors.New("control request unavailable")
	}
	c.status.Request = token
	c.status.Scope = scope
	c.status.State = "pending"
	c.status.Reason = ""
	err := c.mux.controlJSON(c.stream, controlMessage{Kind: controlKind, Session: c.status.Session, Request: token, State: "request", Scope: scope})
	c.mu.Unlock()
	c.notify()
	if err != nil {
		c.End()
		c.mux.Close()
	}
	return err
}
func (c *ViewerControl) Cancel() error {
	c.mu.Lock()
	if c.status.State != "pending" {
		c.mu.Unlock()
		return errors.New("no pending control request")
	}
	c.status.State = "declined"
	c.status.Reason = ""
	err := c.mux.controlJSON(c.stream, controlMessage{Kind: controlKind, Session: c.status.Session, Request: c.status.Request, State: "cancel"})
	c.mu.Unlock()
	c.notify()
	if err != nil {
		c.End()
		c.mux.Close()
	}
	return err
}

// bindLocked puts the grant on ev, unless the host would not take it.
func (c *ViewerControl) bindLocked(ev *InputEvent) error {
	if c.status.Scope == ControlScopePointer && !pointerScopeInput(*ev) {
		return errors.New("input outside pointer-only permission")
	}
	if !takesInput(c.status.Inputs, *ev) {
		return errors.New("the other device does not take this input")
	}
	ev.ControlSession = c.status.Session
	ev.ControlRequest = c.status.Request
	return nil
}
func (c *ViewerControl) BindInput(ev *InputEvent) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status.State != "allowed" {
		return errors.New("control is not granted")
	}
	return c.bindLocked(ev)
}
func (c *ViewerControl) End() {
	c.mu.Lock()
	if c.ended {
		c.mu.Unlock()
		return
	}
	c.ended = true
	c.status.State = "unavailable"
	c.status.Reason = ""
	c.mu.Unlock()
	c.notify()
}

// Withdraw is explicit local cancellation of this pending/allowed/paused
// request. It is not a disconnect and never carries approval to a new request.
func (c *ViewerControl) Withdraw() error {
	c.mu.Lock()
	if c.ended || (c.status.State != "pending" && c.status.State != "allowed" && c.status.State != "paused") {
		c.mu.Unlock()
		return errors.New("no active control request")
	}
	c.status.State = "declined"
	c.status.Reason = ""
	err := c.mux.controlJSON(c.stream, controlMessage{Kind: controlKind, Session: c.status.Session, Request: c.status.Request, State: "cancel"})
	c.mu.Unlock()
	c.notify()
	if err != nil {
		c.End()
		c.mux.Close()
	}
	return err
}
func (c *ViewerControl) bindInputFor(expected ControlStatus, ev *InputEvent) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended || c.status.State != "allowed" || !c.status.Same(expected) {
		return errors.New("exact control revision no longer granted")
	}
	return c.bindLocked(ev)
}
