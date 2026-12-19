// Package deskhost hosts this computer's screen from a program in the
// signed-in user's session, which can see the desktop and use its mouse and
// keyboard as the system service cannot.
//
// It listens on the mesh address and serves one viewer at a time: one the
// daemon's session evidence names uniquely by name, address and key, and
// that a workspace lets view. The person at the computer allows viewing,
// and separately control, through an Approver; control means the whole
// mouse and keyboard. Authorization is checked again every 125 ms, and a
// session whose viewer lost its access ends. Input stops, and whatever the
// viewer holds down is let go, as soon as control or the session ends.
package deskhost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/session"
)

// Options says what Serve hosts with. Serve owns the devices: it closes the
// Capturer, the Injector and the Video source, those that are io.Closers,
// before it returns, also when it refuses the options. Each session uses
// them through its own view, so that ending one session leaves them ready
// for the next.
type Options struct {
	// MeshIP is this computer's mesh IPv4 address. Serve listens on port
	// netmap.SessionPort there.
	MeshIP string
	// NodeName is this computer's name in the mesh map. The host's answer
	// carries it, and a viewer checks it against its own map.
	NodeName string
	// Peers returns the daemon's session evidence (daemon.SessionPeers, as
	// GET /localapi/session-peers gives it). It is called for each viewer and
	// every 125 ms while one is asked about or served, so it must return
	// quickly; a session's end waits for a call in progress. An error refuses
	// the viewer or ends its session.
	Peers func() ([]daemon.SessionPeer, error)
	// Capturer takes the pictures and says the screen's size.
	Capturer session.Capturer
	// Injector applies the viewer's mouse and keyboard once control is
	// allowed; nil hosts the screen for viewing only. When it has a
	// ReleaseAll() error method, the host calls it to let go of what is held,
	// and otherwise sends an up for each down it passed on.
	Injector session.Injector
	// Video encodes the screen for a viewer that decodes h264; nil sends
	// pictures to every viewer. One that fails to start does too.
	Video session.VideoSource
	// Approver asks the person at this computer and tells them the state.
	Approver Approver
	// Log, when set, hears a line for each viewer, decision and session.
	Log io.Writer
	// PauseErrors are the capture errors, matched with errors.Is, that mean
	// the secure desktop is in front, such as winscreen.ErrSecureDesktop. The
	// session then pauses instead of ending. Any other capture error ends the
	// session and Serve, which returns it: a capturer that failed, or whose
	// screen changed size, is not used again, and the caller may serve again
	// with new devices.
	PauseErrors []error
}

const (
	// viewWait and controlWait bound the two local questions.
	viewWait    = 45 * time.Second
	controlWait = 30 * time.Second
	// checkEvery is how often a viewer's access is checked again.
	checkEvery = 125 * time.Millisecond
	// staleAfter: a session whose last good check is older than this is
	// refused as if the check had failed. Peers that hang do not keep a
	// session alive.
	staleAfter = 2 * time.Second
	// helloWait bounds a connection that has not identified itself, and
	// replyWait the answer once a person has decided.
	helloWait = 15 * time.Second
	replyWait = 10 * time.Second
	// hostFPS is the most pictures a second when the screen goes as JPEG.
	hostFPS = 15
	// probeEvery is how often the screen is looked at while video goes, for
	// the secure desktop, which only a capture tells of; probePaused while
	// it is in front.
	probeEvery  = time.Second
	probePaused = 250 * time.Millisecond
	// keyAgain is how often a keyframe is asked for again while video waits
	// for one after the secure desktop.
	keyAgain = time.Second
	// maxOpening bounds the connections that have not been answered yet,
	// and maxOpeningPerSource those of one address.
	maxOpening          = 16
	maxOpeningPerSource = 4
	// maxHeld bounds the keys and buttons remembered as held.
	maxHeld = 32
)

// Reasons a viewer is refused. They reach the viewer's screen.
const (
	reasonIdentity   = "identity check failed"
	reasonNotAllowed = "not allowed"
	reasonBusy       = "another viewer is connected to this computer; try again later"
	reasonDeclined   = "viewing was not allowed at this computer"
	reasonStopped    = "host stopped"
)

var (
	errSessionOver = errors.New("deskhost: session over")
	errNotOwner    = errors.New("deskhost: the encoder belongs to a newer session")
)

// listen is net.Listen, replaced in tests.
var listen = net.Listen

// Serve hosts the screen until ctx ends, then closes the listener and the
// session there is, and returns nil. It returns early with an error for
// options it cannot use, a listener that fails, or a capture that fails.
func Serve(ctx context.Context, opts Options) error {
	s := newServer(opts)
	ip, err := opts.check()
	if err != nil {
		s.closeDevices()
		return err
	}
	addr := net.JoinHostPort(ip, strconv.Itoa(netmap.SessionPort))
	ln, err := listen("tcp4", addr)
	if err != nil {
		s.closeDevices()
		return fmt.Errorf("deskhost: listen on %s: %w", addr, err)
	}
	return s.serve(ctx, ln)
}

func (o Options) check() (string, error) {
	ip := net.ParseIP(o.MeshIP).To4()
	switch {
	case ip == nil || ip.IsUnspecified():
		return "", fmt.Errorf("deskhost: %q is not a mesh IPv4 address", o.MeshIP)
	case strings.TrimSpace(o.NodeName) == "":
		return "", errors.New("deskhost: this computer's node name is missing")
	case o.Peers == nil:
		return "", errors.New("deskhost: no session evidence to check viewers against")
	case o.Capturer == nil:
		return "", errors.New("deskhost: no capturer")
	case o.Approver == nil:
		return "", errors.New("deskhost: nobody to ask")
	}
	return ip.String(), nil
}

type server struct {
	opts  Options
	log   *log.Logger
	epoch time.Time // for the age of checks, on the monotonic clock
	// timer is time.NewTimer's channel and Stop, replaced in tests.
	timer func(time.Duration) (<-chan time.Time, func() bool)
	// asking holds a token while a question is open, until the Approver's
	// call returns, which may be after the host stopped waiting for it.
	asking chan struct{}
	video  videoOwner

	mu           sync.Mutex
	opening      map[string]int // connections not yet answered, by source
	openingTotal int
	failed       error // the capture failure that ends Serve
	cancel       context.CancelFunc

	// The slot is the one viewer being asked about or served. Taking it,
	// telling and giving it back go under tellMu, so the Approver hears of
	// one viewer at a time, in order, and nothing of a viewer that is over.
	tellMu   sync.Mutex
	slot     uint64 // 0 while free
	slots    uint64
	told     string
	toldSlot bool // something was told for the slot

	closeOnce sync.Once
	wg        sync.WaitGroup // connections and sessions
}

func newServer(opts Options) *server {
	w := opts.Log
	if w == nil {
		w = io.Discard
	}
	return &server{
		opts: opts, log: log.New(w, "", log.LstdFlags), epoch: time.Now(),
		timer: func(d time.Duration) (<-chan time.Time, func() bool) {
			t := time.NewTimer(d)
			return t.C, t.Stop
		},
		asking: make(chan struct{}, 1), opening: map[string]int{},
	}
}

func (s *server) logf(format string, args ...any) { s.log.Printf("deskhost: "+format, args...) }

// since is the server's age, for comparing times without the wall clock.
func (s *server) since() int64 { return int64(time.Since(s.epoch)) }

func (s *server) serve(parent context.Context, ln net.Listener) error {
	defer s.closeDevices()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	s.logf("listening on %s", ln.Addr())
	var acceptErr error
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			if errors.Is(err, net.ErrClosed) {
				acceptErr = err
				break
			}
			// Not a closed listener (no descriptors left, say): never spin.
			s.logf("accept: %v", err)
			select {
			case <-ctx.Done():
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		source := sourceOf(conn.RemoteAddr())
		if !s.reserve(source) {
			// Over the allowance for connections that have not identified
			// themselves: no answer is owed.
			conn.Close()
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(ctx, conn, source)
		}()
	}
	cancel()
	ln.Close()
	s.wg.Wait()
	s.mu.Lock()
	failed := s.failed
	s.mu.Unlock()
	switch {
	case failed != nil:
		return fmt.Errorf("deskhost: the screen could not be captured: %w", failed)
	case acceptErr != nil && parent.Err() == nil:
		return fmt.Errorf("deskhost: %w", acceptErr)
	}
	s.logf("stopped")
	return nil
}

// fail ends Serve for a capture that failed.
func (s *server) fail(err error) {
	s.mu.Lock()
	if s.failed == nil {
		s.failed = err
	}
	cancel := s.cancel
	s.mu.Unlock()
	s.logf("the screen could not be captured (%v): stopping", err)
	if cancel != nil {
		cancel()
	}
}

// closeDevices closes, once, each device that is an io.Closer.
func (s *server) closeDevices() {
	s.closeOnce.Do(func() {
		var closed []any
		for _, d := range []any{s.opts.Injector, s.opts.Capturer, s.opts.Video} {
			c, ok := d.(io.Closer)
			if !ok {
				continue
			}
			same := false
			for _, o := range closed {
				same = same || sameResource(o, d)
			}
			if same {
				continue
			}
			closed = append(closed, d)
			if err := c.Close(); err != nil {
				s.logf("closing %T: %v", d, err)
			}
		}
	})
}

// sameResource reports whether a and b are one comparable object, as one
// backend may capture and inject.
func sameResource(a, b any) bool {
	t := reflect.TypeOf(a)
	return t != nil && t == reflect.TypeOf(b) && t.Comparable() && a == b
}

func (s *server) reserve(source string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.openingTotal >= maxOpening || s.opening[source] >= maxOpeningPerSource {
		return false
	}
	s.opening[source]++
	s.openingTotal++
	return true
}

func (s *server) unreserve(source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.openingTotal--
	if s.opening[source]--; s.opening[source] <= 0 {
		delete(s.opening, source)
	}
}

// claim takes the slot, or returns 0 when another viewer has it.
func (s *server) claim() uint64 {
	s.tellMu.Lock()
	defer s.tellMu.Unlock()
	if s.slot != 0 {
		return 0
	}
	s.slots++
	s.slot, s.toldSlot = s.slots, false
	return s.slot
}

// tell tells the Approver state for the viewer in slot id, if it still has
// the slot and the state is new.
func (s *server) tell(id uint64, state string) {
	s.tellMu.Lock()
	defer s.tellMu.Unlock()
	if id == 0 || s.slot != id || s.told == state {
		return
	}
	s.told, s.toldSlot = state, true
	s.opts.Approver.Tell(state)
}

// free gives the slot back, telling that the viewer's time is over when
// anything was told of it.
func (s *server) free(id uint64) {
	s.tellMu.Lock()
	defer s.tellMu.Unlock()
	if s.slot != id {
		return
	}
	s.slot = 0
	if s.toldSlot && s.told != StateEnded {
		s.told = StateEnded
		s.opts.Approver.Tell(StateEnded)
	}
}

// ask makes one Approver call, for which the caller took s.asking; the call
// gives it back when it returns. It waits for the answer until timeout,
// until gone closes, or until current says the question is moot, and is
// then no, whatever the call answers later.
func (s *server) ask(call func() bool, timeout time.Duration, gone <-chan struct{}, current func() bool) bool {
	answer := make(chan bool, 1)
	go func() {
		defer func() { <-s.asking }()
		answer <- call()
	}()
	expired, stop := s.timer(timeout)
	defer stop()
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		select {
		case yes := <-answer:
			return yes && current()
		case <-expired:
			return false
		case <-gone:
			return false
		case <-tick.C:
			if !current() {
				return false
			}
		}
	}
}

// waitQuestion takes s.asking once the question still on the screen, if
// any, has returned. It gives up when done closes or current says no.
func (s *server) waitQuestion(done <-chan struct{}, current func() bool) bool {
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		select {
		case s.asking <- struct{}{}:
			if current() {
				return true
			}
			<-s.asking
			return false
		case <-done:
			return false
		case <-tick.C:
			if !current() {
				return false
			}
		}
	}
}

// admission is a viewer allowed to view, from the answer to its session.
type admission struct {
	id          uint64 // its slot
	peer        daemon.SessionPeer
	name, key   string
	source      net.Addr
	label       string
	hello       session.Hello
	sourceLabel string
}

// handle runs one connection from its hello to the end of its session.
func (s *server) handle(ctx context.Context, conn net.Conn, source string) {
	opening := true
	defer func() {
		if opening {
			s.unreserve(source)
		}
	}()
	// The host stopping closes the connection, whatever it waits for.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if conn.SetDeadline(time.Now().Add(helloWait)) != nil {
		conn.Close()
		return
	}
	var a *admission
	m, err := session.AcceptAttended(conn, s.opts.NodeName, func(h session.Hello, from net.Addr) (bool, string) {
		var reason string
		a, reason = s.admit(ctx, conn, h, from)
		return a != nil, reason
	})
	opening = false
	s.unreserve(source)
	if err == nil && conn.SetDeadline(time.Time{}) != nil {
		m.Close()
		err = errSessionOver
	}
	if err != nil {
		if a != nil {
			// Allowed, but the answer did not reach the viewer.
			s.logf("%s left before its session began: %v", a.label, err)
			s.free(a.id)
		}
		return
	}
	s.run(ctx, a, m, conn)
}

// admit decides about one viewer's hello. The slot it takes stays taken
// when it admits, for the session to give back.
func (s *server) admit(ctx context.Context, conn net.Conn, h session.Hello, from net.Addr) (*admission, string) {
	peers, err := s.opts.Peers()
	if err != nil {
		s.logf("refused %q from %s: no session evidence: %v", clean(h.NodeName), sourceOf(from), err)
		return nil, reasonIdentity
	}
	name, key, ok := daemon.MatchSessionPeer(peers, h.NodeName, from)
	if !ok {
		s.logf("refused %q from %s: identity check failed", clean(h.NodeName), sourceOf(from))
		return nil, reasonIdentity
	}
	peer := peerWithKey(peers, key)
	a := &admission{peer: peer, name: name, key: key, source: from, label: peerLabel(peer), hello: h, sourceLabel: sourceOf(from)}
	if peer.Theirs() < access.View {
		s.logf("refused %s (%s): its access does not include viewing", a.label, a.sourceLabel)
		return nil, reasonNotAllowed
	}
	if a.id = s.claim(); a.id == 0 {
		s.logf("refused %s (%s): another viewer is connected", a.label, a.sourceLabel)
		return nil, reasonBusy
	}
	select {
	case s.asking <- struct{}{}:
	default:
		// A question about an earlier viewer is still on the screen.
		s.free(a.id)
		s.logf("refused %s (%s): a question about another viewer is still open", a.label, a.sourceLabel)
		return nil, reasonBusy
	}
	s.tell(a.id, StateAskingView)
	s.logf("%s (%s) asks to see the screen", a.label, a.sourceLabel)
	if !s.askView(ctx, conn, a) {
		s.logf("viewing not allowed for %s", a.label)
		s.free(a.id)
		return nil, reasonDeclined
	}
	// The answer may have outlived a change of the map.
	now, ok := s.current(a)
	if !ok {
		s.logf("refused %s: its access changed while it was asked about", a.label)
		s.free(a.id)
		return nil, reasonNotAllowed
	}
	a.peer = now
	if conn.SetDeadline(time.Now().Add(replyWait)) != nil {
		s.free(a.id)
		return nil, reasonStopped
	}
	return a, ""
}

// askView asks the person at the computer, while the connection is watched:
// a viewer that goes away, or sends anything before the answer, makes the
// question moot, as does its access ending.
func (s *server) askView(ctx context.Context, conn net.Conn, a *admission) bool {
	if conn.SetDeadline(time.Now().Add(viewWait+5*time.Second)) != nil {
		<-s.asking
		return false
	}
	gone, unwatch := watchHello(ctx, conn)
	still := func() bool { _, ok := s.current(a); return ok }
	yes := s.ask(func() bool { return s.opts.Approver.AskView(a.label, viewWait) }, viewWait, gone, still)
	return unwatch() == nil && yes
}

// watchHello reads the connection while its viewer waits for the answer.
// No message is due from it before the answer, so a byte, the end of the
// connection or the host stopping closes gone. unwatch stops the reading
// before the session layer reads.
func watchHello(ctx context.Context, conn net.Conn) (gone <-chan struct{}, unwatch func() error) {
	g, quit, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var one [1]byte
		for {
			select {
			case <-quit:
				return
			case <-ctx.Done():
				close(g)
				return
			default:
			}
			if conn.SetReadDeadline(time.Now().Add(100*time.Millisecond)) != nil {
				close(g)
				return
			}
			n, err := conn.Read(one[:])
			var timeout net.Error
			if n > 0 || err == nil || !errors.As(err, &timeout) || !timeout.Timeout() {
				close(g)
				return
			}
		}
	}()
	return g, func() error {
		close(quit)
		<-done
		return conn.SetReadDeadline(time.Time{})
	}
}

// current reports whether the admitted viewer is still the one the evidence
// names, from the same device and owner, and may still view.
func (s *server) current(a *admission) (daemon.SessionPeer, bool) {
	peers, err := s.opts.Peers()
	if err != nil {
		return daemon.SessionPeer{}, false
	}
	name, key, ok := daemon.MatchSessionPeer(peers, a.name, a.source)
	if !ok || name != a.name || key != a.key {
		return daemon.SessionPeer{}, false
	}
	now := peerWithKey(peers, key)
	return now, now.Workspace == a.peer.Workspace && now.OwnerID == a.peer.OwnerID && now.DeviceID == a.peer.DeviceID && now.Theirs() >= access.View
}

// peerWithKey is the peer that holds key, as it is now; nobody, with no
// access, when none does.
func peerWithKey(peers []daemon.SessionPeer, key string) daemon.SessionPeer {
	for _, p := range peers {
		if p.PublicKey == key {
			return p
		}
	}
	return daemon.SessionPeer{Workspace: true}
}

// viewerSession is one admitted viewer's session.
type viewerSession struct {
	srv   *server
	a     *admission
	mux   *session.Mux
	conn  net.Conn
	gate  *session.HostControl
	in    *input // nil without an injector
	media *media

	level   atomic.Int32 // the viewer's access, as last checked
	denied  atomic.Bool  // its access ended: for good
	checked atomic.Int64 // srv.since() at the last good check

	offerMu  sync.Mutex
	requests chan session.ControlStatus // the newest control request
	done     chan struct{}
	wg       sync.WaitGroup
}

func (s *server) run(ctx context.Context, a *admission, m *session.Mux, conn net.Conn) {
	defer s.free(a.id)
	v := &viewerSession{srv: s, a: a, mux: m, conn: conn, requests: make(chan session.ControlStatus, 1), done: make(chan struct{})}
	v.level.Store(int32(a.peer.Theirs()))
	v.checked.Store(s.since())
	// Every session has a gate, also without control: without one the
	// session layer passes input on unchecked.
	v.gate = session.NewHostControl(v.onRequest)
	v.media = newMedia(s.opts.Capturer, s.opts.Video, &s.video, s.opts.PauseErrors)
	v.media.onPause, v.media.onResume = v.paused, v.resumed
	var inj session.Injector
	if s.opts.Injector != nil {
		v.in = newInput(s.opts.Injector, v.gate, v.mayInput)
		inj = v.in
	}
	stop := context.AfterFunc(ctx, func() { m.Close() })
	defer stop()
	started := time.Now()
	if v.check() {
		v.wg.Add(2)
		go v.watch()
		go v.askLoop()
		s.tell(a.id, StateViewing)
		negotiate := a.hello.ControlV1 && v.in != nil && a.peer.Theirs() >= access.Control
		h := session.ServeHostWithOptions(m, v.media.screen(), inj, hostFPS, session.HostOptions{
			Control: v.gate, NegotiateControl: negotiate, Authorized: v.authorized,
		})
		how := "pictures"
		if v.media.videoRunning() {
			how = "h264 video"
		}
		s.logf("%s sees the screen, as %s", a.label, how)
		<-m.Closed()
		h.Stop()
	} else {
		m.Close()
	}
	close(v.done)
	v.wg.Wait()
	if v.in != nil {
		v.in.Close()
	}
	s.logf("session with %s ended after %s", a.label, time.Since(started).Round(time.Second))
	if err := v.media.failure(); err != nil {
		s.fail(err)
	}
}

// check asks the evidence whether the viewer may still view, and ends the
// session for good when it may not.
func (v *viewerSession) check() bool {
	if v.denied.Load() {
		return false
	}
	now, ok := v.srv.current(v.a)
	if !ok {
		v.deny()
		return false
	}
	v.level.Store(int32(now.Theirs()))
	v.checked.Store(v.srv.since())
	return !v.denied.Load()
}

// deny ends the session at once: the viewer is cut off rather than sent what
// still waits, and what it holds is let go.
func (v *viewerSession) deny() {
	if !v.denied.CompareAndSwap(false, true) {
		return
	}
	v.srv.logf("%s lost its access: ending the session", v.a.label)
	session.CutOff(v.conn)
	v.mux.Close()
	if v.in != nil {
		v.in.release()
	}
}

// authorized is the session layer's check, asked before every picture and
// event. It only reads what the watcher found, which must be recent.
func (v *viewerSession) authorized() bool {
	return !v.denied.Load() && v.srv.since()-v.checked.Load() <= int64(staleAfter)
}

func (v *viewerSession) mayInput() bool {
	return v.authorized() && access.Level(v.level.Load()) >= access.Control && !v.media.paused.Load()
}

// watch checks the viewer's access every 125 ms, takes control away from a
// viewer whose access no longer includes it, and lets go of input whenever
// control is not on.
func (v *viewerSession) watch() {
	defer v.wg.Done()
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		if v.in != nil {
			st := v.gate.Snapshot()
			if st.State != "allowed" || v.media.paused.Load() {
				v.in.release()
			}
		}
		select {
		case <-v.done:
			return
		case <-v.mux.Closed():
			return
		case <-tick.C:
		}
		if !v.check() {
			return
		}
		if st := v.gate.Snapshot(); access.Level(v.level.Load()) < access.Control {
			switch st.State {
			case "allowed", "pending", "paused":
				if v.gate.Revoke(st.Session, st.Request) == nil {
					v.srv.logf("control taken from %s: its access is now %s", v.a.label, access.Level(v.level.Load()))
					if v.in != nil {
						v.in.release()
					}
					v.tell(StateViewing)
				}
			}
		}
	}
}

// tell tells state while the session runs.
func (v *viewerSession) tell(state string) {
	select {
	case <-v.done:
	default:
		v.srv.tell(v.a.id, state)
	}
}

// onRequest hears the viewer's control requests, on the control stream's
// goroutine: the question is asked elsewhere, so the stream reads on.
func (v *viewerSession) onRequest(st session.ControlStatus) {
	if st.State == "pending" {
		v.offerMu.Lock()
		select {
		case <-v.requests:
		default:
		}
		v.requests <- st
		v.offerMu.Unlock()
		return
	}
	// The viewer withdrew its request, or gave control back.
	if v.in != nil {
		v.in.release()
	}
	v.tell(StateViewing)
}

// askLoop asks about the viewer's control requests one at a time, the
// newest first.
func (v *viewerSession) askLoop() {
	defer v.wg.Done()
	for {
		select {
		case <-v.done:
			return
		case st := <-v.requests:
			v.decide(st)
		}
	}
}

func (v *viewerSession) decide(st session.ControlStatus) {
	s := v.srv
	current := func() bool {
		return v.gate.Snapshot() == st && v.authorized() && access.Level(v.level.Load()) >= access.Control
	}
	no := func() {
		_ = v.gate.Decide(st.Session, st.Request, false) // fails for a request that is gone already
		v.tell(StateViewing)
	}
	if !current() || !s.waitQuestion(v.done, current) {
		no()
		return
	}
	v.tell(StateAskingControl)
	s.logf("%s asks to control the mouse and keyboard", v.a.label)
	yes := s.ask(func() bool { return s.opts.Approver.AskControl(v.a.label, controlWait) }, controlWait, v.done, current)
	if yes && v.gate.Decide(st.Session, st.Request, true) == nil {
		s.logf("%s controls the mouse and keyboard", v.a.label)
		v.tell(StateControlling)
		return
	}
	s.logf("control not allowed for %s", v.a.label)
	no()
}

// paused and resumed hear of the secure desktop.
func (v *viewerSession) paused() {
	if v.in != nil {
		v.in.release()
	}
	v.srv.logf("the secure desktop is in front: no pictures or input until it goes")
	v.tell(StateSecureDesktop)
}

func (v *viewerSession) resumed() {
	if v.in != nil {
		v.in.release() // what Windows refused to let go during the pause
	}
	v.srv.logf("the secure desktop is gone: sharing again")
	v.tell(StateSharing)
}

// releaser is an injector that lets go of what it holds itself.
type releaser interface{ ReleaseAll() error }

// input is a session's view of the injector. Every event is checked again
// under the lock that release takes, so nothing is pressed after a release
// that control's end brought.
type input struct {
	inj  session.Injector
	gate *session.HostControl
	may  func() bool

	mu    sync.Mutex
	shut  bool
	dirty bool                          // something may be held
	held  map[string]session.InputEvent // for an injector that is no releaser
}

func newInput(inj session.Injector, gate *session.HostControl, may func() bool) *input {
	// Dirty at first: an earlier session's release that the system refused
	// is tried again.
	return &input{inj: inj, gate: gate, may: may, dirty: true}
}

func (i *input) Inject(ev session.InputEvent) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.shut || !i.gate.InputAllowed(ev) || !i.may() {
		return nil // dropped, never kept for later
	}
	i.dirty = true
	if _, ok := i.inj.(releaser); !ok {
		k := ev.Kind + "\x00" + ev.Button + "\x00" + ev.Text
		switch ev.Action {
		case "down":
			if _, held := i.held[k]; held || len(i.held) < maxHeld {
				if i.held == nil {
					i.held = map[string]session.InputEvent{}
				}
				i.held[k] = ev
			}
		case "up":
			delete(i.held, k)
		}
	}
	return i.inj.Inject(ev)
}

// release lets go of everything the viewer holds down.
func (i *input) release() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.releaseLocked()
}

func (i *input) releaseLocked() {
	if !i.dirty {
		return
	}
	if r, ok := i.inj.(releaser); ok {
		if r.ReleaseAll() == nil {
			i.dirty = false
		}
		// Otherwise what was refused stays held, for the next look.
		return
	}
	for k, ev := range i.held {
		ev.Action = "up"
		_ = i.inj.Inject(ev)
		delete(i.held, k)
	}
	i.dirty = false
}

// Close ends the session's input: everything is let go, and nothing more
// passes. The injector itself stays open for the next session.
func (i *input) Close() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.shut = true
	i.releaseLocked()
	return nil
}

// videoOwner is the session whose encoder the video source runs now: the
// one whose StartVideo reached it last. An older session's late calls, above
// all its StopVideo, never reach a newer session's encoder. mu is held across
// every call to the source.
type videoOwner struct {
	mu  sync.Mutex
	cur *media
}

// media is one session's view of the screen and the encoder.
type media struct {
	cap       session.Capturer
	src       session.VideoSource // nil without video
	owner     *videoOwner
	pauseErrs []error
	// onPause and onResume hear of the secure desktop coming and going.
	onPause, onResume func()

	paused atomic.Bool
	mu     sync.Mutex
	closed bool
	failed error // the first capture failure

	// Video, under owner.mu.
	probedAt time.Time // the last look at the screen
	askedAt  time.Time // the last keyframe asked for after a pause
	needKey  bool      // units are dropped until a key, after a pause
}

func newMedia(cap session.Capturer, src session.VideoSource, owner *videoOwner, pauseErrs []error) *media {
	return &media{cap: cap, src: src, owner: owner, pauseErrs: pauseErrs}
}

// screen is the session's capturer: one that can also encode video only
// when there is a video source.
func (m *media) screen() session.Capturer {
	if m.src == nil {
		return &screen{m}
	}
	return &videoScreen{screen{m}}
}

func (m *media) failure() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failed
}

func (m *media) videoRunning() bool {
	if m.src == nil {
		return false
	}
	m.owner.mu.Lock()
	defer m.owner.mu.Unlock()
	return m.owner.cur == m
}

func (m *media) pausing(err error) bool {
	for _, p := range m.pauseErrs {
		if p != nil && errors.Is(err, p) {
			return true
		}
	}
	return false
}

// capture takes a picture. While the secure desktop is in front it gives
// none, so the session goes on and the viewer keeps the last one.
func (m *media) capture() ([]byte, bool, error) {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return nil, false, errSessionOver
	}
	img, changed, err := m.cap.Capture()
	if err != nil {
		if m.pausing(err) {
			if m.paused.CompareAndSwap(false, true) && m.onPause != nil {
				m.onPause()
			}
			return nil, false, nil
		}
		m.mu.Lock()
		if m.failed == nil {
			m.failed = err
		}
		m.mu.Unlock()
		return nil, false, err
	}
	if m.paused.CompareAndSwap(true, false) && m.onResume != nil {
		m.onResume()
	}
	return img, changed, nil
}

// screen passes a session's calls on to the computer's capturer, but its
// Close only ends the session's use of it.
type screen struct{ m *media }

func (s *screen) Capture() ([]byte, bool, error) { return s.m.capture() }
func (s *screen) Geometry() (int, int)           { return s.m.cap.Geometry() }

func (s *screen) SetQuality(q int) {
	if t, ok := s.m.cap.(session.TuneableCapturer); ok {
		t.SetQuality(q)
	}
}

func (s *screen) Close() error {
	s.m.mu.Lock()
	s.m.closed = true
	s.m.mu.Unlock()
	return nil
}

// videoScreen is a screen with the encoder, which its session reaches only
// while it owns it.
type videoScreen struct{ screen }

func (v *videoScreen) StartVideo(codec string, bitrate int) (int, int, error) {
	m := v.m
	m.owner.mu.Lock()
	defer m.owner.mu.Unlock()
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return 0, 0, errSessionOver
	}
	w, h, err := m.src.StartVideo(codec, bitrate)
	// A start releases what ran before, whether it works or not.
	m.owner.cur = nil
	if err != nil {
		return 0, 0, err
	}
	m.owner.cur = m
	m.probedAt, m.needKey = time.Time{}, false
	return w, h, nil
}

// NextVideo passes the encoder's units on, but none while the secure
// desktop is in front, and after it none until a key: the viewer's decoder
// lacks what the units in between referred to. Units it drops do not count
// against wait.
func (v *videoScreen) NextVideo(wait time.Duration) (session.VideoUnit, error) {
	m := v.m
	m.owner.mu.Lock()
	defer m.owner.mu.Unlock()
	if m.owner.cur != m {
		return session.VideoUnit{}, errNotOwner
	}
	deadline := time.Now().Add(wait)
	if err := m.probe(); err != nil {
		return session.VideoUnit{}, err
	}
	for {
		u, err := m.src.NextVideo(max(time.Until(deadline), 0))
		if err != nil || len(u.Data) == 0 && len(u.Still) == 0 {
			return u, err
		}
		switch {
		case m.paused.Load():
			// The viewer keeps the last picture.
		case m.needKey && len(u.Data) > 0 && !u.Key:
			if time.Since(m.askedAt) >= keyAgain {
				m.src.RequestKeyFrame()
				m.askedAt = time.Now()
			}
		default:
			if u.Key {
				m.needKey = false
			}
			return u, nil
		}
		if time.Until(deadline) <= 0 {
			return session.VideoUnit{}, nil
		}
	}
}

// probe looks at the screen now and then while video goes: only a capture
// tells of the secure desktop. Under owner.mu.
func (m *media) probe() error {
	every := probeEvery
	if m.paused.Load() {
		every = probePaused
	}
	if !m.probedAt.IsZero() && time.Since(m.probedAt) < every {
		return nil
	}
	m.probedAt = time.Now()
	was := m.paused.Load()
	if _, _, err := m.capture(); err != nil {
		return err
	}
	if was && !m.paused.Load() {
		m.needKey = true
		m.src.RequestKeyFrame()
		m.askedAt = time.Now()
	}
	return nil
}

func (v *videoScreen) SetBitrate(bitrate int) {
	m := v.m
	m.owner.mu.Lock()
	defer m.owner.mu.Unlock()
	if m.owner.cur == m {
		m.src.SetBitrate(bitrate)
	}
}

func (v *videoScreen) RequestKeyFrame() {
	m := v.m
	m.owner.mu.Lock()
	defer m.owner.mu.Unlock()
	if m.owner.cur == m {
		m.src.RequestKeyFrame()
	}
}

// StopVideo stops the encoder if this session still owns it, and leaves a
// newer session's alone.
func (v *videoScreen) StopVideo() {
	m := v.m
	m.owner.mu.Lock()
	defer m.owner.mu.Unlock()
	if m.owner.cur == m {
		m.src.StopVideo()
		m.owner.cur = nil
	}
}

func sourceOf(addr net.Addr) string {
	if tcp, ok := addr.(*net.TCPAddr); ok && tcp != nil {
		return tcp.IP.String()
	}
	if addr == nil {
		return ""
	}
	return addr.String()
}

// clean bounds a name for a dialog or a log line: no control or format
// characters, at most 64 of the rest.
func clean(s string) string {
	var out []rune
	for _, r := range s {
		if len(out) == 64 {
			break
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			continue
		}
		out = append(out, r)
	}
	return strings.TrimSpace(string(out))
}

// peerLabel names a viewer for the person at the computer: its name in the
// map, with its owner's in a workspace.
func peerLabel(p daemon.SessionPeer) string {
	label := clean(p.Name)
	if label == "" {
		label = "a mesh device"
	}
	if owner := clean(p.OwnerName); p.Workspace && owner != "" && !strings.EqualFold(owner, label) {
		label += " (" + owner + ")"
	}
	return label
}
