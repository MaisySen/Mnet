package mobile

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/session"
)

// Coming back to a session without asking again. A viewer that disappears
// without saying goodbye, because its app went to the background or its
// network was lost, may return to the same session for a while with a ticket
// the host gave it. See docs/session-layer.md.

const (
	// awayLimit is how long a viewer may be away.
	awayLimit = 10 * time.Minute
	// resumeLimit is how long after someone at the host, or Always allow,
	// admitted it a session can be come back to.
	resumeLimit = 8 * time.Hour
)

// uptime is how long this process has been running, the time the phone slept
// included. Nobody can set it. Tests replace it.
var uptime = func() func() time.Duration {
	started, boot := time.Now(), bootclock.Elapsed()
	return func() time.Duration { return max(time.Since(started), bootclock.Elapsed()-boot) }
}()

// newTicket is 256 random bits. It is kept in memory only.
func newTicket() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// matches compares a ticket without telling how much of it is right.
func matches(have, got string) bool {
	return have != "" && subtle.ConstantTimeCompare([]byte(have), []byte(got)) == 1
}

// resume lets a viewer back into its session, or refuses. It never asks
// anyone, and everything is checked before anything is touched: a refusal
// leaves a session that is still connected alone.
//
// The ticket shown is used up when the viewer says that it has the new one
// (presence "here"). Until then it works again, from the same device only, so
// that an answer lost on the way does not lock the viewer out.
func (r *sessionHostRun) resume(conn net.Conn, h session.Hello, from net.Addr) (*hostConn, session.Answer) {
	ended := session.Answer{Reason: session.ReasonSessionEnded}
	if r.sharing == nil || r.peerLookup == nil {
		return nil, ended
	}
	name, key, ok := verifiedSessionPeer(r.peerLookup(), h.NodeName, from)
	if !ok {
		return nil, ended
	}
	sessMu.Lock()
	s := r.session
	valid := r.canReturnLocked(s, key, h.Resume)
	sessMu.Unlock()
	if !valid {
		return nil, ended
	}
	c := &hostConn{session: s, conn: conn, name: name, source: from, control: h.ControlV1, offers: true, returning: true, done: make(chan struct{})}
	// Asked without the lock: it looks at the map and the Always allow list.
	if !r.allowed(s, c) {
		return nil, ended
	}
	ticket := newTicket()
	sessMu.Lock()
	// Again, with the change: Stop, a goodbye or another return may have come
	// first.
	if ticket == "" || r.session != s || !r.canReturnLocked(s, key, h.Resume) {
		sessMu.Unlock()
		return nil, ended
	}
	old := s.live
	if old != nil {
		s.controlOn = old.gate != nil && old.gate.LastState() == "allowed"
	}
	c.mayControl = s.controlOn
	s.previous, s.ticket = h.Resume, ticket
	s.live = c
	r.backLocked(s)
	sessMu.Unlock()
	if old != nil {
		old.close()
		old.wait()
	}
	return c, session.Answer{OK: true, Attended: true, Ticket: ticket}
}

func (r *sessionHostRun) canReturnLocked(s *hostedSession, key, ticket string) bool {
	if r.stopped || hosting != r || s == nil || s.over || s.peer.PublicKey != key {
		return false
	}
	known := matches(s.ticket, ticket)
	known = matches(s.previous, ticket) || known
	now := uptime()
	return known && now-s.admitted < resumeLimit && (!s.away || now < s.awayUntil)
}

// presence takes what the viewer of c says about itself.
func (r *sessionHostRun) presence(c *hostConn, m *session.Mux, state string, cb HostCallbacks) (answer bool) {
	s := c.session
	sessMu.Lock()
	if s.live != c || s.over {
		sessMu.Unlock()
		return false
	}
	switch state {
	case session.PresenceHere:
		s.previous = "" // it has the new ticket: the one it came with is used up
	case session.PresenceAway:
		c.paused.Store(true)
		if uptime()-s.admitted < resumeLimit {
			r.awayLocked(s, cb)
		}
	case session.PresenceBack:
		if s.away && uptime() >= s.awayUntil {
			break // too late; the watcher is about to end it
		}
		c.input.sent = false
		r.backLocked(s)
		answer = true
	case session.PresenceBye:
		r.overLocked(s, "viewer")
	}
	sessMu.Unlock()
	switch state {
	case session.PresenceAway:
		c.input.release()
	case session.PresenceBye:
		c.close()
	}
	r.told.drain()
	if answer {
		c.paused.Store(false)
	}
	return answer
}

// awayLocked notes that the viewer is gone for now and tells the app. A
// connection that drops while its viewer is away already changes nothing.
// Caller holds sessMu.
func (r *sessionHostRun) awayLocked(s *hostedSession, cb HostCallbacks) {
	if s.away {
		return
	}
	now := uptime()
	left := min(awayLimit, s.admitted+resumeLimit-now)
	s.away, s.awayTold, s.awayUntil = true, true, now+left
	s.absence++
	viewer, device := s.names()
	b, _ := json.Marshal(struct {
		Session      string `json:"session"`
		Viewer       string `json:"viewer"`
		ViewerDevice string `json:"viewer_device"`
		UntilMS      int64  `json:"until_ms"`
	}{s.id, viewer, device, time.Now().Add(left).UnixMilli()})
	r.told.add(func() { r.sharing.OnViewerAway(string(b)) })
	go r.watchAway(s, s.absence, cb)
}

// backLocked notes that the viewer is here and tells the app. Caller holds
// sessMu.
func (r *sessionHostRun) backLocked(s *hostedSession) {
	s.away, s.awayTold = false, false
	s.absence++
	control := s.controlOn
	if s.live.gate != nil { // it never left
		control = s.live.gate.LastState() == "allowed"
	}
	level := access.View
	if control {
		level = access.Control
	}
	viewer, device := s.names()
	b, _ := json.Marshal(struct {
		Session      string `json:"session"`
		Viewer       string `json:"viewer"`
		ViewerDevice string `json:"viewer_device"`
		Level        string `json:"level"`
	}{s.id, viewer, device, level.String()})
	r.told.add(func() { r.sharing.OnViewerBack(string(b)) })
}

// watchAway ends a session whose viewer stays away too long or may no longer
// come back. It ends itself when the viewer is back.
func (r *sessionHostRun) watchAway(s *hostedSession, absence uint64, cb HostCallbacks) {
	t := time.NewTicker(time.Second / 8)
	defer t.Stop()
	for {
		select {
		case <-r.done:
			return
		case <-t.C:
		}
		may := r.allowed(s, nil)
		sessMu.Lock()
		if s.over || !s.away || s.absence != absence {
			sessMu.Unlock()
			return
		}
		late := uptime() >= s.awayUntil
		if may && !late {
			sessMu.Unlock()
			continue
		}
		by := "permission"
		if may {
			by = "lost"
		}
		r.overLocked(s, by)
		live := s.live
		sessMu.Unlock()
		if live != nil {
			live.close()
		} else {
			r.finish(s, cb)
		}
		return
	}
}

// errSessionEnded is every refusal to come back. The app offers to ask again.
var errSessionEnded = errors.New("The session ended.")

// ResumeTicket is what ResumeSession needs to come back to this session, or
// "" when the host cannot do that. Each one works once: read it again after
// coming back. Keep it in memory only, and never log or show it.
func (v *SessionViewer) ResumeTicket() string {
	if v.closing.Load() {
		return ""
	}
	return v.ticket
}

// presenceWait bounds how long Back, and a goodbye, wait for the host.
const presenceWait = 3 * time.Second

// Away tells the host that the app goes to the background: it sends no
// pictures until Back. The connection is kept for as long as it lasts. It
// returns at once.
func (v *SessionViewer) Away() {
	if v.ticket == "" || v.closing.Load() {
		return
	}
	go func() { _ = v.presence.Say(v.mux, session.PresenceAway, presenceWait) }()
}

// Back ends Away when the connection still lives. An error means it does not:
// use ResumeSession with the ticket. It waits up to a few seconds for the
// host: call it off the main thread.
func (v *SessionViewer) Back() error {
	if v.ticket == "" || v.closing.Load() {
		return errSessionEnded
	}
	if v.presence.Ask(v.mux, session.PresenceBack, presenceWait) != nil {
		return errors.New("The connection was lost.")
	}
	return nil
}

// Close ends the session for good: the host is told that the viewer will not
// come back.
func (v *SessionViewer) Close() {
	if v.ticket == "" {
		v.mux.Close()
		return
	}
	if v.closing.Swap(true) {
		return
	}
	go func() {
		if v.presence.Say(v.mux, session.PresenceBye, presenceWait) == nil {
			t := time.NewTimer(presenceWait)
			defer t.Stop()
			select {
			case <-v.mux.Closed(): // the host heard it and closed
			case <-t.C:
			}
		}
		v.mux.Close()
	}()
}

// ResumeSession comes back to the session ticket belongs to. It never raises
// a question at the host: it works, or the session has ended. After a network
// error the same ticket can be tried again.
func (n *Node) ResumeSession(peerIP, ticket string, cb ViewerCallbacks, control ControlCallbacks) (*SessionViewer, error) {
	attempt, err := n.NewSessionConnect()
	if err != nil {
		return nil, err
	}
	return attempt.ResumeSession(peerIP, ticket, cb, control)
}

// ResumeSession is Node.ResumeSession in a process without the engine.
func (v *MeshViewer) ResumeSession(peerIP, ticket string, cb ViewerCallbacks, control ControlCallbacks) (*SessionViewer, error) {
	return v.node.ResumeSession(peerIP, ticket, cb, control)
}

// ResumeSession is Node.ResumeSession for one attempt that can be cancelled.
func (a *SessionConnect) ResumeSession(peerIP, ticket string, cb ViewerCallbacks, control ControlCallbacks) (*SessionViewer, error) {
	if err := a.begin(); err != nil {
		return nil, err
	}
	if ticket == "" {
		return a.complete(nil, errSessionEnded)
	}
	return a.complete(a.node.connectSessionControlAttempt(peerIP, cb, control, a, session.Hello{Resume: ticket}))
}
