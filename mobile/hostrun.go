package mobile

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/session"
)

// The host's side of sessions. Every connection reads its hello on its own,
// so one that says nothing, or one a person is still being asked about, never
// holds up a viewer that comes back. One viewer at a time is served.
//
// A session (hostedSession) outlives its connections (hostConn): it is
// admitted once, and while its viewer is away nothing is connected.
// Everything that decides between staying, coming back and ending is changed
// under sessMu, so that Stop and a return cannot both win.

const (
	// maxOpening bounds connections that are not admitted yet, and
	// maxOpeningPerSource those of one device.
	maxOpening          = 16
	maxOpeningPerSource = 4
	// maxTurnWait is how long a viewer waits for another one's session to
	// end before it is turned away. It gives up itself after 70 seconds, and
	// nobody should be asked about a viewer that has left.
	maxTurnWait = 60 * time.Second
	// replaceWait is how long a new connection waits for the old one's
	// picture taking to finish. Afterwards it goes on: what the old one still
	// produces is thrown away.
	replaceWait = 2 * time.Second
	// helloWait is how long a connection may say nothing. A viewer sends its
	// hello with the first packet after connecting.
	helloWait = 6 * time.Second
)

// hostConn is one connection of a session.
type hostConn struct {
	session    *hostedSession
	conn       net.Conn
	name       string // the viewer's name and address as they were matched
	source     net.Addr
	control    bool // the viewer speaks the control channel
	offers     bool // the viewer can come back
	returning  bool
	mayControl bool // control was on when this viewer dropped
	guard      *activeSessionAccess
	gate       *session.HostControl
	input      *authorizedHostCallbacks
	paused     atomic.Bool // the viewer's app is in the background
	broken     atomic.Bool // the screen could not be captured
	doubtful   atomic.Bool // ended because the server has been silent too long
	done       chan struct{}
}

func (r *sessionHostRun) serve(name string, cb HostCallbacks) {
	defer close(r.done)
	var conns sync.WaitGroup
	defer conns.Wait()
	defer r.owner.stopSessionRun(r)
	for {
		conn, err := r.listener.Accept()
		if err != nil {
			return
		}
		if !r.open(conn) {
			conn.Close()
			continue
		}
		conns.Add(1)
		go func() {
			defer conns.Done()
			r.handle(conn, name, cb)
		}()
	}
}

func sourceOf(addr net.Addr) string {
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return ""
	}
	return host
}

// opening is a connection that is not admitted yet.
type opening struct {
	source string
	since  time.Duration
	spoke  bool // its hello has been read
}

// open takes a connection in, so that Stop reaches it while its hello or a
// person's answer is still awaited. The number is bounded. The viewer of the
// session there is keeps room: it may be coming back, and connections that
// say nothing, or wait their turn, must not keep it out.
func (r *sessionHostRun) open(conn net.Conn) bool {
	if conn.SetDeadline(time.Now().Add(r.helloTimeout)) != nil {
		return false
	}
	source := sourceOf(conn.RemoteAddr())
	sessMu.Lock()
	defer sessMu.Unlock()
	if r.stopped {
		return false
	}
	known := r.session != nil && r.session.source == source
	same, others := 0, 0
	var silent net.Conn // the one from here that has said nothing the longest
	for c, o := range r.opening {
		if o.source != source {
			others++
			continue
		}
		same++
		if !o.spoke && (silent == nil || o.since < r.opening[silent].since) {
			silent = c
		}
	}
	if same >= maxOpeningPerSource {
		if !known || silent == nil {
			return false
		}
		delete(r.opening, silent)
		silent.Close()
		same--
	}
	limit := maxOpening
	if !known {
		limit -= maxOpeningPerSource
	}
	if same+others >= limit {
		return false
	}
	if r.opening == nil {
		r.opening = map[net.Conn]*opening{}
	}
	r.opening[conn] = &opening{source: source, since: bootclock.Running()}
	return true
}

func (r *sessionHostRun) running() bool {
	sessMu.Lock()
	defer sessMu.Unlock()
	return !r.stopped && hosting == r
}

// handle runs one connection from its hello to its end.
func (r *sessionHostRun) handle(conn net.Conn, name string, cb HostCallbacks) {
	var c *hostConn
	m, err := session.AcceptHello(conn, name, func(h session.Hello, from net.Addr) session.Answer {
		sessMu.Lock()
		if o := r.opening[conn]; o != nil {
			o.spoke = true
		}
		sessMu.Unlock()
		var a session.Answer
		if h.Resume != "" {
			c, a = r.resume(conn, h, from)
		} else {
			c, a = r.ask(conn, h, from, cb)
		}
		return a
	})
	sessMu.Lock()
	delete(r.opening, conn)
	sessMu.Unlock()
	if err == nil && conn.SetDeadline(time.Time{}) != nil {
		m.Close()
	}
	if c == nil {
		conn.Close()
		return
	}
	if err != nil {
		// Admitted, but the answer did not reach the viewer. A new session then
		// never began: there is no ticket out there to come back with.
		conn.Close()
		sessMu.Lock()
		if !c.returning && c.session.live == c {
			r.overLocked(c.session, "lost")
		}
		sessMu.Unlock()
		r.connectionEnded(c, "lost", cb)
		return
	}
	r.connect(c, m, name, cb)
}

func refuse(reason string) (*hostConn, session.Answer) {
	return nil, session.Answer{Reason: reason}
}

// ask admits a viewer that is not coming back: by Always allow, or by asking
// someone. A hello for an attended host is not for this one.
func (r *sessionHostRun) ask(conn net.Conn, h session.Hello, from net.Addr, cb HostCallbacks) (*hostConn, session.Answer) {
	if h.RequireAttendedView {
		return refuse("attended viewing requires a local approval host")
	}
	if !r.running() {
		return refuse("host stopped")
	}
	if r.peerLookup == nil {
		return refuse("identity check failed")
	}
	name, key, ok := verifiedSessionPeer(r.peerLookup(), h.NodeName, from)
	if !ok {
		return refuse("identity check failed")
	}
	if peerWithKey(r.peerLookup(), key).Theirs() < access.View {
		return refuse("not allowed")
	}
	if conn.SetDeadline(time.Now().Add(maxTurnWait+70*time.Second)) != nil {
		return refuse("host stopped")
	}
	if !r.turn(conn) {
		return refuse("host is busy")
	}
	defer r.turnOver()
	// Nothing opens by itself on an old answer. So when Always allow could let
	// this viewer in, a server that has been silent is asked first, and a
	// phone that only slept decides by what holds today. Otherwise a person
	// decides, who can do that without the server and is not kept waiting.
	confirmed := false
	if p := peerWithKey(r.peerLookup(), key); r.sharing != nil && h.UserVerified && p.Workspace {
		if _, could := r.owner.sharing().Holds(sharingPeer(p)); could {
			confirmed = r.confirmed(p)
		}
	}
	// The waits may have outlived a map update.
	peers := r.peerLookup()
	if n, k, ok := verifiedSessionPeer(peers, h.NodeName, from); !ok || n != name || k != key {
		return refuse("identity check failed")
	}
	peer := peerWithKey(peers, key)
	if peer.Theirs() < access.View {
		return refuse("not allowed")
	}
	s := newHostedSession(peer, r.owner.sharing())
	// Without asking: only for a viewer the owner always allows, whose app has
	// just confirmed its user.
	if confirmed && peer.Workspace {
		if by, always := r.owner.sharing().Admit(sharingPeer(peer)); always {
			if level := min(by.Level, peer.Theirs()); level >= access.View {
				s.unattended, s.level, s.untilMS = true, level, by.UntilMS
			}
		}
	}
	if !s.unattended {
		// Android's consent UI waits up to 30 seconds. Give its reply a
		// separate bounded write window after the initial hello deadline.
		if conn.SetDeadline(time.Now().Add(70*time.Second)) != nil {
			return refuse("host stopped")
		}
		// Looked at with the turn held: a no is noted before the turn is over.
		// The same word as a no: the apps try again by themselves after any
		// other that they do not know.
		if r.owner.viewRest.Left(key, bootclock.Running()) > 0 {
			return refuse("refused")
		}
		accepted := cb.AcceptSession(name)
		if !r.running() {
			return refuse("host stopped")
		}
		if !accepted {
			// No, or no answer in time.
			r.owner.viewRest.Declined(key, bootclock.Running())
			return refuse("refused")
		}
		// Approval may outlive a map update. Resolve again before admission.
		peers = r.peerLookup()
		if n, k, ok := verifiedSessionPeer(peers, h.NodeName, from); !ok || n != name || k != key {
			return refuse("identity check failed")
		}
		if s.peer = peerWithKey(peers, key); s.peer.Theirs() < access.View {
			return refuse("not allowed")
		}
		r.owner.viewRest.Cleared(key)
	}
	c := &hostConn{session: s, conn: conn, name: name, source: from, control: h.ControlV1, offers: h.ResumeV1 && r.sharing != nil, done: make(chan struct{})}
	c.mayControl = s.unattended && s.level >= access.Control
	sessMu.Lock()
	if r.stopped || hosting != r || r.stopAsked == conn {
		sessMu.Unlock()
		return refuse("host stopped")
	}
	s.admitted, s.source = bootclock.Running(), sourceOf(from)
	if c.offers {
		s.ticket = newTicket()
	}
	// Someone may have come back while the person was deciding, and a viewer
	// that is away cannot come back past another one.
	old := r.session
	var live *hostConn
	if old != nil {
		by := "lost"
		if live = old.live; live != nil && !old.away {
			by = "host"
		}
		r.overLocked(old, by)
	}
	r.session, s.live = s, c
	sessMu.Unlock()
	r.settle(old, live, cb)
	return c, session.Answer{OK: true, Ticket: s.ticket}
}

// turn waits until no viewer is being served or asked about. Viewers that are
// away do not count.
func (r *sessionHostRun) turn(conn net.Conn) bool {
	for end := time.Now().Add(maxTurnWait); ; time.Sleep(25 * time.Millisecond) {
		sessMu.Lock()
		if r.stopped || hosting != r {
			sessMu.Unlock()
			return false
		}
		if r.asking == nil && (r.session == nil || r.session.away) {
			r.asking, r.stopAsked = conn, nil
			sessMu.Unlock()
			return true
		}
		sessMu.Unlock()
		if time.Now().After(end) {
			return false
		}
	}
}

func (r *sessionHostRun) turnOver() { sessMu.Lock(); r.asking = nil; sessMu.Unlock() }

// settle finishes a session that was just ended under sessMu: its connection
// is closed and given a moment to stop working, or, when there was none, its
// end is told now.
func (r *sessionHostRun) settle(old *hostedSession, live *hostConn, cb HostCallbacks) {
	if old == nil {
		return
	}
	if live == nil {
		r.finish(old, cb)
		return
	}
	live.close()
	live.wait()
}

// close ends the connection. What it still sends or captures counts for
// nothing.
func (c *hostConn) close() {
	sessMu.Lock()
	guard := c.guard
	sessMu.Unlock()
	if guard != nil {
		guard.end()
	}
	c.conn.Close()
}

func (c *hostConn) wait() {
	t := time.NewTimer(replaceWait)
	defer t.Stop()
	select {
	case <-c.done:
	case <-t.C:
	}
}

// connect serves an admitted connection until it ends.
func (r *sessionHostRun) connect(c *hostConn, m *session.Mux, name string, cb HostCallbacks) {
	s := c.session
	key := s.peer.PublicKey
	serving := func() bool {
		sessMu.Lock()
		defer sessMu.Unlock()
		return !r.stopped && hosting == r && r.session == s && !s.over && s.live == c
	}
	guard := &activeSessionAccess{mux: m, current: func() bool {
		return serving() && r.allowed(s, c) && r.trusted(s, c)
	}}
	mayControl := func() bool {
		return !guard.revoked.Load() && s.may(peerWithKey(r.peerLookup(), key)) >= levelControl
	}
	// A viewer that lost its access is cut off, so that it hears of it at once:
	// the filter would hold back a gentle end. When sharing stops, or another
	// connection of the same viewer takes over, the end goes the usual way and
	// says why.
	guard.denied = func() {
		if serving() {
			session.CutOff(c.conn)
		}
	}
	guarded := &authorizedHostCallbacks{HostCallbacks: cb, access: guard, mayControl: mayControl, conn: c, video: &r.video}
	var control *session.HostControl
	inputs := func() {}
	if r.controlCB != nil {
		tell := func(status session.ControlStatus) {
			if guard.allowed() {
				b, _ := json.Marshal(status)
				r.controlCB.OnControl(string(b))
			}
		}
		onRequest := func(status session.ControlStatus) {
			if status.State == "pending" && !mayControl() {
				// The owner shares the picture only: nobody is asked.
				_ = control.Decide(status.Session, status.Request, false)
				return
			}
			switch status.State {
			case "pending":
				if r.owner.controlRest.Left(key, bootclock.Running()) > 0 {
					_ = control.Decide(status.Session, status.Request, false)
					return
				}
				s.asked.Store(true)
			case "declined":
				// The viewer took its request back. Before it was answered that
				// counts as a no, or asking and taking back would go on for ever.
				if s.asked.Swap(false) {
					r.owner.controlRest.Declined(key, bootclock.Running())
				}
			case "allowed":
				s.controls()
			}
			inputs()
			// What the phone takes may have just changed, and the revision with
			// it. The app keeps only a status it reads back as the current one,
			// so it is told the request as it now is.
			if now := control.Snapshot(); now.Session == status.Session && now.Request == status.Request && now.State == status.State {
				status = now
			}
			tell(status)
		}
		if c.mayControl {
			control = session.NewGrantedHostControl(onRequest, mayControl)
		} else {
			control = session.NewHostControl(onRequest)
		}
		// Which input the phone takes goes out with the first status. One
		// asking at a time, so that an answer read before the app changed is
		// never set after a newer one.
		var asking sync.Mutex
		inputs = func() {
			asking.Lock()
			defer asking.Unlock()
			control.SetInputs(splitInputs(guarded.ControlInputs()))
		}
		inputs()
		guard.tick = func() {
			st := control.Snapshot()
			// Control that is taken away ends at once and the viewer is told.
			if (st.State == "allowed" || st.State == "paused" || st.State == "pending") && !mayControl() {
				if control.Revoke(st.Session, st.Request) == nil {
					tell(control.Snapshot())
				}
			}
			if st.State != "allowed" {
				guarded.release()
			}
		}
	}
	sessMu.Lock()
	c.guard, c.gate, c.input = guard, control, guarded
	current := r.session == s && s.live == c && !s.over && !r.stopped
	if current {
		r.control, r.controlAccess, r.controlInputs = control, guard, inputs
	}
	sessMu.Unlock()
	if !current {
		// Stopped or replaced while the answer was on its way.
		m.Close()
		r.connectionEnded(c, "host", cb)
		return
	}
	go guard.watch()
	if !c.returning {
		s.start()
		if s.unattended {
			r.sharing.OnUnattended(s.notice())
		}
	} else {
		r.told.drain() // OnViewerBack comes before the first picture
	}
	h := session.ServeHostWithOptions(m, &appCapturer{cb: guarded}, &appInjector{cb: guarded}, hostFPS, session.HostOptions{
		Control: control, NegotiateControl: c.control,
		ScreenBytesPerSecond: r.owner.screenRate(c.source),
		// A session whose video could not be shown goes on as pictures.
		NoVideo: s.noVideo.Load(),
		// One line every few seconds while pictures go: what the link and the
		// relay allow, for comparing devices and paths. No picture content.
		OnScreenStats: func(st session.ScreenStats) { log.Print(st.String()) },
		OnChat:        func(cm session.ChatMessage) { b, _ := json.Marshal(cm); guarded.OnChat(string(b)) },
		OnFile:        guarded.OnFile,
	})
	if c.offers {
		_ = session.ServePresence(m, func(state string) bool { return r.presence(c, m, state, cb) })
	}
	sh := &SessionHost{control: control, host: h, mux: m, nodeName: name, access: guard}
	sessMu.Lock()
	if r.session == s && s.live == c && !r.stopped {
		r.active = sh
	}
	sessMu.Unlock()
	<-m.Closed()
	// Asked before anything else changes: was it still allowed?
	by := "lost"
	switch {
	case guard.revoked.Load():
		if !c.doubtful.Load() {
			by = "permission"
		}
	case c.offers: // it says goodbye when it means it
	case m.PeerEnded():
		by = "viewer"
	}
	// A viewer that leaves its question about control and comes back would
	// have it asked anew. Not when it is this device that ended the session.
	if s.asked.Swap(false) && by != "permission" && r.running() {
		r.owner.controlRest.Declined(key, bootclock.Running())
	}
	h.Stop()
	guarded.release()
	sessMu.Lock()
	if r.active == sh {
		r.active = nil
	}
	if r.controlAccess == guard {
		r.control, r.controlAccess, r.controlInputs = nil, nil, nil
	}
	sessMu.Unlock()
	r.connectionEnded(c, by, cb)
}

// allowed reports whether the session's viewer is still the one admitted and
// may still view. Caller holds no lock.
func (r *sessionHostRun) allowed(s *hostedSession, c *hostConn) bool {
	if r.peerLookup == nil {
		return false
	}
	peers := r.peerLookup()
	if c != nil {
		name, key, ok := verifiedSessionPeer(peers, c.name, c.source)
		if !ok || name != c.name || key != s.peer.PublicKey {
			return false
		}
	}
	now := peerWithKey(peers, s.peer.PublicKey)
	return now.Workspace == s.peer.Workspace && now.OwnerID == s.peer.OwnerID && now.DeviceID == s.peer.DeviceID && s.may(now) >= levelView
}

// confirmed reports whether the control server has lately said who is allowed.
// When it has not it is asked now, and the answer waited for. Networks that
// are not a workspace's have nobody to ask.
func (r *sessionHostRun) confirmed(peer daemon.SessionPeer) bool {
	return !peer.Workspace || r.owner == nil || r.owner.d == nil || r.owner.d.Confirm()
}

// trusted reports whether a running session may go on, as far as the age of
// the server's last answer goes (daemon.Trusted).
func (r *sessionHostRun) trusted(s *hostedSession, c *hostConn) bool {
	if !s.peer.Workspace || r.owner == nil || r.owner.d == nil {
		return true
	}
	if r.owner.d.Trusted(&s.doubt, !s.unattended, s.admitted) {
		return true
	}
	c.doubtful.Store(true)
	return false
}

// connectionEnded decides what the end of a connection means: the session is
// over, or its viewer is away.
func (r *sessionHostRun) connectionEnded(c *hostConn, by string, cb HostCallbacks) {
	defer close(c.done)
	s := c.session
	sessMu.Lock()
	if s.live != c {
		sessMu.Unlock()
		return // replaced: the session goes on in another connection
	}
	s.live = nil
	s.controlOn = c.gate != nil && c.gate.LastState() == "allowed"
	stays := !s.over && by == "lost" && !c.doubtful.Load() && s.ticket != "" && !c.broken.Load() && !r.stopped && bootclock.Running()-s.admitted < resumeLimit
	if stays {
		r.awayLocked(s, cb)
	} else {
		r.overLocked(s, by)
	}
	sessMu.Unlock()
	if stays {
		r.told.drain()
		return
	}
	r.finish(s, cb)
}

// overLocked ends a session for good, whoever does it first. Caller holds
// sessMu and then calls finish, or leaves that to the connection.
func (r *sessionHostRun) overLocked(s *hostedSession, by string) {
	if !s.over {
		if s.byHost.Load() {
			by = "host"
		}
		s.over, s.by = true, by
		s.ticket, s.previous, s.picture = "", "", nil
	}
}

// finish tells the end of a session, once.
func (r *sessionHostRun) finish(s *hostedSession, cb HostCallbacks) {
	s.ended.Do(func() {
		sessMu.Lock()
		if r.session == s {
			r.session = nil
		}
		if s.awayTold && r.sharing != nil {
			b, _ := json.Marshal(struct {
				Session string `json:"session"`
			}{s.id})
			r.told.add(func() { r.sharing.OnViewerGone(string(b)) })
		}
		r.told.add(cb.OnSessionEnd)
		by := s.by
		sessMu.Unlock()
		if s.peer.Workspace && s.started.Load() {
			s.store.SessionEnded(s.id, by)
		}
	})
	r.told.drain()
}

// end is Stop for the session, whether its viewer is here or away.
func (r *sessionHostRun) end(by string, cb HostCallbacks) {
	sessMu.Lock()
	s := r.session
	var live *hostConn
	if s != nil {
		live = s.live
		r.overLocked(s, by)
	}
	sessMu.Unlock()
	switch {
	case s == nil:
	case live != nil:
		live.close() // its own worker tells the end
	default:
		r.finish(s, cb)
	}
}

// StopSessionHost closes only the host this node owns. No callback/worker wait
// happens under sessMu, since application callbacks also use shared state.
func (n *Node) StopSessionHost() {
	sessMu.Lock()
	r := hosting
	sessMu.Unlock()
	if r != nil && r.owner == n {
		n.stopSessionRun(r)
	}
}

func (n *Node) stopSessionRun(r *sessionHostRun) {
	sessMu.Lock()
	if r.owner != n || r.stopped {
		sessMu.Unlock()
		return
	}
	r.stopped = true
	if hosting == r {
		hosting = nil
	}
	opening, active := r.opening, r.active
	r.opening, r.active = nil, nil
	sessMu.Unlock()
	r.listener.Close()
	for conn := range opening {
		conn.Close()
	}
	r.end("host", r.cb)
	if active != nil {
		active.host.Stop()
	}
}

// EndActiveSession is Stop: it ends the running session, also one whose
// viewer is away, and one still being answered, and the device goes on waiting
// for the next. With pause it also pauses Always allow, first, so that the
// viewer cannot come straight back.
func (n *Node) EndActiveSession(pause bool) {
	sessMu.Lock()
	r := hosting
	if r == nil || r.owner != n || r.stopped {
		r = nil
	} else if r.session != nil {
		r.session.byHost.Store(true)
	}
	sessMu.Unlock()
	if pause {
		_ = n.PauseAlways()
	}
	if r == nil {
		return
	}
	sessMu.Lock()
	asking := r.asking
	r.stopAsked = asking
	sessMu.Unlock()
	r.end("host", r.cb)
	if asking != nil {
		asking.Close()
	}
}

// serial runs callbacks one at a time in the order they were added. add is
// cheap and may be called under sessMu; drain runs them and must not be.
type serial struct {
	mu      sync.Mutex
	queue   []func()
	running bool
}

func (s *serial) add(f func()) { s.mu.Lock(); s.queue = append(s.queue, f); s.mu.Unlock() }

func (s *serial) drain() {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	for len(s.queue) > 0 {
		f := s.queue[0]
		s.queue = s.queue[1:]
		s.mu.Unlock()
		f()
		s.mu.Lock()
	}
	s.running = false
	s.mu.Unlock()
}

// maxHeldPointers is how many fingers (or, from an older viewer, the button)
// one viewer can hold down: more than any phone takes at once.
const maxHeldPointers = 32

type authorizedHostCallbacks struct {
	HostCallbacks
	access     *activeSessionAccess
	mayControl func() bool // asked for every event; nil in tests of access alone
	conn       *hostConn   // nil in tests of access alone

	mu   sync.Mutex
	held map[int]session.InputEvent // the pointers the viewer holds down, by id
	shut bool                       // the connection ended
	sent bool                       // this connection has had a picture

	video    *videoOwner // the run's encoder; nil in tests of access alone
	vmu      sync.Mutex  // video state, below
	vpaused  bool        // NextVideo saw the viewer paused
	vwaitKey bool        // dropping delta units until a keyframe
	vlastAsk time.Time   // when a keyframe was last asked for
	vkeyDue  time.Time   // the encoder's first keyframe is due by then; zero once one, or a still, came
}

func (c *authorizedHostCallbacks) Capture() ([]byte, error) {
	if !c.access.allowed() {
		return nil, errors.New("session authorization ended")
	}
	if c.conn != nil && c.conn.paused.Load() {
		return nil, nil
	}
	frame, err := c.HostCallbacks.Capture()
	// Do not publish a frame whose platform capture outlived authorization.
	if !c.access.allowed() {
		return nil, errors.New("session authorization ended")
	}
	if c.conn == nil {
		return frame, err
	}
	if err != nil {
		c.conn.broken.Store(true)
		return nil, err
	}
	s := c.conn.session
	sessMu.Lock()
	defer sessMu.Unlock()
	if s.over || s.live != c.conn {
		return nil, errors.New("session authorization ended")
	}
	if len(frame) > 0 {
		if s.ticket != "" {
			s.picture = frame
		}
	} else if !c.sent {
		// The app makes no picture while the screen stays the same. A viewer
		// that came back still needs one.
		frame = s.picture
	}
	if c.conn.paused.Load() {
		return nil, nil
	}
	c.sent = c.sent || len(frame) > 0
	if len(frame) == 0 {
		return nil, nil
	}
	return frame, nil
}

func (c *authorizedHostCallbacks) Inject(event string) {
	if !c.access.allowed() || c.mayControl != nil && !c.mayControl() {
		return
	}
	if c.conn == nil {
		c.HostCallbacks.Inject(event)
		return
	}
	var ev session.InputEvent
	known := json.Unmarshal([]byte(event), &ev) == nil
	c.mu.Lock()
	defer c.mu.Unlock()
	// Asked under the lock that release takes: nothing is pressed after it.
	if c.shut || c.conn.paused.Load() || c.access.revoked.Load() {
		return
	}
	// Only a pointer is held. The app acts on a key or nav event whatever its
	// action says, so letting go of one would do it a second time.
	if known && ev.Kind == "pointer" {
		switch ev.Action {
		case "down":
			if _, again := c.held[ev.ID]; !again && len(c.held) >= maxHeldPointers {
				return // it could not be let go of later
			}
			if c.held == nil {
				c.held = map[int]session.InputEvent{}
			}
			c.held[ev.ID] = ev
		case "up", "cancel":
			delete(c.held, ev.ID)
		}
	}
	c.HostCallbacks.Inject(event)
}

// splitInputs reads the app's comma separated list of inputs it takes.
func splitInputs(list string) []string {
	var out []string
	for _, in := range strings.Split(list, ",") {
		if in = strings.TrimSpace(in); in != "" {
			out = append(out, in)
		}
	}
	return out
}

// release lets go of every pointer the viewer holds down.
func (c *authorizedHostCallbacks) release() {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.access.mux.Closed():
		c.shut = true
	default:
	}
	for id, ev := range c.held {
		delete(c.held, id)
		// A finger that is lifted would still tap; a cancelled one does not.
		ev.Action = "cancel"
		b, _ := json.Marshal(ev)
		c.HostCallbacks.Inject(string(b))
	}
}

func (c *authorizedHostCallbacks) OnChat(message string) {
	if c.access.allowed() {
		c.HostCallbacks.OnChat(message)
	}
}
func (c *authorizedHostCallbacks) OnFile(name string, size int64) {
	if c.access.allowed() {
		c.HostCallbacks.OnFile(name, size)
	}
}

// peerWithKey is the peer that holds key, as it is now.
func peerWithKey(peers []daemon.SessionPeer, key string) daemon.SessionPeer {
	for _, p := range peers {
		if p.PublicKey == key {
			return p
		}
	}
	return daemon.SessionPeer{Workspace: true} // nobody: no access
}
