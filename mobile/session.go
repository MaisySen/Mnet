package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/bootclock"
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
	// ControlInputs says which kinds of input this phone takes right now,
	// comma separated from touch, nav and text ("" for none). It is asked
	// when a viewer is served and again at each control decision.
	ControlInputs() string
	// SetQuality asks for a JPEG quality, 35 to 90, for the pictures that
	// follow. It goes down while the link or the relay's allowance holds
	// pictures back, so that more of them get through.
	SetQuality(q int)
	// StartVideo starts the hardware H.264 encoder for the named codec at
	// bitrate bits a second and returns the video's size as "WxH", or ""
	// when it cannot, in which case the screen goes as JPEG pictures. It
	// first releases any encoder an earlier StartVideo started, whether or not
	// this one succeeds: the engine runs one encoder at a time and sends the
	// earlier connection's calls nowhere after it.
	StartVideo(codec string, bitrate int) string
	// NextVideo returns the next unit, or nil when none came in time. It
	// must return within about waitMs milliseconds: the engine waits for it
	// before StopVideo. A unit is [kind][flags][data...]: kind 1 is an
	// Annex-B H.264 access unit, kind 2 is a still JPEG; flags bit 0 marks
	// a keyframe. Anything else ends the screen.
	NextVideo(waitMs int) []byte
	// SetVideoBitrate changes the encoder's bitrate, in bits a second.
	SetVideoBitrate(bitrate int)
	// RequestKeyFrame asks for a keyframe as soon as the encoder can make one.
	RequestKeyFrame()
	// StopVideo releases the encoder. Nothing is called after it.
	StopVideo()
}

// ViewerCallbacks is implemented by the app viewing a session.
type ViewerCallbacks interface {
	// OnFrame delivers one screen update's JPEG bytes.
	OnFrame(jpeg []byte)
	// VideoCodecs lists the video codecs this device can decode, comma
	// separated and lowercase ("h264"), or "" for none. Read once per
	// connection.
	VideoCodecs() string
	// OnVideo delivers one H.264 access unit of a video screen, in order;
	// key marks a unit decoding can start at.
	OnVideo(data []byte, key bool)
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

	presence *session.ViewerPresence
	ticket   string      // "" when the host cannot take this viewer back
	closing  atomic.Bool // Close was called
}

type sessionHostRun struct {
	cb            HostCallbacks
	control       *session.HostControl
	controlInputs func() // asks the app which input it takes and tells the viewer
	controlAccess *activeSessionAccess
	controlCB     ControlCallbacks
	owner         *Node
	listener      net.Listener
	opening       map[net.Conn]*opening // not admitted yet
	asking        net.Conn              // the one a person is asked about
	stopAsked     net.Conn              // Stop was pressed while it was asked about
	active        *SessionHost
	stopped       bool
	done          chan struct{}
	helloTimeout  time.Duration
	peerLookup    func() []daemon.SessionPeer
	sharing       SharingCallbacks // nil: Always allow lets nobody in
	session       *hostedSession   // the admitted one, also while its viewer is away
	told          serial           // what the app is told, in order
	video         videoOwner       // the app's encoder, and the connection it is for
}

var (
	sessMu  sync.Mutex
	hosting *sessionHostRun
)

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
	return n.startSessionHostSharing(ln, n.d.Status().NodeName, cb, helloWait, n.d.SessionPeers, controlCB, sharing)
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
	run := &sessionHostRun{cb: cb, controlCB: controlCB, owner: n, listener: ln, done: make(chan struct{}), helloTimeout: helloTimeout, peerLookup: lookup, sharing: sharing}
	hosting = run
	sessMu.Unlock()
	if sharing != nil {
		run.watchSharing(sharing)
	}
	go run.serve(name, cb)
	return nil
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

var errControlUnavailable = errors.New("control unavailable")

// controlOff answers a wish to take control back while no viewer is connected:
// one that is away does not get control back when it returns.
func (n *Node) controlOff(err error) error {
	sessMu.Lock()
	defer sessMu.Unlock()
	r := hosting
	if err == errControlUnavailable && r != nil && r.owner == n && r.session != nil && r.session.live == nil {
		r.session.controlOn = false
		return nil
	}
	return err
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
		return nil, errControlUnavailable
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
	sessMu.Lock()
	r := hosting
	var hosted *hostedSession
	if r != nil && r.owner == n && r.control == c {
		hosted = r.session
	}
	sessMu.Unlock()
	if !allow {
		// Noted first: the viewer asks again as soon as it hears the no.
		if hosted != nil && hosted.asked.Swap(false) {
			n.controlRest.Declined(hosted.peer.PublicKey, bootclock.Running())
		}
		return c.Decide(sessionID, request, false)
	}
	if hosted == nil || hosted.may(peerWithKey(r.peerLookup(), hosted.peer.PublicKey)) < access.Control {
		_ = c.Decide(sessionID, request, false)
		return errors.New("This device is shared for viewing only.")
	}
	sessMu.Lock()
	inputs := r.controlInputs
	sessMu.Unlock()
	if inputs != nil {
		inputs()
	}
	if err := c.Decide(sessionID, request, true); err != nil {
		return err
	}
	hosted.asked.Store(false)
	n.controlRest.Cleared(hosted.peer.PublicKey)
	hosted.controls()
	return nil
}

// RefreshControlInputs asks the app again which input it takes
// (HostCallbacks.ControlInputs) and tells the connected viewer, for when that
// changes by itself: Mnet's Accessibility service connects or goes, or Android
// gives it its input method. Nothing happens while no viewer is connected; the
// next one is asked when it is served.
func (n *Node) RefreshControlInputs() {
	sessMu.Lock()
	r := hosting
	var inputs func()
	if r != nil && r.owner == n && !r.stopped {
		inputs = r.controlInputs
	}
	sessMu.Unlock()
	if inputs != nil {
		inputs()
	}
}
func (n *Node) PauseSessionControl(sessionID, request string) error {
	c, err := n.hostControlFor(sessionID, request)
	if err != nil {
		return n.controlOff(err)
	}
	return c.Pause(sessionID, request)
}
func (n *Node) RevokeSessionControl(sessionID, request string) error {
	c, err := n.hostControlFor(sessionID, request)
	if err != nil {
		return n.controlOff(err)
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
		return n.controlOff(err)
	}
	// Not a no: the owner turns the setting on, and the viewer asks again.
	sessMu.Lock()
	if r := hosting; r != nil && r.owner == n && r.control == c && r.session != nil {
		r.session.asked.Store(false)
	}
	sessMu.Unlock()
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
func (n *Node) connectSessionControlAttempt(peerIP string, cb ViewerCallbacks, controlCB ControlCallbacks, attempt *SessionConnect, hello session.Hello) (*SessionViewer, error) {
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
		if hello.Resume != "" {
			return nil, errSessionEnded
		}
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
	wait := 70 * time.Second
	if hello.Resume != "" {
		wait = resumeWait
	}
	return n.connectAuthorizedSessionHello(conn, self.Name, cb, wait, lookup, controlCB, hello)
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
	return n.connectAuthorizedSessionHello(conn, name, cb, timeout, lookup, controlCB, session.Hello{UserVerified: userVerified})
}
func (n *Node) connectAuthorizedSessionHello(conn net.Conn, name string, cb ViewerCallbacks, timeout time.Duration, lookup func() []daemon.SessionPeer, controlCB ControlCallbacks, hello session.Hello) (*SessionViewer, error) {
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
	}, control, hello)
	var refused *session.RefusedError
	if hello.Resume != "" && errors.As(err, &refused) {
		if refused.Reason == session.ReasonNotConfirmed {
			return nil, errHostNotConfirmed
		}
		return nil, errSessionEnded
	}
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
	return n.connectVerifiedSession(conn, name, cb, timeout, verify, control, session.Hello{})
}
func (n *Node) connectVerifiedSession(conn net.Conn, name string, cb ViewerCallbacks, timeout time.Duration, verify func(session.HelloReply, net.Addr) error, control *session.ViewerControl, hello session.Hello) (*SessionViewer, error) {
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
	hello.ControlV1, hello.ResumeV1 = control != nil, true
	hello.Codecs = viewerCodecs(cb.VideoCodecs())
	m, ticket, err := session.DialHello(conn, name, verify, hello)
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
	presence := session.NewViewerPresence()
	viewer := &SessionViewer{control: control, mux: m, node: n, presence: presence, ticket: ticket}
	viewer.viewer = session.ConnectViewerWithOptions(m, session.ViewerOptions{
		Control: control, Presence: presence,
		OnFrame: func(fr session.ScreenFrame) {
			if !viewer.closing.Load() {
				cb.OnFrame(fr.Image)
			}
		},
		OnVideo: func(fr session.ScreenFrame) {
			if !viewer.closing.Load() {
				cb.OnVideo(fr.Video, fr.Key)
			}
		},
		OnChat: func(cm session.ChatMessage) { b, _ := json.Marshal(cm); cb.OnChat(string(b)) },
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
	return viewer, nil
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
	if v.control == nil || v.access == nil || v.closing.Load() || !v.access.allowed() {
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

// ControlInputs lists, comma separated, the kinds of input the sharing phone
// said it takes: touch, nav, text. "" when it said none (an older phone) or
// when there is no control channel.
func (v *SessionViewer) ControlInputs() string {
	if v.control == nil {
		return ""
	}
	return strings.Join(v.control.Snapshot().Inputs, ",")
}

// SendInputJSON sends one input event, JSON-encoded session.InputEvent.
func (v *SessionViewer) SendInputJSON(evJSON string) error {
	if v.closing.Load() || v.access != nil && !v.access.allowed() {
		return errors.New("session authorization ended")
	}
	var ev session.InputEvent
	if err := json.Unmarshal([]byte(evJSON), &ev); err != nil {
		return err
	}
	return v.viewer.SendInput(ev)
}

// RequestKeyFrame asks the sharing phone for a fresh keyframe, for a decoder
// that lost the picture. It fails unless the screen is video, and never waits.
func (v *SessionViewer) RequestKeyFrame() error {
	if v.closing.Load() || v.access != nil && !v.access.allowed() {
		return errors.New("session authorization ended")
	}
	return v.viewer.RequestKeyFrame()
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

// activeSessionAccess rechecks only the current standalone mesh authorization.
// Once observed invalid it cannot revive, even if a later map restores the key.
// It closes the mux, never Host.Stop, because capture/input may own host workers.
type activeSessionAccess struct {
	mux     *session.Mux
	current func() bool
	tick    func() // runs with every look while the session is allowed
	denied  func() // runs before the connection is closed because it is not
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
	if a.denied != nil {
		a.denied()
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
func (c *authorizedViewerCallbacks) OnVideo(data []byte, key bool) {
	if c.access.allowed() {
		c.ViewerCallbacks.OnVideo(data, key)
	}
}
func (c *authorizedViewerCallbacks) OnChat(message string) {
	if c.access.allowed() {
		c.ViewerCallbacks.OnChat(message)
	}
}

const levelView, levelControl = access.View, access.Control

// hostFPS is the most screen updates a second a phone sends. The app makes a
// new picture only when the screen changed, so a still screen sends nothing.
const hostFPS = 20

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
	return session.RelayLimit(func() bool { return daemon.ReachedDirectly(peers(), viewer) }, now)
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

// SetQuality makes the app's pictures follow the link (session.TuneableCapturer).
func (a *appCapturer) SetQuality(q int) { a.cb.SetQuality(q) }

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
