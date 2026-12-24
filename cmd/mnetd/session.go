package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/session"
)

const sessionPort = 5909

// refusalQuiet is how long the same reason for a refusal is not told again to
// the person at the computer, however often a viewer tries. It is short, since
// they may have changed the layout meanwhile to one that is no better.
const refusalQuiet = time.Minute

// allowedViewer applies the -session-allow list. An empty list allows
// every verified mesh peer.
func allowedViewer(allow map[string]bool, name string) bool {
	if len(allow) == 0 {
		return true
	}
	for a := range allow {
		if strings.EqualFold(a, name) {
			return true
		}
	}
	return false
}

// sessionAudit is one line of the host's session log.
type sessionAudit struct {
	At       time.Time `json:"at"`
	Event    string    `json:"event"` // accept, refuse, end
	Viewer   string    `json:"viewer"`
	SourceIP string    `json:"source_ip"`
	Reason   string    `json:"reason,omitempty"`
	Duration string    `json:"duration,omitempty"`
}

type sessionLogger struct {
	mu   sync.Mutex
	path string
}

// auditPeerText bounds a peer-supplied label before it is stored. A refusal
// records the name an unverified socket claimed, which may be 16 KiB of hello
// metadata chosen to rewrite a terminal or imitate another audit line.
func auditPeerText(s string) string {
	var out []rune
	for _, r := range s {
		if len(out) == 64 {
			break
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			r = '?'
		}
		out = append(out, r)
	}
	return string(out)
}

func (l *sessionLogger) log(ev sessionAudit) {
	ev.At = time.Now().UTC()
	ev.Viewer = auditPeerText(ev.Viewer)
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("mnetd: session audit: %v", err)
		return
	}
	defer f.Close()
	f.Write(append(b, '\n'))
}

func listenHeadlessSession(listener net.Listener, name string, budget time.Duration, accept func(session.Hello, net.Addr) (bool, string)) (*session.Mux, error) {
	return listenSessionWithApproval(listener, name, budget, func(h session.Hello, from net.Addr, _ net.Conn) (bool, string) { return accept(h, from) })
}
func listenSessionWithApproval(listener net.Listener, name string, budget time.Duration, accept func(session.Hello, net.Addr, net.Conn) (bool, string)) (*session.Mux, error) {
	return listenSessionMode(listener, name, budget, accept, false)
}
func listenAttendedSessionWithApproval(listener net.Listener, name string, budget time.Duration, accept func(session.Hello, net.Addr, net.Conn) (bool, string)) (*session.Mux, error) {
	return listenSessionMode(listener, name, budget, accept, true)
}
func listenSessionMode(listener net.Listener, name string, budget time.Duration, accept func(session.Hello, net.Addr, net.Conn) (bool, string), attended bool) (*session.Mux, error) {
	conn, err := listener.Accept()
	if err != nil {
		return nil, err
	}
	return acceptSessionMode(conn, name, budget, accept, attended)
}

// acceptSessionMode runs the hello exchange on one accepted connection. The
// budget bounds untrusted hello and reply I/O on this connection alone; it is
// cleared once the session is admitted.
func acceptSessionMode(conn net.Conn, name string, budget time.Duration, accept func(session.Hello, net.Addr, net.Conn) (bool, string), attended bool) (*session.Mux, error) {
	if err := conn.SetDeadline(time.Now().Add(budget)); err != nil {
		conn.Close()
		return nil, err
	}
	handshake := session.Accept
	if attended {
		handshake = session.AcceptAttended
	}
	mux, err := handshake(conn, name, func(h session.Hello, from net.Addr) (bool, string) { return accept(h, from, conn) })
	if err != nil {
		return nil, err
	}
	if err = conn.SetDeadline(time.Time{}); err != nil {
		mux.Close()
		return nil, err
	}
	return mux, nil
}

// sessionReceiveQuota sizes the cumulative limit on <state>/received-files
// from MNET_RECEIVE_QUOTA_MIB (whole mebibytes, 1 to 1048576). Empty selects
// the default. A value that is not such a size is reported and also leaves the
// default in force: a typing mistake must not remove the limit.
func sessionReceiveQuota(value string) (*session.ReceiveQuota, error) {
	if value == "" {
		return &session.ReceiveQuota{}, nil
	}
	mib, err := strconv.ParseInt(value, 10, 64)
	if err != nil || mib < 1 || mib > 1<<20 || strconv.FormatInt(mib, 10) != value {
		return &session.ReceiveQuota{}, fmt.Errorf("MNET_RECEIVE_QUOTA_MIB must be a whole number of mebibytes from 1 to 1048576; keeping the default %d MiB", session.DefaultReceiveQuotaBytes>>20)
	}
	return &session.ReceiveQuota{Bytes: mib << 20}, nil
}

// runSessionHost waits for the mesh to come up, then hosts remote
// sessions on the node's mesh IP. autoAccept is required: a headless
// daemon cannot prompt, so hosting without it refuses every session
// with a reason the viewer can show. Every request is bound to its
// source mesh IP, filtered by the allow list, and recorded in
// <state>/sessions.jsonl.
func runSessionHost(owner *sessionHostOwner, d *daemon.Daemon, stateDir string, autoAccept bool, allow map[string]bool, recordDir string) {
	runSessionHostWithUI(owner, d, stateDir, autoAccept, allow, recordDir, nil)
}

func runSessionHostWithUI(owner *sessionHostOwner, d *daemon.Daemon, stateDir string, autoAccept bool, allow map[string]bool, recordDir string, ui attendedUI) {
	host := &sessionHost{
		owner: owner, peers: func() []daemon.SessionPeer { return daemon.SessionViewers(d.SessionPeers(), ui != nil) }, trusted: d.Trusted, stateDir: stateDir, autoAccept: autoAccept, allow: allow, recordDir: recordDir, ui: ui,
		audit: &sessionLogger{path: filepath.Join(stateDir, "sessions.jsonl")}, helloBudget: 15 * time.Second,
		injector: newInjector, safety: newAttendedSafety, paths: d.PeerStatuses,
	}
	defer owner.Close()
	var stopVideo func()
	host.capturer, stopVideo = hostCapturer(owner.ctx, recordDir != "")
	defer stopVideo()
	// One quota for every session of this host: they share one directory.
	var quotaErr error
	if host.quota, quotaErr = sessionReceiveQuota(os.Getenv("MNET_RECEIVE_QUOTA_MIB")); quotaErr != nil {
		log.Printf("mnetd: session host: %v", quotaErr)
	}
	var ip string
	for {
		st := d.Status()
		if st.Status == "up" && st.IPv4 != "" {
			ip = st.IPv4
			break
		}
		select {
		case <-owner.ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
	addr := net.JoinHostPort(ip, fmt.Sprint(sessionPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Printf("mnetd: session host: listen %s: %v", addr, err)
		return
	}
	if !owner.attachListener(ln) {
		return
	}
	defer ln.Close()
	log.Printf("mnetd: session host listening on %s", addr)
	host.nodeName = d.Status().NodeName
	host.serve(ln)
}

// sessionHost is one running session listener: the admission policy it was
// started with and the sessions it currently owns.
type sessionHost struct {
	owner    *sessionHostOwner
	nodeName string
	peers    func() []daemon.SessionPeer
	// trusted is daemon.Trusted. Without it no workspace session goes on.
	trusted     func(doubt *daemon.Doubt, attended bool, admitted time.Duration) bool
	stateDir    string
	autoAccept  bool
	allow       map[string]bool
	recordDir   string
	ui          attendedUI
	audit       *sessionLogger
	helloBudget time.Duration
	// capturer opens a session's capture. What it runs for the session ends
	// with the context, whatever the session still waits for.
	capturer func(context.Context, string) (session.Capturer, error)
	injector func() (session.Injector, error)
	safety   func() (attendedSafety, error)
	quota    *session.ReceiveQuota // shared by every session's file reception
	// paths is daemon.PeerStatuses, for whether a viewer is reached directly.
	paths func() []daemon.PeerStatus

	attendedBusy atomic.Bool
	handlers     sync.WaitGroup // connections between accept and admission
	attended     sync.WaitGroup // attended sessions, through local cleanup
	headless     sync.WaitGroup // headless sessions, through their cleanup

	mu           sync.Mutex
	pending      map[string]int // connections still in hello, by source address
	pendingTotal int
	sessions     int // admitted headless sessions
	// refused has when the person was told of each reason to ask nothing, and
	// closeRefusal ends the window with the newest one.
	refused      map[string]time.Time
	closeRefusal context.CancelFunc
}

// Admission limits of one session host. A connection that has not finished
// its hello costs a goroutine and a socket, so few may wait at once and one
// source address may hold only a small share of them. An admitted headless
// session captures and encodes the screen for its viewer, so their number is
// bounded too. The attended host already serves one session at a time.
const (
	maxPendingHello          = 32
	maxPendingHelloPerSource = 2
	maxHostSessions          = 4
)

// headlessStopLimit is how long a host that stops waits for its headless
// sessions to clean up. Their input is let go first of all; a capture that
// does not end must not keep the process.
const headlessStopLimit = 5 * time.Second

func sessionSource(addr net.Addr) string {
	if tcp, ok := addr.(*net.TCPAddr); ok && tcp != nil {
		return tcp.IP.String()
	}
	if addr == nil {
		return ""
	}
	return addr.String()
}

func (s *sessionHost) reservePending(source string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingTotal >= maxPendingHello || s.pending[source] >= maxPendingHelloPerSource {
		return false
	}
	if s.pending == nil {
		s.pending = map[string]int{}
	}
	s.pending[source]++
	s.pendingTotal++
	return true
}

func (s *sessionHost) releasePending(source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingTotal--
	if s.pending[source]--; s.pending[source] <= 0 {
		delete(s.pending, source)
	}
}

func (s *sessionHost) reserveSession() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions >= maxHostSessions {
		return false
	}
	s.sessions++
	return true
}

func (s *sessionHost) releaseSession() {
	s.mu.Lock()
	s.sessions--
	s.mu.Unlock()
}

// serve accepts connections until the owner closes, then ends everything the
// host owns and joins pending hellos and local cleanup: the process may exit
// when this returns, and what a viewer holds then stays down. Each connection
// reads its hello on its own goroutine under its own deadline, so a socket
// that connects and says nothing delays no one else.
func (s *sessionHost) serve(ln net.Listener) {
	defer func() {
		s.owner.Close()
		s.handlers.Wait()
		s.attended.Wait()
		cleaned := make(chan struct{})
		go func() { s.headless.Wait(); close(cleaned) }()
		select {
		case <-cleaned:
		case <-time.After(headlessStopLimit):
			log.Printf("mnetd: session host: a session did not clean up in %v", headlessStopLimit)
		}
	}()
	listener := ownedSessionListener{ln, s.owner}
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			// Not a closed listener (descriptor exhaustion, say): never spin.
			log.Printf("mnetd: session host: %v", err)
			select {
			case <-s.owner.ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		source := sessionSource(conn.RemoteAddr())
		if !s.reservePending(source) {
			// Over the pre-hello allowance: no reply is owed to a socket that
			// has not identified itself, and none is attempted.
			conn.Close()
			continue
		}
		s.handlers.Add(1)
		go func() {
			defer s.handlers.Done()
			var once sync.Once
			release := func() { once.Do(func() { s.releasePending(source) }) }
			defer release()
			s.admit(func(accept func(session.Hello, net.Addr, net.Conn) (bool, string)) (*session.Mux, error) {
				m, err := acceptSessionMode(conn, s.nodeName, s.helloBudget, accept, s.ui != nil)
				release()
				return m, err
			})
		}()
	}
}

// mayControl reports whether the peer with this key may tap and type here.
func mayControl(peers []daemon.SessionPeer, key string) bool {
	for _, p := range peers {
		if p.PublicKey == key {
			return p.Theirs() >= access.Control
		}
	}
	return false
}

// stillAllowed is asked all the time while a session runs. The viewer must be
// the one admitted and may view, and control when it was offered. In a
// workspace network the server must also have answered lately, as on a phone:
// this session was allowed by a person, so for ten minutes it need not.
func (s *sessionHost) stillAllowed(viewer, key string, source net.Addr, control bool) func() bool {
	admitted, doubt := bootclock.Running(), &daemon.Doubt{}
	return func() bool {
		peers := s.peers()
		name, current, ok := daemon.MatchSessionPeer(peers, viewer, source)
		if !ok || name != viewer || current != key || !allowedViewer(s.allow, viewer) || control && !mayControl(peers, key) {
			return false
		}
		workspace := slices.ContainsFunc(peers, func(p daemon.SessionPeer) bool { return p.PublicKey == key && p.Workspace })
		return !workspace || s.trusted != nil && s.trusted(doubt, true, admitted)
	}
}

// screenRate holds what a session sends of the screen to the relay's allowance
// while its viewer is reached through the relay, or by a path not known.
func (s *sessionHost) screenRate(viewer net.Addr) func() int {
	return session.RelayLimit(func() bool { return s.paths != nil && daemon.ReachedDirectly(s.paths(), viewer) }, time.Now)
}

// tellRefusal says on the console, and in a window, why nobody was asked, and
// reports whether it did: a viewer can try again without end, so the same
// reason is told once in refusalQuiet. Another one is told at once, in place of
// the older window. The window keeps no connection waiting.
func (s *sessionHost) tellRefusal(viewer string, why error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.refused, func(_ string, at time.Time) bool { return time.Since(at) >= refusalQuiet })
	if _, told := s.refused[why.Error()]; told {
		return false
	}
	if s.refused == nil {
		s.refused = map[string]time.Time{}
	}
	s.refused[why.Error()] = time.Now()
	log.Printf("mnetd: attended host: refused %s without a question: %v", attendedPeerLabel(viewer), why)
	if s.closeRefusal != nil {
		s.closeRefusal()
	}
	ctx, cancel := context.WithCancel(s.owner.ctx)
	s.closeRefusal = cancel
	s.attended.Add(1)
	go func() {
		defer s.attended.Done()
		defer cancel()
		tellAttendedRefusal(ctx, s.ui, viewer, why)
	}()
	return true
}

// forgetRefusals ends the window with a refusal and makes the next one news
// again, since nothing stands against a question this time.
func (s *sessionHost) forgetRefusals() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refused = nil
	if s.closeRefusal != nil {
		s.closeRefusal()
		s.closeRefusal = nil
	}
}

// admit runs one connection from hello to a served session. handshake performs
// the hello exchange and calls the admission decision it is given.
func (s *sessionHost) admit(handshake func(func(session.Hello, net.Addr, net.Conn) (bool, string)) (*session.Mux, error)) {
	owner, ui, allow, audit := s.owner, s.ui, s.allow, s.audit
	start := time.Now()
	var viewer, viewerIP, refuseWhy string
	toldBefore := false // the console and the person have this refusal already
	admittedAttended := false
	negotiateControl, grantsControl := false, false
	var admittedKey string
	var admittedSource net.Addr
	var admittedConn net.Conn
	// A headless session holds one of the host's places from admission until
	// its resources are released; every earlier exit returns it here.
	sessionHeld := false
	// An attended one holds the desktop and its stop shortcut, from before the
	// question, so that nobody is asked where nobody could stop it.
	var safety attendedSafety
	// A refusal gives both back before the viewer hears of it, since the next
	// one may come at once. After that they can be the next one's, so a second
	// call does nothing.
	giveBackDesktop := func() {
		if safety != nil {
			if err := safety.Close(); err != nil {
				log.Printf("mnetd: attended safety cleanup failed: %v", err)
				owner.Close()
			}
			safety = nil
		}
		if admittedAttended {
			admittedAttended = false
			s.attendedBusy.Store(false)
		}
	}
	defer func() {
		if sessionHeld {
			s.releaseSession()
		}
	}()
	m, err := handshake(func(h session.Hello, from net.Addr, conn net.Conn) (bool, string) {
		viewer = h.NodeName
		refuseWhy = ""
		if from != nil {
			viewerIP, _, _ = net.SplitHostPort(from.String())
		}
		if !s.autoAccept && ui == nil {
			refuseWhy = "host runs headless; restart mnetd with -session-auto-accept"
			return false, refuseWhy
		}
		canonical, key, ok := daemon.MatchSessionPeer(s.peers(), h.NodeName, from)
		if !ok {
			refuseWhy = "current peer identity unavailable or ambiguous"
			return false, "identity check failed"
		}
		viewer, admittedKey, admittedSource, admittedConn = canonical, key, from, conn
		if !allowedViewer(allow, h.NodeName) {
			refuseWhy = "not on the allow list"
			return false, "node is not on this host's allow list"
		}
		if ui != nil {
			if !s.attendedBusy.CompareAndSwap(false, true) {
				refuseWhy = "attended desktop already has a session"
				return false, refuseWhy
			}
			admittedAttended = true
			held, err := s.safety()
			if err != nil {
				refuseWhy = "no local stop: " + err.Error()
				toldBefore = !s.tellRefusal(viewer, err)
				giveBackDesktop()
				return false, "this computer cannot offer its local stop now; the reason is shown or logged there"
			}
			safety = held
			s.forgetRefusals()
			// Only an authenticated, allow-listed peer gets time for a local answer.
			currentPeer := func() bool {
				name, key, ok := daemon.MatchSessionPeer(s.peers(), viewer, admittedSource)
				return ok && name == viewer && key == admittedKey && allowedViewer(allow, viewer)
			}
			if !approveAttendedConnection(owner.ctx, ui, viewer, conn, attendedSafetyAuthorized(safety, currentPeer)) {
				refuseWhy = "local viewing approval unavailable, declined or retired"
				giveBackDesktop()
				return false, refuseWhy
			}
			negotiateControl = h.ControlV1 && mayControl(s.peers(), key)
		} else {
			if !s.reserveSession() {
				refuseWhy = "host already has its maximum number of sessions"
				return false, refuseWhy
			}
			sessionHeld = true
			grantsControl = h.ControlV1 && mayControl(s.peers(), key)
		}
		return true, ""
	})
	if err != nil {
		giveBackDesktop()
		select {
		case <-owner.ctx.Done():
			return
		default:
		}
		if !toldBefore {
			log.Printf("mnetd: session host: %v", err)
		}
		if viewer != "" && refuseWhy != "" {
			audit.log(sessionAudit{Event: "refuse", Viewer: viewer, SourceIP: viewerIP, Reason: refuseWhy})
		}
		return
	}
	still := s.stillAllowed(viewer, admittedKey, admittedSource, negotiateControl)
	authorized := func() bool {
		if still() {
			return true
		}
		session.CutOff(admittedConn) // the viewer hears of it at once
		return false
	}
	if !authorized() {
		giveBackDesktop()
		m.Close()
		return
	}
	// Starting video can take many seconds, all of them inside
	// ServeHostWithOptions: this is what ends it when the viewer leaves, its
	// access ends or the owner stops the session meanwhile.
	sessionCtx, endSession := context.WithCancel(owner.ctx)
	go func() {
		<-m.Closed()
		endSession()
	}()
	cap, capErr := s.capturer(sessionCtx, s.stateDir)
	if capErr != nil {
		log.Printf("mnetd: session host: capture unavailable: %v", capErr)
		giveBackDesktop()
		m.Close()
		return
	}
	if ui != nil {
		authorized = attendedSafetyAuthorized(safety, authorized)
		_, sessionDone := serveAttendedSession(owner.ctx, m, viewer, negotiateControl, namesStop{ui, safety.Shortcut()}, cap, newAttendedInjector, authorized, s.screenRate(admittedSource))
		attendedDone := bindAttendedSafety(owner.ctx, m, safety, sessionDone, func(err error) { log.Printf("mnetd: attended safety cleanup failed: %v", err); owner.Close() })
		s.attended.Add(1)
		go func(done <-chan struct{}, viewer, source string, start time.Time) {
			defer s.attended.Done()
			<-done
			s.attendedBusy.Store(false)
			audit.log(sessionAudit{Event: "attended-end", Viewer: viewer, SourceIP: source, Duration: time.Since(start).Round(time.Second).String()})
		}(attendedDone, viewer, viewerIP, start)
		log.Printf("mnetd: attended host: %s views this desktop; %s stops that", attendedPeerLabel(viewer), safety.Shortcut())
		audit.log(sessionAudit{Event: "attended-view", Viewer: viewer, SourceIP: viewerIP})
		return
	}
	inj, injErr := s.injector()
	if injErr != nil {
		log.Printf("mnetd: session host: input injection unavailable: %v", injErr)
	}
	useCaptureScale(cap, inj)
	useVideoSize(cap, inj)
	if live, ok := inj.(liveInjector); ok && grantsControl {
		inj = grantControl(m, live, shownSize(cap), func() bool { return mayControl(s.peers(), admittedKey) })
	}
	// What the viewer holds is let go as soon as the session is over, before
	// its video and its capture end, which can take a while.
	inputOver := make(chan struct{})
	go func() {
		defer close(inputOver)
		<-m.Closed()
		if c, ok := inj.(io.Closer); ok {
			if err := c.Close(); err != nil {
				log.Printf("mnetd: session host: input cleanup: %v", err)
			}
		}
	}()
	var rec *session.Recorder
	recPath := ""
	if s.recordDir != "" {
		os.MkdirAll(s.recordDir, 0o700)
		recPath = filepath.Join(s.recordDir, fmt.Sprintf("%s-%s.mjpeg", viewer, start.UTC().Format("20060102-150405")))
		if r, err := session.NewRecorder(recPath); err == nil {
			rec = r
		} else {
			log.Printf("mnetd: session recording unavailable: %v", err)
			recPath = ""
		}
	}
	h := session.ServeHostWithOptions(m, cap, inj, 8, session.HostOptions{
		FileDir: filepath.Join(s.stateDir, "received-files"), FileQuota: s.quota, Recorder: rec, Authorized: authorized,
		ScreenBytesPerSecond: s.screenRate(admittedSource),
	})
	log.Printf("mnetd: session started for %s (%s)", viewer, viewerIP)
	audit.log(sessionAudit{Event: "accept", Viewer: viewer, SourceIP: viewerIP, Reason: recPath})
	sessionHeld = false // the session's own goroutine returns the place
	s.headless.Add(1)
	go func(viewer, viewerIP string, start time.Time, rec *session.Recorder, recPath string) {
		defer s.headless.Done()
		defer s.releaseSession()
		<-inputOver
		h.Stop()
		if rec != nil {
			if err := rec.Close(); err != nil {
				log.Printf("mnetd: session recording incomplete: %v", err)
			}
			log.Printf("mnetd: session recording %s: %s", recPath, rec)
		}
		dur := time.Since(start).Round(time.Second)
		log.Printf("mnetd: session with %s ended after %s", viewer, dur)
		audit.log(sessionAudit{Event: "end", Viewer: viewer, SourceIP: viewerIP, Duration: dur.String(), Reason: recPath})
	}(viewer, viewerIP, start, rec, recPath)
}

// useCaptureScale tells an injector that maps frame coordinates to desktop
// pixels itself how far its capturer downscales the frames those coordinates
// refer to. Backends that share one source of truth implement neither side.
func useCaptureScale(cap session.Capturer, inj session.Injector) {
	source, ok := cap.(interface{ FrameScale() int })
	if !ok {
		return
	}
	if target, ok := inj.(interface{ SetFrameScale(int) }); ok {
		target.SetFrameScale(source.FrameScale())
	}
}

// useVideoSize lets an injector follow the size of its own session's video.
// While video runs, that and not the pictures' size is what the viewer's
// positions refer to.
func useVideoSize(cap session.Capturer, inj session.Injector) {
	source, ok := cap.(interface{ VideoSize() (int, int) })
	if !ok {
		return
	}
	if target, ok := inj.(interface{ SetVideoSize(func() (int, int)) }); ok {
		target.SetVideoSize(source.VideoSize)
	}
}
