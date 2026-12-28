// Package deskhost hosts this computer's screen from a program in the
// signed-in user's session, which can see the desktop and use its mouse and
// keyboard as the system service cannot.
//
// It listens on the mesh address and serves one viewer at a time: one the
// daemon's session evidence names uniquely by name, address and key, and
// that a workspace lets view. The person at the computer allows viewing,
// and separately control, through an Approver; control means the whole
// mouse and keyboard, which a phone's fingers work through package
// fingers. Authorization is checked again every 125 ms, and a session whose
// viewer lost its access ends. Input stops, and whatever the viewer holds
// down is let go, as soon as control or the session ends.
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
	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/cooldown"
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
	// every 125 ms while one is asked about or served, never twice at once.
	// An error is a no: it refuses the viewer or ends its session. Only one
	// that wraps ErrNoAnswer is not: Peers is then called again, and the no
	// comes once the last good evidence was asked for more than a second ago.
	// A call that takes longer than a second, counted from its own start, has
	// not answered either; Serve does not wait for one that hangs.
	Peers func() ([]daemon.SessionPeer, error)
	// ConfirmedFor is how long ago the control server last answered the
	// daemon: daemon.ConfirmedFor, or what the daemon.ConfirmedForHeader of
	// the evidence said plus the time since it came. It is called right after
	// a Peers that worked, on the same goroutine. A viewer of a workspace may
	// go on for daemon.AttendedConfirmLimit without an answer, counted from
	// its admission if that was later. Nil, or a negative value for "not
	// known", gives no answer to go by: with nil, viewers of a workspace are
	// refused.
	ConfirmedFor func() time.Duration
	// ScreenRate gives, for a viewer's address, the function that says how
	// many bytes a second its screen may take now, 0 for no limit: the
	// relay's allowance while the viewer is reached through it. That function
	// is asked before every picture and must not block. Nil, or a nil
	// function, holds every viewer to session.RelayedScreenBytesPerSecond.
	ScreenRate func(viewer net.Addr) func() int
	// Listening, when set, is called once, when viewers can connect. It must
	// not block.
	Listening func()
	// Rests are the waits after a no. A caller that serves again hands the
	// same ones to every Serve, so that starting again does not end them. Nil
	// forgets them with this Serve.
	Rests *Rests
	// Started, when set, is called once for each viewer admitted, before it
	// sees anything, with the controls for the person at this computer. It
	// must not block.
	Started func(Session)
	// Capturer takes the pictures and says the screen's size. One that is a
	// Looker is not asked for a picture while video goes.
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

// Looker is a Capturer that can say, without taking a picture, what Capture
// would fail with now: one of Options.PauseErrors, a screen that changed size,
// or nil. The host asks it between two units of video, so it must be quick.
type Looker interface{ Look() error }

// Session is what the person at this computer can do about a viewer's
// session. Both may be called from any goroutine, also from Tell and Started,
// any number of times, and also when the session is over: they then do
// nothing. They do not wait for the viewer or for Tell. When they return, no
// more input passes and what the viewer held down is let go, or, when the
// system refuses that, is being tried again.
type Session interface {
	// End ends the session. The viewer may ask to see the screen again after
	// the wait that follows every no.
	End()
	// RevokeControl takes the mouse and keyboard back, or declines the
	// request that is open. The viewer goes on seeing the screen, and may ask
	// again after the wait that follows every no.
	RevokeControl()
}

const (
	// viewWait and controlWait bound the two local questions.
	viewWait    = 45 * time.Second
	controlWait = 30 * time.Second
	// checkEvery is how often a viewer's access is checked again.
	checkEvery = 125 * time.Millisecond
	// staleAfter bounds a call to Peers, and the age of the evidence a
	// session goes by, counted from when it was asked for: Peers that hang
	// do not keep a session alive.
	staleAfter = time.Second
	// releaseAgain is how often a release that the system refused is tried
	// again, as Windows refuses while the secure desktop is in front.
	releaseAgain = 200 * time.Millisecond
	// helloWait bounds a connection that has not identified itself, and
	// replyWait the answer once a person has decided.
	helloWait = 15 * time.Second
	replyWait = 10 * time.Second
	// hostFPS is the most pictures a second when the screen goes as JPEG.
	hostFPS = 15
	// probeEvery is how often the screen is looked at while video goes, for
	// the secure desktop, which the video does not tell of; probePaused while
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
	reasonResting    = "viewing was not allowed here a moment ago; try again later"
	reasonSilent     = "this computer cannot confirm that you are still allowed"
)

var (
	errSessionOver = errors.New("deskhost: session over")
	errNotCurrent  = errors.New("deskhost: the viewer may not view any more")
	errNotOwner    = errors.New("deskhost: the encoder belongs to a newer session")
	errVideoSize   = errors.New("deskhost: the video came back at another size")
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
	ln, err := listenOn(ip)
	if err != nil {
		s.closeDevices()
		return err
	}
	return s.serve(ctx, ln)
}

func listenOn(ip string) (net.Listener, error) {
	addr := net.JoinHostPort(ip, strconv.Itoa(netmap.SessionPort))
	ln, err := listen("tcp4", addr)
	if err != nil {
		return nil, fmt.Errorf("deskhost: listen on %s: %w", addr, err)
	}
	return ln, nil
}

// CanListen gives the error that Serve would have for its listener now. It
// needs no devices.
func CanListen(meshIP string) error {
	ln, err := listenOn(meshIP)
	if err != nil {
		return err
	}
	return ln.Close()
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
	// now is a clock that also counts sleep where it can; replaced in tests.
	now    func() time.Duration
	source evidenceSource
	hands  *hands // nil without an injector
	// Rests after a question that got no yes.
	viewRest, controlRest *cooldown.Cooldown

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
	s := &server{
		opts: opts, log: log.New(w, "", log.LstdFlags), epoch: time.Now(), now: bootclock.Running,
		timer: func(d time.Duration) (<-chan time.Time, func() bool) {
			t := time.NewTimer(d)
			return t.C, t.Stop
		},
		asking: make(chan struct{}, 1), opening: map[string]int{},
	}
	rests := opts.Rests
	if rests == nil {
		rests = NewRests()
	}
	s.viewRest, s.controlRest = rests.view, rests.control
	if opts.Injector != nil {
		s.hands = &hands{inj: opts.Injector, now: func() time.Duration { return s.now() }}
	}
	return s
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
	if s.hands != nil {
		quit, retried := make(chan struct{}), make(chan struct{})
		go func() { defer close(retried); s.hands.retry(quit) }()
		defer func() {
			close(quit)
			<-retried
			if err := s.hands.last(); err != nil {
				s.logf("a key or button may still be held down: %v", err)
			}
		}()
	}
	s.logf("listening on %s", ln.Addr())
	if s.opts.Listening != nil {
		s.opts.Listening()
	}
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

// tell tells the Approver what state returns for the viewer in slot id, if
// it still has the slot and the state is new. state is asked under the lock:
// whoever changes something tells after the change, so the last state told is
// always the true one. "" tells nothing.
func (s *server) tell(id uint64, state func() string) {
	s.tellMu.Lock()
	defer s.tellMu.Unlock()
	if id == 0 || s.slot != id {
		return
	}
	now := state()
	if now == "" || s.told == now {
		return
	}
	s.told, s.toldSlot = now, true
	s.opts.Approver.Tell(now)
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

// ask makes one Approver call and reports whether its answer is a yes that
// counts. The caller took s.asking for it; the call gives it back when it
// returns. ask waits for the answer until timeout, until gone closes, or
// until current says the question is moot, and is then no, whatever the call
// answers later. current must not block; it is asked again once the answer is
// yes, and says whether that still counts.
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
	admitted    time.Duration // when viewing was allowed, by server.now
	good        int64         // server.since() when the last good evidence until then was asked for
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
	ev, err := s.evidence(ctx, true)
	if err != nil {
		s.logf("refused %q from %s: no session evidence: %v", clean(h.NodeName), sourceOf(from), err)
		return nil, reasonIdentity
	}
	name, key, ok := daemon.MatchSessionPeer(ev.peers, h.NodeName, from)
	if !ok {
		s.logf("refused %q from %s: identity check failed", clean(h.NodeName), sourceOf(from))
		return nil, reasonIdentity
	}
	peer := peerWithKey(ev.peers, key)
	a := &admission{peer: peer, name: name, key: key, source: from, label: peerLabel(peer), hello: h, sourceLabel: sourceOf(from), good: ev.at}
	if peer.Theirs() < access.View {
		s.logf("refused %s (%s): its access does not include viewing", a.label, a.sourceLabel)
		return nil, reasonNotAllowed
	}
	if peer.Workspace && s.opts.ConfirmedFor == nil {
		s.logf("refused %s (%s): nothing says when the control server last answered", a.label, a.sourceLabel)
		return nil, reasonSilent
	}
	if a.id = s.claim(); a.id == 0 {
		s.logf("refused %s (%s): another viewer is connected", a.label, a.sourceLabel)
		return nil, reasonBusy
	}
	// Looked at with the slot held: a no is noted before the slot is free.
	if left := s.viewRest.Left(key, s.now()); left > 0 {
		s.free(a.id)
		s.logf("refused %s (%s): not asking about it for another %s", a.label, a.sourceLabel, left.Round(time.Second))
		return nil, reasonResting
	}
	select {
	case s.asking <- struct{}{}:
	default:
		// A question about an earlier viewer is still on the screen.
		s.free(a.id)
		s.logf("refused %s (%s): a question about another viewer is still open", a.label, a.sourceLabel)
		return nil, reasonBusy
	}
	s.tell(a.id, func() string { return StateAskingView })
	s.logf("%s (%s) asks to see the screen", a.label, a.sourceLabel)
	// A question that counts for nothing in the end is a no: noted before the
	// slot is free, unless it is the host that ended it.
	declined := func() {
		if ctx.Err() == nil {
			s.viewRest.Declined(key, s.now())
		}
	}
	if !s.askView(ctx, conn, a) {
		declined()
		s.logf("viewing not allowed for %s", a.label)
		s.free(a.id)
		return nil, reasonDeclined
	}
	// The answer may have outlived a change of the map.
	now, ev, err := s.confirm(ctx, a, func() int64 { return a.good })
	if err != nil {
		declined()
		s.logf("refused %s: its access changed while it was asked about", a.label)
		s.free(a.id)
		return nil, reasonNotAllowed
	}
	a.peer, a.admitted, a.good = now, s.now(), ev.at
	if conn.SetDeadline(time.Now().Add(replyWait)) != nil {
		declined()
		s.free(a.id)
		return nil, reasonStopped
	}
	s.viewRest.Cleared(key)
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
	// The access is looked at beside the question, which so never waits for
	// Peers.
	looking, stop := context.WithCancel(ctx)
	looked := make(chan struct{})
	var lost atomic.Bool
	go func() {
		defer close(looked)
		tick := time.NewTicker(checkEvery)
		defer tick.Stop()
		for {
			_, ev, err := s.current(looking, a, false)
			switch {
			case err == nil:
				a.good = ev.at
			case looking.Err() == nil && !s.missed(err, a.good):
				lost.Store(true)
				return
			}
			select {
			case <-looking.Done():
				return
			case <-tick.C:
			}
		}
	}()
	counts := s.ask(func() bool { return s.opts.Approver.AskView(a.label, viewWait) }, viewWait, gone, func() bool { return !lost.Load() })
	stop()
	<-looked
	return unwatch() == nil && counts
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

// current gives the admitted viewer as it is now, when it is still the one the
// evidence names, from the same device and owner, and may still view. Its
// error is errNotCurrent when it is not, or why there is no evidence.
func (s *server) current(ctx context.Context, a *admission, fresh bool) (daemon.SessionPeer, evidence, error) {
	ev, err := s.evidence(ctx, fresh)
	if err != nil {
		return daemon.SessionPeer{}, ev, err
	}
	name, key, ok := daemon.MatchSessionPeer(ev.peers, a.name, a.source)
	if !ok || name != a.name || key != a.key {
		return daemon.SessionPeer{}, ev, errNotCurrent
	}
	now := peerWithKey(ev.peers, key)
	if now.Workspace != a.peer.Workspace || now.OwnerID != a.peer.OwnerID || now.DeviceID != a.peer.DeviceID || now.Theirs() < access.View {
		return daemon.SessionPeer{}, ev, errNotCurrent
	}
	return now, ev, nil
}

// confirm is current with evidence asked for after the call began. When nobody
// answers it asks again, for as long as the last good evidence counts: good
// says when that was asked for.
func (s *server) confirm(ctx context.Context, a *admission, good func() int64) (daemon.SessionPeer, evidence, error) {
	for {
		now, ev, err := s.current(ctx, a, true)
		if err == nil || !s.missed(err, good()) {
			return now, ev, err
		}
		select {
		case <-ctx.Done():
			return now, ev, ctx.Err()
		case <-time.After(checkEvery):
		}
	}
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

// videoOwner is the session whose encoder the video source runs now: the
// one whose StartVideo reached it last. An older session's late calls, above
// all its StopVideo, never reach a newer session's encoder. mu is held across
// every call to the source.
type videoOwner struct {
	mu  sync.Mutex
	cur *media
}

// contextStarter is a video source whose start ends with a context, which the
// video itself does not.
type contextStarter interface {
	StartVideoContext(ctx context.Context, codec string, bitrate int) (width, height int, err error)
}

// media is one session's view of the screen and the encoder.
type media struct {
	ctx       context.Context // the session's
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
	// news: a change of the screen that this session has not been given.
	// The capturer says only what changed since its last picture, and that
	// one may have gone to an earlier session or to a probe.
	news bool

	// Video, under owner.mu.
	probedAt time.Time // the last look at the screen
	askedAt  time.Time // the last keyframe asked for after a pause
	needKey  bool      // units are dropped until a key, after a pause
	codec    string
	bitrate  int // the one last asked for
	width    int // the size the viewer was told
	height   int
	lost     bool // the encoder ended on the secure desktop: start it again after
	again    bool // it was started again, and has given no key yet
}

func newMedia(ctx context.Context, cap session.Capturer, src session.VideoSource, owner *videoOwner, pauseErrs []error) *media {
	return &media{ctx: ctx, cap: cap, src: src, owner: owner, pauseErrs: pauseErrs, news: true}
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

// fail notes why the screen cannot go on.
func (m *media) fail(err error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failed == nil {
		m.failed = err
	}
	return err
}

// capture takes a picture. While the secure desktop is in front it gives
// none, so the session goes on and the viewer keeps the last one. A probe
// only looks: what changed then is still told with the next picture.
func (m *media) capture(probe bool) ([]byte, bool, error) {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return nil, false, errSessionOver
	}
	img, changed, err := m.cap.Capture()
	if secure, err := m.found(err); secure || err != nil {
		return nil, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(img) > 0 {
		changed = changed || m.news
		m.news = changed && probe
	}
	return img, changed, nil
}

// found takes in what a capture or a look failed with, nil when it did not:
// the secure desktop pauses the session, and anything else ends it.
func (m *media) found(err error) (secure bool, _ error) {
	switch {
	case err == nil:
		if m.paused.CompareAndSwap(true, false) && m.onResume != nil {
			m.onResume()
		}
		return false, nil
	case m.pausing(err):
		if m.paused.CompareAndSwap(false, true) && m.onPause != nil {
			m.onPause()
		}
		return true, nil
	}
	return false, m.fail(err)
}

// look finds out what a capture would, without the picture when the capturer
// can: a large one takes a tenth of a second, in which no video goes.
func (m *media) look() error {
	l, ok := m.cap.(Looker)
	if !ok {
		_, _, err := m.capture(true)
		return err
	}
	_, err := m.found(l.Look())
	return err
}

// screen passes a session's calls on to the computer's capturer, but its
// Close only ends the session's use of it.
type screen struct{ m *media }

func (s *screen) Capture() ([]byte, bool, error) { return s.m.capture(false) }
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
	if closed || m.ctx.Err() != nil {
		return 0, 0, errSessionOver
	}
	w, h, err := m.start(codec, bitrate)
	// A start releases what ran before, whether it works or not.
	m.owner.cur = nil
	if err != nil {
		return 0, 0, err
	}
	m.owner.cur = m
	m.probedAt, m.needKey, m.lost, m.again = time.Time{}, false, false, false
	m.codec, m.bitrate, m.width, m.height = codec, bitrate, w, h
	return w, h, nil
}

// start starts the encoder. It can take many seconds, in which the viewer may
// leave or the host stop: neither its place nor Serve then waits for it.
func (m *media) start(codec string, bitrate int) (int, int, error) {
	if s, ok := m.src.(contextStarter); ok {
		return s.StartVideoContext(m.ctx, codec, bitrate)
	}
	return m.src.StartVideo(codec, bitrate)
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
	for !m.lost {
		u, err := m.src.NextVideo(max(time.Until(deadline), 0))
		if err != nil {
			return session.VideoUnit{}, m.sourceEnded(err)
		}
		if len(u.Data) == 0 && len(u.Still) == 0 {
			return u, nil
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
				m.needKey, m.again = false, false
			}
			return u, nil
		}
		if time.Until(deadline) <= 0 {
			break
		}
	}
	return session.VideoUnit{}, nil
}

// sourceEnded decides what the encoder's end means: ffmpeg's capture can end
// when the secure desktop comes in front, or the screen changes size, before
// a probe has seen either. On the secure desktop the session pauses, and the
// encoder starts again after it. nil goes on. Under owner.mu.
func (m *media) sourceEnded(ended error) error {
	// It may also have ended during a pause that a probe has just seen end.
	was := m.paused.Load() || m.needKey && !m.again
	m.probedAt = time.Now()
	if _, _, err := m.capture(true); err != nil {
		return err
	}
	if !was && !m.paused.Load() {
		return ended
	}
	m.src.StopVideo()
	m.lost = true
	if m.paused.Load() {
		return nil
	}
	return m.restart()
}

// restart starts the encoder again after the secure desktop. The viewer was
// told the video's size once, so another size ends the screen as a changed
// monitor does. Under owner.mu.
func (m *media) restart() error {
	w, h, err := m.start(m.codec, m.bitrate)
	if err != nil {
		if _, _, cerr := m.capture(true); cerr != nil {
			return cerr
		}
		if m.paused.Load() {
			return nil // in front again: after it, once more
		}
		return err
	}
	if w != m.width || h != m.height {
		m.src.StopVideo()
		return m.fail(fmt.Errorf("%w: %dx%d, was %dx%d", errVideoSize, w, h, m.width, m.height))
	}
	m.lost, m.needKey, m.again, m.askedAt = false, true, true, time.Now()
	return nil
}

// probe looks at the screen now and then while video goes, which does not
// tell of the secure desktop. Under owner.mu.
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
	if err := m.look(); err != nil {
		return err
	}
	if was && !m.paused.Load() {
		if m.lost {
			return m.restart()
		}
		// The secure desktop may have ended also an encoder that was just
		// started again: once more, then.
		m.needKey, m.again = true, false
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
		m.bitrate = bitrate
		if !m.lost {
			m.src.SetBitrate(bitrate)
		}
	}
}

func (v *videoScreen) RequestKeyFrame() {
	m := v.m
	m.owner.mu.Lock()
	defer m.owner.mu.Unlock()
	if m.owner.cur == m && !m.lost {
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
		if !m.lost {
			m.src.StopVideo()
		}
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
