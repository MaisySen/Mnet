package deskhost

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/fingers"
	"fintex.au/mnet/internal/session"
)

// viewerSession is one admitted viewer's session.
type viewerSession struct {
	srv   *server
	a     *admission
	ctx   context.Context // ends with the connection or the host
	host  context.Context // ends with the host
	mux   *session.Mux
	conn  net.Conn
	gate  *session.HostControl
	in    *input // nil without an injector
	media *media

	level   atomic.Int32 // the viewer's access, as last checked
	denied  atomic.Bool  // its access ended: for good
	checked atomic.Int64 // srv.since() when the last good evidence was asked for
	asking  atomic.Bool  // the control question is open
	secure  atomic.Bool  // the secure desktop is in front, and its end not told yet

	evMu  sync.Mutex
	seen  uint64        // the newest evidence taken in
	doubt time.Duration // since when the server has been silent too long; 0 while not

	ending   sync.Once // End notes its rest once
	offerMu  sync.Mutex
	requests chan session.ControlStatus // the newest control request
	nudge    chan struct{}              // the watcher should tell the state
	wg       sync.WaitGroup
}

var _ Session = (*viewerSession)(nil)

func (s *server) run(ctx context.Context, a *admission, m *session.Mux, conn net.Conn) {
	defer s.free(a.id)
	own, cancel := context.WithCancel(ctx)
	defer cancel()
	v := &viewerSession{srv: s, a: a, ctx: own, host: ctx, mux: m, conn: conn,
		requests: make(chan session.ControlStatus, 1), nudge: make(chan struct{}, 1)}
	v.level.Store(int32(a.peer.Theirs()))
	v.checked.Store(a.good)
	// Every session has a gate, also without control: without one the
	// session layer passes input on unchecked.
	v.gate = session.NewHostControl(v.onRequest)
	v.media = newMedia(own, s.opts.Capturer, s.opts.Video, &s.video, s.opts.PauseErrors)
	v.media.onPause, v.media.onResume = v.paused, v.resumed
	var inj session.Injector
	if s.hands != nil {
		w, h := s.opts.Capturer.Geometry()
		wheel, ok := s.opts.Injector.(session.FineScroller)
		v.in = &input{hands: s.hands, gate: v.gate, may: v.mayInput, fingers: fingers.New(w, h, ok && wheel.ScrollsFine())}
		// Never nav: a computer has no Back, Home or Recents.
		v.gate.SetInputs([]string{session.ControlInputTouch, session.ControlInputText, session.ControlInputKeys})
		inj = v.in
	}
	// Input ends with the connection or the host, whatever the rest still
	// waits for: starting video can take many seconds.
	v.wg.Add(1)
	go func() {
		defer v.wg.Done()
		select {
		case <-m.Closed():
		case <-own.Done():
		}
		v.stopInput()
		cancel()
		m.Close()
	}()
	started := time.Now()
	if v.check(true) {
		if s.opts.Started != nil {
			s.opts.Started(v)
		}
		v.wg.Add(2)
		go v.watch()
		go v.askLoop()
		v.tell()
		negotiate := a.hello.ControlV1 && v.in != nil && a.peer.Theirs() >= access.Control
		h := session.ServeHostWithOptions(m, v.media.screen(), inj, hostFPS, session.HostOptions{
			Control: v.gate, NegotiateControl: negotiate, Authorized: v.authorized,
			ScreenBytesPerSecond: s.screenRate(a.source),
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
	v.wg.Wait()
	s.logf("session with %s ended after %s", a.label, time.Since(started).Round(time.Second))
	if err := v.media.failure(); err != nil {
		s.fail(err)
	}
}

func (s *server) screenRate(viewer net.Addr) func() int {
	if s.opts.ScreenRate != nil {
		if rate := s.opts.ScreenRate(viewer); rate != nil {
			return rate
		}
	}
	return func() int { return session.RelayedScreenBytesPerSecond }
}

// End is Session's.
func (v *viewerSession) End() {
	v.stopInput()
	v.ending.Do(func() {
		if v.ctx.Err() == nil {
			// Noted before the slot is free, so the viewer cannot ask again
			// at once.
			v.srv.viewRest.declined(v.a.key, v.srv.now())
		}
	})
	v.mux.Close()
}

// RevokeControl is Session's.
func (v *viewerSession) RevokeControl() {
	// Again when the viewer's next request came in between.
	for range 3 {
		st := v.gate.Snapshot()
		if st.State != "allowed" && st.State != "paused" && st.State != "pending" {
			break
		}
		if v.gate.Revoke(st.Session, st.Request) != nil {
			continue
		}
		if st.State != "pending" {
			// The open question notes its own no.
			v.srv.controlRest.declined(v.a.key, v.srv.now())
		}
		break
	}
	v.release()
	// Told by the watcher: this may be a call from Tell.
	select {
	case v.nudge <- struct{}{}:
	default:
	}
}

func (v *viewerSession) stopInput() {
	if v.in != nil {
		v.in.end()
	}
}

func (v *viewerSession) release() {
	if v.in != nil {
		v.in.release()
	}
}

// check asks the evidence whether the viewer may still view, and ends the
// session for good when it may not. With fresh, the evidence is asked for
// after the call began. A question that nobody answered is no no while the
// last good evidence counts: without fresh, the caller then asks again later.
func (v *viewerSession) check(fresh bool) bool {
	if v.denied.Load() {
		return false
	}
	var now daemon.SessionPeer
	var ev evidence
	var err error
	if fresh {
		now, ev, err = v.srv.confirm(v.ctx, v.a, v.checked.Load)
	} else {
		now, ev, err = v.look()
	}
	if v.ctx.Err() != nil {
		return false // over already, not denied
	}
	switch {
	case err == nil:
		if !v.takeIn(now, ev) {
			v.deny()
		}
	case fresh || !v.srv.missed(err, v.checked.Load()):
		if errors.Is(err, ErrNoAnswer) {
			v.srv.logf("the daemon has not answered for a second")
		}
		v.deny()
	}
	return !v.denied.Load()
}

// look is server.current, waited for no longer than the last good evidence
// counts: an answer after that would come too late.
func (v *viewerSession) look() (daemon.SessionPeer, evidence, error) {
	left := staleAfter - time.Duration(v.srv.since()-v.checked.Load())
	ctx, cancel := context.WithTimeoutCause(v.ctx, left+time.Millisecond, errNoEvidence)
	defer cancel()
	now, ev, err := v.srv.current(ctx, v.a, false)
	if err != nil && errors.Is(err, ctx.Err()) {
		err = context.Cause(ctx)
	}
	return now, ev, err
}

// takeIn takes good evidence in, unless the server's silence ends the
// session. That is the rule of daemon.Trusted for a session a person
// allowed: in a workspace, the control server must have answered within
// AttendedConfirmLimit, counted from the admission if that was later. When that
// answer gets too old, the daemon has ConfirmWait to get a new one. This is for
// a server that was silent while the computer was awake. A session is not meant
// to outlast a sleep: the evidence is then older than staleAfter, which ends it
// at the next look.
func (v *viewerSession) takeIn(peer daemon.SessionPeer, ev evidence) bool {
	v.evMu.Lock()
	defer v.evMu.Unlock()
	if ev.n < v.seen {
		return true // newer evidence counts already
	}
	v.seen = ev.n
	if peer.Workspace {
		now := v.srv.now()
		switch {
		case min(ev.silent, now-v.a.admitted) < daemon.AttendedConfirmLimit:
			v.doubt = 0
		case v.doubt == 0:
			v.doubt = max(now, 1)
		case now-v.doubt >= daemon.ConfirmWait:
			v.srv.logf("the control server has not answered for too long")
			return false
		}
	}
	v.level.Store(int32(peer.Theirs()))
	v.checked.Store(ev.at)
	return true
}

// deny ends the session at once: the viewer is cut off rather than sent what
// still waits, and what it holds is let go.
func (v *viewerSession) deny() {
	if !v.denied.CompareAndSwap(false, true) {
		return
	}
	v.srv.logf("%s may not go on: ending the session", v.a.label)
	v.stopInput()
	session.CutOff(v.conn)
	v.mux.Close()
}

// authorized is the session layer's check, asked before every picture and
// event. It only reads what the watcher found, which must be recent.
func (v *viewerSession) authorized() bool {
	return !v.denied.Load() && v.srv.since()-v.checked.Load() <= int64(staleAfter)
}

func (v *viewerSession) mayControl() bool {
	return v.authorized() && access.Level(v.level.Load()) >= access.Control
}

func (v *viewerSession) mayInput() bool { return v.mayControl() && !v.media.paused.Load() }

// watch checks the viewer's access every 125 ms, takes control away from a
// viewer whose access no longer includes it, and lets go of input whenever
// control is not on.
func (v *viewerSession) watch() {
	defer v.wg.Done()
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		if v.gate.Snapshot().State != "allowed" || v.media.paused.Load() {
			v.release()
		}
		v.tell()
		select {
		case <-v.ctx.Done():
			return
		case <-v.nudge:
			continue
		case <-tick.C:
		}
		if !v.check(false) {
			return
		}
		if level := access.Level(v.level.Load()); level < access.Control {
			switch st := v.gate.Snapshot(); st.State {
			case "allowed", "pending", "paused":
				if v.gate.Revoke(st.Session, st.Request) == nil {
					v.srv.logf("control taken from %s: its access is now %s", v.a.label, level)
				}
			}
		}
	}
}

// tell tells the session's state as it is now.
func (v *viewerSession) tell() { v.srv.tell(v.a.id, v.state) }

func (v *viewerSession) state() string {
	switch {
	case v.ctx.Err() != nil:
		return "" // its end is told next
	case v.secure.Load():
		return StateSecureDesktop
	case v.gate.Snapshot().State == "allowed":
		return StateControlling
	case v.asking.Load():
		return StateAskingControl
	}
	return StateViewing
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
	v.release()
	v.tell()
}

// askLoop settles the viewer's control requests one at a time, the newest
// first.
func (v *viewerSession) askLoop() {
	defer v.wg.Done()
	for {
		select {
		case <-v.ctx.Done():
			return
		case st := <-v.requests:
			if !v.decide(st) {
				_ = v.gate.Decide(st.Session, st.Request, false) // fails for a request that is gone already
			}
			v.tell()
		}
	}
}

// decide asks about one control request, and reports whether it allowed it.
func (v *viewerSession) decide(st session.ControlStatus) bool {
	s, key := v.srv, v.a.key
	current := func() bool { return v.gate.Snapshot().Same(st) && v.mayControl() }
	if left := s.controlRest.left(key, s.now()); left > 0 {
		s.logf("control declined for %s: not asking about it for another %s", v.a.label, left.Round(time.Second))
		return false
	}
	if !current() || !s.waitQuestion(v.ctx.Done(), current) {
		return false
	}
	v.asking.Store(true)
	v.tell()
	s.logf("%s asks to control the mouse and keyboard", v.a.label)
	counts := s.ask(func() bool { return s.opts.Approver.AskControl(v.a.label, controlWait) }, controlWait, v.ctx.Done(), current)
	v.asking.Store(false)
	// The answer may have outlived the request, or a change of the viewer's
	// access. RevokeControl may come the moment control is given, and its no
	// then stands.
	if before := s.controlRest.last(key); counts && v.check(true) && v.mayControl() && v.gate.Decide(st.Session, st.Request, true) == nil {
		s.controlRest.clearedSince(key, before)
		s.logf("%s controls the mouse and keyboard", v.a.label)
		return true
	}
	if v.host.Err() == nil && v.media.failure() == nil {
		// Not when it is the host, or its screen, that ended the question.
		s.controlRest.declined(key, s.now())
	}
	s.logf("control not allowed for %s", v.a.label)
	return false
}

// paused and resumed hear of the secure desktop.
func (v *viewerSession) paused() {
	v.release()
	v.srv.logf("the secure desktop is in front: no pictures or input until it goes")
	v.secure.Store(true)
	v.tell()
}

func (v *viewerSession) resumed() {
	v.srv.logf("the secure desktop is gone: sharing again")
	v.srv.tell(v.a.id, func() string {
		v.secure.Store(false)
		if v.ctx.Err() != nil {
			return ""
		}
		return StateSharing
	})
	v.tell()
}
