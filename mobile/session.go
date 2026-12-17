package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/session"
)

// Session support for the apps: the engine runs the protocol, the app
// supplies screen frames and input injection through callbacks because
// both live in platform APIs (MediaProjection, AccessibilityService).
//
// The session listens and dials on the node's mesh IP: packets for a
// phone's own mesh address are delivered to the local stack from the
// tunnel, so no extra plumbing is needed.

// SessionPort is the mesh port sessions live on.
const SessionPort = netmap.SessionPort

// HostCallbacks is implemented by the app hosting a session.
type HostCallbacks interface {
	// Capture returns one JPEG frame, or nil when the screen is
	// unchanged since the last call.
	Capture() ([]byte, error)
	// ScreenWidth and ScreenHeight return the capture dimensions in
	// pixels. (Two methods because gomobile callbacks return one value.)
	ScreenWidth() int
	ScreenHeight() int
	// Inject applies one input event, JSON-encoded session.InputEvent.
	Inject(evJSON string)
	// AcceptSession decides whether an incoming session from the named
	// peer node may start. Called on a worker goroutine; the app shows
	// its consent UI here and blocks on the answer. The label has been
	// matched to the encrypted mesh TCP source/current peer map; it is not
	// proof of a Multies person, workspace membership or separate control consent.
	AcceptSession(peerNodeName string) bool
	// OnChat delivers one incoming chat message, JSON-encoded.
	OnChat(msgJSON string)
	// OnFile reports a finished incoming file transfer.
	OnFile(name string, size int64)
	// OnSessionEnd fires when the session closes.
	OnSessionEnd()
}

// ViewerCallbacks is implemented by the app viewing a session.
type ViewerCallbacks interface {
	// OnFrame delivers one screen update's JPEG bytes.
	OnFrame(jpeg []byte)
	// OnChat delivers one incoming chat message, JSON-encoded.
	OnChat(msgJSON string)
	// OnClosed fires when the session ends.
	OnClosed()
}

// ControlCallbacks receives typed control state as JSON, never chat.
// On a host only peer requests/cancellation invoke it; local decisions use
// bound Node methods and are never inferred from the callback text.
type ControlCallbacks interface{ OnControl(stateJSON string) }

// SessionHost is the hosting side of one incoming session.
type SessionHost struct {
	control  *session.HostControl
	host     *session.Host
	mux      *session.Mux
	nodeName string
	access   *activeSessionAccess
}

// SessionViewer is the viewing side of an outgoing session.
type SessionViewer struct {
	control *session.ViewerControl
	viewer  *session.Viewer
	mux     *session.Mux
	node    *Node
	access  *activeSessionAccess
}

type sessionHostRun struct {
	control       *session.HostControl
	controlAccess *activeSessionAccess
	controlCB     ControlCallbacks
	owner         *Node
	listener      net.Listener
	pending       net.Conn
	active        *SessionHost
	stopped       bool
	done          chan struct{}
	helloTimeout  time.Duration
	peerLookup    func() []daemon.SessionPeer
	sharing       SharingCallbacks // nil: Always allow lets nobody in
	session       *hostedSession   // the admitted one, guarded by sessMu
}

var (
	sessMu  sync.Mutex
	hosting *sessionHostRun
)

// Accept tracks a connection even while the peer handshake or consent blocks.
// Closing only the listener would leave that accepted connection alive.
func (r *sessionHostRun) Accept() (net.Conn, error) {
	conn, err := r.listener.Accept()
	if err != nil {
		return nil, err
	}
	sessMu.Lock()
	defer sessMu.Unlock()
	if r.stopped {
		conn.Close()
		return nil, net.ErrClosed
	}
	if err := conn.SetDeadline(time.Now().Add(r.helloTimeout)); err != nil {
		conn.Close()
		return nil, err
	}
	r.pending = conn
	return conn, nil
}
func (r *sessionHostRun) Close() error   { return r.listener.Close() }
func (r *sessionHostRun) Addr() net.Addr { return r.listener.Addr() }

// StartSessionHost begins accepting on the node's mesh IP. Only this node
// can stop its host; stale workers/consent cannot replace a newer host.
func (n *Node) StartSessionHost(cb HostCallbacks) error {
	return n.StartSessionHostWithControl(cb, nil)
}

// StartSessionHostWithControl enables view-only-by-default attended input.
// Without a capable viewer no wire grant exists and input remains disabled.
func (n *Node) StartSessionHostWithControl(cb HostCallbacks, controlCB ControlCallbacks) error {
	return n.listenForSessions(cb, controlCB, nil)
}

func (n *Node) listenForSessions(cb HostCallbacks, controlCB ControlCallbacks, sharing SharingCallbacks) error {
	ip := n.d.Status().IPv4
	if ip == "" {
		return errors.New("not up")
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(ip, fmt.Sprint(SessionPort)))
	if err != nil {
		return err
	}
	return n.startSessionHostSharing(ln, n.d.Status().NodeName, cb, 15*time.Second, n.d.SessionPeers, controlCB, sharing)
}

func (n *Node) startSessionHost(ln net.Listener, name string, cb HostCallbacks) error {
	return n.startSessionHostTimeout(ln, name, cb, 15*time.Second)
}
func (n *Node) startSessionHostTimeout(ln net.Listener, name string, cb HostCallbacks, helloTimeout time.Duration) error {
	return n.startSessionHostWithPeerLookup(ln, name, cb, helloTimeout, func() []daemon.SessionPeer {
		if n.d == nil {
			return nil
		}
		return n.d.SessionPeers()
	})
}

// The lookup is supplied by the owning daemon in production. Tests inject a
// fixed peer map, never an accept-all fallback when daemon state is missing.
func (n *Node) startSessionHostWithPeerLookup(ln net.Listener, name string, cb HostCallbacks, helloTimeout time.Duration, lookup func() []daemon.SessionPeer) error {
	return n.startSessionHostWithControlLookup(ln, name, cb, helloTimeout, lookup, nil)
}
func (n *Node) startSessionHostWithControlLookup(ln net.Listener, name string, cb HostCallbacks, helloTimeout time.Duration, lookup func() []daemon.SessionPeer, controlCB ControlCallbacks) error {
	return n.startSessionHostSharing(ln, name, cb, helloTimeout, lookup, controlCB, nil)
}
func (n *Node) startSessionHostSharing(ln net.Listener, name string, cb HostCallbacks, helloTimeout time.Duration, lookup func() []daemon.SessionPeer, controlCB ControlCallbacks, sharing SharingCallbacks) error {
	if cb == nil {
		ln.Close()
		return errors.New("session callbacks required")
	}
	sessMu.Lock()
	if n.sessionClosed {
		sessMu.Unlock()
		ln.Close()
		return errors.New("node is closed")
	}
	if hosting != nil {
		sessMu.Unlock()
		ln.Close()
		return errors.New("session host already running")
	}
	run := &sessionHostRun{controlCB: controlCB, owner: n, listener: ln, done: make(chan struct{}), helloTimeout: helloTimeout, peerLookup: lookup, sharing: sharing}
	hosting = run
	sessMu.Unlock()
	if sharing != nil {
		run.watchSharing(sharing)
	}
	go run.serve(name, cb)
	return nil
}

func (r *sessionHostRun) serve(name string, cb HostCallbacks) {
	defer close(r.done)
	defer r.owner.stopSessionRun(r)
	for {
		var peerControl bool
		var admittedName, admittedKey string
		var admittedSource net.Addr
		var hosted *hostedSession
		m, err := session.Listen(r, name, func(h session.Hello, from net.Addr) (bool, string) {
			sessMu.Lock()
			valid := !r.stopped && hosting == r
			sessMu.Unlock()
			if !valid {
				return false, "host stopped"
			}
			if r.peerLookup == nil {
				return false, "identity check failed"
			}
			verifiedName, verifiedKey, ok := verifiedSessionPeer(r.peerLookup(), h.NodeName, from)
			if !ok {
				return false, "identity check failed"
			}
			peer := peerWithKey(r.peerLookup(), verifiedKey)
			if peer.Theirs() < access.View {
				return false, "not allowed"
			}
			// Without asking: only for a viewer the owner always allows, whose
			// app has just confirmed its user.
			if r.sharing != nil && h.UserVerified && peer.Workspace {
				if by, always := r.owner.sharing().Admit(sharingPeer(peer)); always {
					if level := min(by.Level, peer.Theirs()); level >= access.View {
						admittedName, admittedKey, admittedSource = verifiedName, verifiedKey, from
						peerControl = h.ControlV1
						hosted = newHostedSession(peer, r.owner.sharing())
						hosted.unattended, hosted.level, hosted.untilMS = true, level, by.UntilMS
						return true, ""
					}
				}
			}
			// Android's consent UI waits up to 30 seconds. Give its reply a
			// separate bounded write window after the initial hello deadline.
			sessMu.Lock()
			conn := r.pending
			sessMu.Unlock()
			if conn == nil || conn.SetDeadline(time.Now().Add(70*time.Second)) != nil {
				return false, "host stopped"
			}
			accepted := cb.AcceptSession(verifiedName)
			sessMu.Lock()
			valid = !r.stopped && hosting == r
			sessMu.Unlock()
			if !valid {
				return false, "host stopped"
			}
			if !accepted {
				return false, "refused"
			}
			// Approval may outlive a map update. Resolve again before admission.
			currentName, currentKey, current := verifiedSessionPeer(r.peerLookup(), h.NodeName, from)
			if !current || currentName != verifiedName || currentKey != verifiedKey {
				return false, "identity check failed"
			}
			if peer = peerWithKey(r.peerLookup(), currentKey); peer.Theirs() < access.View {
				return false, "not allowed"
			}
			admittedName, admittedKey, admittedSource = currentName, currentKey, from
			peerControl = h.ControlV1
			hosted = newHostedSession(peer, r.owner.sharing())
			return true, ""
		})
		sessMu.Lock()
		pending := r.pending
		r.pending = nil
		if err != nil {
			// A rejected/malformed accepted peer is not a listener failure.
			// Keep serving after closing its connection, unless stopped.
			retry := pending != nil && !r.stopped && hosting == r
			sessMu.Unlock()
			if pending != nil {
				pending.Close()
			}
			if retry {
				continue
			}
			return
		}
		if r.stopped || hosting != r {
			sessMu.Unlock()
			m.Close()
			return
		}
		if err := pending.SetDeadline(time.Time{}); err != nil {
			sessMu.Unlock()
			m.Close()
			continue
		}
		guard := &activeSessionAccess{mux: m, current: func() bool {
			sessMu.Lock()
			valid := !r.stopped && hosting == r
			sessMu.Unlock()
			if !valid || r.peerLookup == nil || hosted == nil {
				return false
			}
			peers := r.peerLookup()
			currentName, currentKey, ok := verifiedSessionPeer(peers, admittedName, admittedSource)
			return ok && currentName == admittedName && currentKey == admittedKey && hosted.may(peerWithKey(peers, admittedKey)) >= levelView
		}}
		mayControl := func() bool {
			return !guard.revoked.Load() && r.peerLookup != nil && hosted.may(peerWithKey(r.peerLookup(), admittedKey)) >= levelControl
		}
		var control *session.HostControl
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
				if status.State == "allowed" {
					hosted.controls()
				}
				tell(status)
			}
			if hosted.unattended && hosted.level >= levelControl {
				control = session.NewGrantedHostControl(onRequest, mayControl)
			} else {
				control = session.NewHostControl(onRequest)
			}
			// Control that is taken away ends at once and the viewer is told.
			guard.tick = func() {
				if st := control.Snapshot(); (st.State == "allowed" || st.State == "paused" || st.State == "pending") && !mayControl() {
					if control.Revoke(st.Session, st.Request) == nil {
						tell(control.Snapshot())
					}
				}
			}
		}
		r.control, r.controlAccess, r.session = control, guard, hosted
		guarded := &authorizedHostCallbacks{HostCallbacks: cb, access: guard, mayControl: mayControl}
		// Keep the connection reachable by Stop while application geometry
		// initializes, before the active Host exists.
		r.pending = pending
		go guard.watch()
		// Geometry is application code. Do not hold the host lifecycle lock
		// while it or any other callback may consult the current authorization.
		sessMu.Unlock()
		hosted.start()
		if hosted.unattended {
			r.sharing.OnUnattended(hosted.notice())
		}
		h := session.ServeHostWithOptions(m, &appCapturer{cb: guarded}, &appInjector{cb: guarded}, hostFPS, session.HostOptions{
			Control: control, NegotiateControl: peerControl,
			ScreenBytesPerSecond: r.owner.screenRate(admittedSource),
			OnChat: func(cm session.ChatMessage) { b, _ := json.Marshal(cm); guarded.OnChat(string(b)) },
			OnFile: guarded.OnFile,
		})
		sh := &SessionHost{control: control, host: h, mux: m, nodeName: name, access: guard}
		sessMu.Lock()
		if r.pending == pending {
			r.pending = nil
		}
		if r.stopped || hosting != r {
			r.session = nil
			sessMu.Unlock()
			h.Stop()
			hosted.byHost.Store(true)
			hosted.finish(m, true)
			cb.OnSessionEnd()
			return
		}
		r.active = sh
		sessMu.Unlock()
		<-m.Closed()
		// Asked before anything else changes: was it still allowed?
		allowed := !guard.revoked.Load()
		h.Stop()
		sessMu.Lock()
		if r.active == sh {
			r.active = nil
			r.control, r.controlAccess = nil, nil
		}
		r.session = nil
		stopped := r.stopped
		sessMu.Unlock()
		if stopped {
			hosted.byHost.Store(true)
		}
		hosted.finish(m, allowed)
		cb.OnSessionEnd()
		if stopped {
			return
		}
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
	pending, active := r.pending, r.active
	r.pending = nil
	r.active = nil
	sessMu.Unlock()
	r.listener.Close()
	if pending != nil {
		pending.Close()
	}
	if active != nil {
		active.host.Stop()
	}
}

// SendChat sends a host-side chat line.
func (h *SessionHost) SendChat(text string) error {
	if h.access != nil && !h.access.allowed() {
		return errors.New("session authorization ended")
	}
	return h.host.SendChat(h.nodeName, text)
}

// SessionControlStatus is private local state for the current hosted session.
func (n *Node) SessionControlStatus() string {
	sessMu.Lock()
	r := hosting
	var control *session.HostControl
	if r != nil && r.owner == n && !r.stopped {
		control = r.control
	}
	sessMu.Unlock()
	if control == nil {
		return `{"state":"unavailable"}`
	}
	b, _ := json.Marshal(control.Snapshot())
	return string(b)
}
func (n *Node) hostControlFor(sessionID, request string) (*session.HostControl, error) {
	sessMu.Lock()
	r := hosting
	var control *session.HostControl
	var access *activeSessionAccess
	if r != nil && r.owner == n && !r.stopped {
		control, access = r.control, r.controlAccess
	}
	sessMu.Unlock()
	if control == nil || access == nil || !access.allowed() {
		return nil, errors.New("control unavailable")
	}
	st := control.Snapshot()
	if st.Session != sessionID || st.Request != request {
		return nil, errors.New("stale control decision")
	}
	return control, nil
}
func (n *Node) DecideSessionControl(sessionID, request string, allow bool) error {
	c, err := n.hostControlFor(sessionID, request)
	if err != nil {
		return err
	}
	if !allow {
		return c.Decide(sessionID, request, false)
	}
	sessMu.Lock()
	r := hosting
	var hosted *hostedSession
	if r != nil && r.owner == n && r.control == c {
		hosted = r.session
	}
	sessMu.Unlock()
	if hosted == nil || hosted.may(peerWithKey(r.peerLookup(), hosted.peer.PublicKey)) < access.Control {
		_ = c.Decide(sessionID, request, false)
		return errors.New("This device is shared for viewing only.")
	}
	if err := c.Decide(sessionID, request, true); err != nil {
		return err
	}
	hosted.controls()
	return nil
}
func (n *Node) PauseSessionControl(sessionID, request string) error {
	c, err := n.hostControlFor(sessionID, request)
	if err != nil {
		return err
	}
	return c.Pause(sessionID, request)
}
func (n *Node) RevokeSessionControl(sessionID, request string) error {
	c, err := n.hostControlFor(sessionID, request)
	if err != nil {
		return err
	}
	return c.Revoke(sessionID, request)
}

// RefuseSessionControlForSetting ends the request because this phone cannot
// give control until its owner turns on a setting (Mnet's Accessibility
// service): a pending or paused request is declined, an allowed one revoked.
// The viewer is told that reason and shows its own sentence for it. Viewing
// goes on.
func (n *Node) RefuseSessionControlForSetting(sessionID, request string) error {
	c, err := n.hostControlFor(sessionID, request)
	if err != nil {
		return err
	}
	return c.Refuse(sessionID, request, session.ControlReasonHostSetting)
}

// ConnectSession dials a peer's session host by mesh IP.
func (n *Node) ConnectSession(peerIP string, cb ViewerCallbacks) (*SessionViewer, error) {
	return n.ConnectSessionWithControl(peerIP, cb, nil)
}

// ConnectSessionWithControl enables input only after the host's typed grant.
func (n *Node) ConnectSessionWithControl(peerIP string, cb ViewerCallbacks, controlCB ControlCallbacks) (*SessionViewer, error) {
	attempt, err := n.NewSessionConnect()
	if err != nil {
		return nil, err
	}
	return attempt.ConnectWithControl(peerIP, cb, controlCB)
}

// ConnectSessionVerified is ConnectSessionWithControl for an app that says
// whether it confirmed its user by face, fingerprint or passcode in the last
// 60 seconds. Only then can a device let the viewer in without asking.
func (n *Node) ConnectSessionVerified(peerIP string, userVerified bool, cb ViewerCallbacks, control ControlCallbacks) (*SessionViewer, error) {
	attempt, err := n.NewSessionConnect()
	if err != nil {
		return nil, err
	}
	return attempt.ConnectSessionVerified(peerIP, userVerified, cb, control)
}
func (n *Node) connectSessionControlAttempt(peerIP string, cb ViewerCallbacks, controlCB ControlCallbacks, attempt *SessionConnect, userVerified bool) (*SessionViewer, error) {
	sessMu.Lock()
	closed := n.sessionClosed
	sessMu.Unlock()
	if closed {
		return nil, errors.New("node is closed")
	}
	if cb == nil {
		return nil, errors.New("viewer callbacks required")
	}
	self, up := n.sessionSelf()
	if !up {
		return nil, errors.New("mesh is not up")
	}
	requestedIP, err := netip.ParseAddr(peerIP)
	if err != nil || !requestedIP.Is4() {
		return nil, errors.New("session destination must be a mesh IPv4 address")
	}
	source := &net.TCPAddr{IP: net.IP(requestedIP.AsSlice()), Port: SessionPort}
	expectedName, expectedKey, ok := verifiedSessionDestination(n.sessionPeers(), source)
	if !ok {
		return nil, errors.New("session destination is not an authorized peer")
	}
	if peerWithKey(n.sessionPeers(), expectedKey).Yours() < access.View {
		return nil, errors.New("This device is not shared with you.")
	}
	lookup := func() []daemon.SessionPeer {
		peers := n.sessionPeers()
		name, key, current := verifiedSessionPeer(peers, expectedName, source)
		if !current || name != expectedName || key != expectedKey || peerWithKey(peers, expectedKey).Yours() < access.View {
			return nil
		}
		return peers
	}
	conn, err := dialMeshTCPContext(attempt.ctx, self.IPv4, net.JoinHostPort(peerIP, fmt.Sprint(SessionPort)), 10*time.Second)
	if err != nil {
		return nil, sessionDialError(err)
	}
	if err := attempt.attach(conn); err != nil {
		return nil, err
	}
	return n.connectAuthorizedSessionVerified(conn, self.Name, cb, 70*time.Second, lookup, controlCB, userVerified)
}

// connectAuthorizedSession binds an outgoing viewer to the current mesh peer,
// including an admission check after the host's potentially blocking consent.
func (n *Node) connectAuthorizedSession(conn net.Conn, name string, cb ViewerCallbacks, timeout time.Duration, lookup func() []daemon.SessionPeer) (*SessionViewer, error) {
	return n.connectAuthorizedSessionControl(conn, name, cb, timeout, lookup, nil)
}
func (n *Node) connectAuthorizedSessionControl(conn net.Conn, name string, cb ViewerCallbacks, timeout time.Duration, lookup func() []daemon.SessionPeer, controlCB ControlCallbacks) (*SessionViewer, error) {
	return n.connectAuthorizedSessionVerified(conn, name, cb, timeout, lookup, controlCB, false)
}
func (n *Node) connectAuthorizedSessionVerified(conn net.Conn, name string, cb ViewerCallbacks, timeout time.Duration, lookup func() []daemon.SessionPeer, controlCB ControlCallbacks, userVerified bool) (*SessionViewer, error) {
	if lookup == nil || cb == nil {
		conn.Close()
		return nil, errors.New("viewer authorization unavailable")
	}
	source := conn.RemoteAddr()
	peerName, peerKey, ok := verifiedSessionDestination(lookup(), source)
	if !ok {
		conn.Close()
		return nil, errors.New("session destination is not an authorized peer")
	}
	access := &activeSessionAccess{current: func() bool {
		currentName, currentKey, current := verifiedSessionPeer(lookup(), peerName, source)
		return current && currentName == peerName && currentKey == peerKey
	}}
	guarded := &authorizedViewerCallbacks{ViewerCallbacks: cb, access: access}
	var control *session.ViewerControl
	if controlCB != nil {
		control = session.NewViewerControl(func(st session.ControlStatus) {
			if access.allowed() {
				b, _ := json.Marshal(st)
				controlCB.OnControl(string(b))
			}
		})
	}
	v, err := n.connectVerifiedSession(conn, name, guarded, timeout, func(rep session.HelloReply, from net.Addr) error {
		currentName, currentKey, current := verifiedSessionPeer(lookup(), rep.NodeName, from)
		if !current || currentName != peerName || currentKey != peerKey || !access.allowed() {
			return errors.New("session host identity changed or was denied")
		}
		return nil
	}, control, userVerified)
	if err != nil {
		return nil, err
	}
	// Queued frame callbacks may already be running. Attach the mux under the
	// guard's lock and close it if a callback observed denial before attachment.
	access.setMux(v.mux)
	v.access = access
	if !access.allowed() {
		v.Close()
		return nil, errors.New("session host authorization ended")
	}
	go access.watch()
	return v, nil
}

func verifiedSessionDestination(peers []daemon.SessionPeer, from net.Addr) (string, string, bool) {
	tcp, ok := from.(*net.TCPAddr)
	if !ok || tcp == nil {
		return "", "", false
	}
	source, ok := netip.AddrFromSlice(tcp.IP)
	if !ok {
		return "", "", false
	}
	source = source.Unmap()
	claim := ""
	for _, p := range peers {
		ip, err := netip.ParseAddr(p.IPv4)
		if err == nil && ip.Unmap() == source {
			claim = p.Name
			break
		}
	}
	return verifiedSessionPeer(peers, claim, from)
}

func (n *Node) connectSessionWithVerifier(conn net.Conn, name string, cb ViewerCallbacks, timeout time.Duration, verify func(session.HelloReply, net.Addr) error) (*SessionViewer, error) {
	return n.connectSessionWithControlVerifier(conn, name, cb, timeout, verify, nil)
}
func (n *Node) connectSessionWithControlVerifier(conn net.Conn, name string, cb ViewerCallbacks, timeout time.Duration, verify func(session.HelloReply, net.Addr) error, control *session.ViewerControl) (*SessionViewer, error) {
	return n.connectVerifiedSession(conn, name, cb, timeout, verify, control, false)
}
func (n *Node) connectVerifiedSession(conn net.Conn, name string, cb ViewerCallbacks, timeout time.Duration, verify func(session.HelloReply, net.Addr) error, control *session.ViewerControl, userVerified bool) (*SessionViewer, error) {
	sessMu.Lock()
	if n.sessionClosed || cb == nil || verify == nil {
		sessMu.Unlock()
		conn.Close()
		return nil, errors.New("node closed or viewer callbacks/authorization missing")
	}
	if n.viewers == nil {
		n.viewers = make(map[net.Conn]struct{})
	}
	n.viewers[conn] = struct{}{}
	sessMu.Unlock()
	failed := true
	defer func() {
		if failed {
			n.releaseViewer(conn)
			conn.Close()
		}
	}()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}
	m, err := session.DialVerified(conn, name, verify, control != nil, userVerified)
	if err != nil {
		return nil, err
	}
	// Stop removes ownership before closing connections. Check again after a
	// successful handshake so it cannot publish a late viewer after Stop/Close.
	sessMu.Lock()
	_, owned := n.viewers[conn]
	sessMu.Unlock()
	if !owned {
		m.Close()
		return nil, errors.New("viewer stopped")
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		m.Close()
		return nil, err
	}
	v := session.ConnectViewerWithOptions(m, session.ViewerOptions{
		Control: control,
		OnFrame: func(fr session.ScreenFrame) { cb.OnFrame(fr.Image) },
		OnChat:  func(cm session.ChatMessage) { b, _ := json.Marshal(cm); cb.OnChat(string(b)) },
	})
	failed = false
	go func() {
		<-m.Closed()
		if control != nil {
			control.End()
		}
		n.releaseViewer(conn)
		cb.OnClosed()
	}()
	return &SessionViewer{control: control, viewer: v, mux: m, node: n}, nil
}

func (n *Node) releaseViewer(conn net.Conn) { sessMu.Lock(); delete(n.viewers, conn); sessMu.Unlock() }
func (n *Node) stopViewers(permanent bool) {
	sessMu.Lock()
	if permanent {
		n.sessionClosed = true
	}
	connections := n.viewers
	attempts := n.sessionConnects
	n.sessionConnects = nil
	n.viewers = nil
	sessMu.Unlock()
	for attempt := range attempts {
		attempt.Cancel()
	}
	for conn := range connections {
		conn.Close()
	}
}

func (v *SessionViewer) RequestControl() error {
	if v.control == nil || v.access == nil || !v.access.allowed() {
		return errors.New("control unavailable")
	}
	return v.control.Request()
}
func (v *SessionViewer) CancelControlRequest() error {
	if v.control == nil {
		return errors.New("control unavailable")
	}
	return v.control.Cancel()
}
func (v *SessionViewer) ControlStatus() string {
	if v.control == nil {
		return `{"state":"unavailable"}`
	}
	b, _ := json.Marshal(v.control.Snapshot())
	return string(b)
}

// SendInputJSON sends one input event, JSON-encoded session.InputEvent.
func (v *SessionViewer) SendInputJSON(evJSON string) error {
	if v.access != nil && !v.access.allowed() {
		return errors.New("session authorization ended")
	}
	var ev session.InputEvent
	if err := json.Unmarshal([]byte(evJSON), &ev); err != nil {
		return err
	}
	return v.viewer.SendInput(ev)
}

// SendChat sends a viewer-side chat line.
func (v *SessionViewer) SendChat(text string) error {
	if v.access != nil && !v.access.allowed() {
		return errors.New("session authorization ended")
	}
	return v.viewer.SendChat(v.node.d.Status().NodeName, text)
}

// SendFile pushes one file to the host. Blocks until the ack; call
// from a worker thread.
func (v *SessionViewer) SendFile(path string) error {
	if v.access != nil && !v.access.allowed() {
		return errors.New("session authorization ended")
	}
	return session.SendFile(v.mux, path)
}

// Close ends the session.
func (v *SessionViewer) Close() { v.mux.Close() }


// activeSessionAccess rechecks only the current standalone mesh authorization.
// Once observed invalid it cannot revive, even if a later map restores the key.
// It closes the mux, never Host.Stop, because capture/input may own host workers.
type activeSessionAccess struct {
	mux     *session.Mux
	current func() bool
	tick    func() // runs with every look while the session is allowed
	revoked atomic.Bool
	muxMu   sync.Mutex
}

func (a *activeSessionAccess) allowed() bool {
	if a.revoked.Load() {
		return false
	}
	if a.current != nil && a.current() && !a.revoked.Load() {
		return true
	}
	a.end()
	return false
}

// end revokes the session: from here on nothing it sends counts.
func (a *activeSessionAccess) end() {
	a.revoked.Store(true)
	a.muxMu.Lock()
	mux := a.mux
	a.muxMu.Unlock()
	if mux != nil {
		mux.Close()
	}
}
func (a *activeSessionAccess) setMux(mux *session.Mux) {
	a.muxMu.Lock()
	a.mux = mux
	a.muxMu.Unlock()
	if a.revoked.Load() {
		mux.Close()
	}
}

// watch also checks while a platform capture is blocked or screen output is
// backpressured. This is a local-map check, not a control-plane lease or a
// guarantee of observing an offline administrative change.
func (a *activeSessionAccess) watch() {
	ticker := time.NewTicker(time.Second / 8)
	defer ticker.Stop()
	for {
		if !a.allowed() {
			return
		}
		if a.tick != nil {
			a.tick()
		}
		select {
		case <-a.mux.Closed():
			return
		case <-ticker.C:
		}
	}
}

type authorizedViewerCallbacks struct {
	ViewerCallbacks
	access *activeSessionAccess
}

func (c *authorizedViewerCallbacks) OnFrame(frame []byte) {
	if c.access.allowed() {
		c.ViewerCallbacks.OnFrame(frame)
	}
}
func (c *authorizedViewerCallbacks) OnChat(message string) {
	if c.access.allowed() {
		c.ViewerCallbacks.OnChat(message)
	}
}

type authorizedHostCallbacks struct {
	HostCallbacks
	access     *activeSessionAccess
	mayControl func() bool // asked for every event; nil in tests of access alone
}

func (c *authorizedHostCallbacks) Capture() ([]byte, error) {
	if !c.access.allowed() {
		return nil, errors.New("session authorization ended")
	}
	frame, err := c.HostCallbacks.Capture()
	// Do not publish a frame whose platform capture outlived authorization.
	if !c.access.allowed() {
		return nil, errors.New("session authorization ended")
	}
	return frame, err
}
func (c *authorizedHostCallbacks) Inject(event string) {
	if c.access.allowed() && (c.mayControl == nil || c.mayControl()) {
		c.HostCallbacks.Inject(event)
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

const levelView, levelControl = access.View, access.Control

// hostFPS is the most screen updates a second a phone sends. The app makes a
// new picture only when the screen changed, so a still screen sends nothing.
const hostFPS = 12

// pathCheckEvery is how long one answer about a peer's path is used.
const pathCheckEvery = 2 * time.Second

// screenRate limits the pictures sent to a viewer while it is reached through
// the relay, whose monthly allowance every device shares. A viewer whose path
// is not known counts as relayed.
func (n *Node) screenRate(viewer net.Addr) func() int {
	if n == nil || n.d == nil {
		return nil
	}
	// Not Status, which leaves out a viewer this device may not open itself.
	return screenRateFor(viewer, n.d.PeerStatuses, time.Now)
}

func screenRateFor(viewer net.Addr, peers func() []daemon.PeerStatus, now func() time.Time) func() int {
	ip := ""
	if tcp, ok := viewer.(*net.TCPAddr); ok && tcp != nil {
		ip = tcp.IP.String()
	}
	var checked time.Time
	rate := session.RelayedScreenBytesPerSecond
	return func() int {
		if t := now(); checked.IsZero() || t.Sub(checked) >= pathCheckEvery {
			checked, rate = t, session.RelayedScreenBytesPerSecond
			for _, p := range peers() {
				if p.IPv4 == ip && p.Endpoint != "" && !p.Relay {
					rate = 0
				}
			}
		}
		return rate
	}
}

// appCapturer adapts HostCallbacks to session.Capturer.
type appCapturer struct {
	cb    HostCallbacks
	first bool
}

func (a *appCapturer) Capture() ([]byte, bool, error) {
	img, err := a.cb.Capture()
	if err != nil || img == nil {
		return img, false, err
	}
	return img, true, nil
}

func (a *appCapturer) Geometry() (int, int) { return a.cb.ScreenWidth(), a.cb.ScreenHeight() }

// appInjector adapts HostCallbacks to session.Injector.
type appInjector struct{ cb HostCallbacks }

func (a *appInjector) Inject(ev session.InputEvent) error {
	b, _ := json.Marshal(ev)
	a.cb.Inject(string(b))
	return nil
}

// Select this node's assigned source explicitly. Android can otherwise choose
// an underlay source for sockets opened by the VPN app itself.
func dialMeshTCP(self, target string, timeout time.Duration) (net.Conn, error) {
	return dialMeshTCPContext(context.Background(), self, target, timeout)
}
func dialMeshTCPContext(ctx context.Context, self, target string, timeout time.Duration) (net.Conn, error) {
	ip := net.ParseIP(self)
	if ip == nil || ip.To4() == nil || ip.IsUnspecified() {
		return nil, errors.New("assigned mesh IPv4 required")
	}
	dialer := net.Dialer{Timeout: timeout, LocalAddr: &net.TCPAddr{IP: ip}}
	return dialer.DialContext(ctx, "tcp4", target)
}

// verifiedSessionPeer authenticates only a current mesh-map label, not a Multies
// person. The TCP source belongs to the encrypted mesh; a claimed hello label
// alone must never choose who the host sees in a consent prompt.
func verifiedSessionPeer(peers []daemon.SessionPeer, claim string, from net.Addr) (string, string, bool) {
	return daemon.MatchSessionPeer(peers, claim, from)
}

// errNotSharing ends a dial that the host's device refused: it is on the
// network and answered, but nothing there accepts sessions, so its owner is
// not sharing. A viewer that was watching says "Sam stopped sharing." and
// stops asking by itself. Its text is fixed: the app matches it.
var errNotSharing = errors.New("session: not sharing")

// sessionDialError tells a refused dial apart from one that timed out or
// found no route, which are tried again.
func sessionDialError(err error) error {
	if connectionRefused(err) {
		return errNotSharing
	}
	return err
}
