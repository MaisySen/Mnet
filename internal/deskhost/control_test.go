package deskhost

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/cooldown"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/ffvideo"
	"fintex.au/mnet/internal/session"
)

var errSecureFake = errors.New("the secure desktop is in front")

func press(t *testing.T, vw *viewer, button string) {
	t.Helper()
	if err := vw.v.SendInput(session.InputEvent{Kind: "pointer", Action: "down", Button: button, X: 3, Y: 4}); err != nil {
		t.Fatal(err)
	}
}

func waitClosed(t *testing.T, vw *viewer, within time.Duration) {
	t.Helper()
	select {
	case <-vw.m.Closed():
	case <-time.After(within):
		t.Fatalf("the session still ran after %v", within)
	}
}

// waitServe waits for Serve to end by itself.
func (r *rig) waitServe(t *testing.T) error {
	t.Helper()
	select {
	case r.result = <-r.done:
		r.ended = true
	case <-time.After(5 * time.Second):
		t.Fatal("Serve went on")
	}
	return r.result
}

func (r *rig) refusedFor(t *testing.T, name, local, want string) {
	t.Helper()
	if reason := refusedReason(t, r.await(t, r.dial(name, local)).err); !strings.Contains(reason, want) {
		t.Fatalf("refused for %q, want %q", reason, want)
	}
}

func TestRefusedReleaseIsTriedUntilItWorks(t *testing.T) {
	leakCheck(t)
	peers := newPeers(viewerPeer(), secondPeer())
	ap := newApprover(t)
	inj := &fakeInjector{}
	r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, inj), nil)
	first := r.admit(t, "viewer", "127.0.0.1")
	r.grantControl(t, first)
	press(t, first, "left")
	waitFor(t, "held button", func() bool { return inj.holds() == 1 })
	inj.setRefuse(errors.New("refused: the secure desktop is in front"))
	first.m.Close()
	ap.waitState(t, StateEnded)

	// A new session's input waits until the earlier one's is let go.
	second := r.admit(t, "second", "127.0.0.2")
	r.grantControl(t, second)
	press(t, second, "right")
	time.Sleep(300 * time.Millisecond)
	if n := len(inj.got()); n != 1 {
		t.Fatalf("%d events injected while the earlier button could not be let go", n)
	}
	inj.setRefuse(nil)
	waitFor(t, "the earlier button to be let go", func() bool { return inj.holds() == 0 })
	press(t, second, "middle")
	waitFor(t, "the new session's button", func() bool { return inj.holds() == 1 })
	time.Sleep(600 * time.Millisecond)
	if inj.holds() != 1 {
		t.Fatal("the retry let go of the new session's button")
	}
}

func TestShutdownLetsGoOfWhatIsStillOwed(t *testing.T) {
	leakCheck(t)
	inj := &fakeInjector{}
	s := newServer(defaultOptions(newPeers(), newApprover(t), &fakeCapturer{}, inj))
	if err := inj.Inject(session.InputEvent{Kind: "button", Action: "down", Button: "left"}); err != nil {
		t.Fatal(err)
	}
	s.hands.dirty, s.hands.owed = true, true
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // over before the first retry is due
	if err := s.serve(ctx, ln); err != nil {
		t.Fatal(err)
	}
	if inj.holds() != 0 {
		t.Fatal("shutdown did not try again to let go")
	}
}

func TestEvidenceIsAsOldAsItsQuestion(t *testing.T) {
	leakCheck(t)
	peers, hang := newPeers(viewerPeer()), make(chan struct{})
	peers.hangOn(hang)
	s := newServer(defaultOptions(peers, newApprover(t), &fakeCapturer{}, &fakeInjector{}))
	time.AfterFunc(300*time.Millisecond, func() { close(hang) })
	asked := s.since()
	ev, err := s.evidence(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	if late := time.Duration(ev.at - asked); late > 150*time.Millisecond {
		t.Fatalf("evidence stamped %v after it was asked for", late)
	}
}

// ffmpeg's source has the start that ends with a session.
var _ contextStarter = (*ffvideo.Source)(nil)

// Starting video can take many seconds. It holds neither a button, nor the
// place, nor Serve once its viewer or the host is gone.
func TestInputLetGoWhileVideoStarts(t *testing.T) {
	for _, how := range []string{"viewer leaves", "context ends"} {
		t.Run(how, func(t *testing.T) {
			leakCheck(t)
			ap := newApprover(t)
			inj, video := &fakeInjector{}, &fakeVideo{block: make(chan struct{})}
			opts := defaultOptions(newPeers(viewerPeer()), ap, &fakeCapturer{}, inj)
			opts.Video = video
			r := startHost(t, opts, nil)
			block := video.block
			t.Cleanup(func() { close(block) })
			vw := r.admit(t, "viewer", "127.0.0.1", "h264")
			r.grantControl(t, vw)
			press(t, vw, "left")
			waitFor(t, "held button", func() bool { return inj.holds() == 1 })
			if how == "viewer leaves" {
				vw.m.Close()
			} else {
				r.cancel()
			}
			deadline := time.Now().Add(time.Second)
			for inj.holds() > 0 {
				if time.Now().After(deadline) {
					t.Fatal("the button stayed held while StartVideo ran")
				}
				time.Sleep(5 * time.Millisecond)
			}
			if how == "context ends" {
				r.returnsSoon(t)
				return
			}
			ap.endsSoon(t)
			video.set(func() { video.block = nil })
			nextUnit(t, r.admit(t, "viewer", "127.0.0.1", "h264"))
		})
	}
}

// endsSoon waits for a session to give its place back.
func (a *fakeApprover) endsSoon(t *testing.T) {
	t.Helper()
	began := time.Now()
	a.waitState(t, StateEnded)
	if took := time.Since(began); took > time.Second {
		t.Fatalf("the place was free after %v", took)
	}
}

// returnsSoon waits for Serve after its context ended.
func (r *rig) returnsSoon(t *testing.T) {
	t.Helper()
	select {
	case r.result = <-r.done:
		r.ended = true
	case <-time.After(time.Second):
		t.Fatal("Serve waited for the video to start")
	}
}

// The same while video starts again after the secure desktop.
func TestLeavingWhileVideoStartsAgain(t *testing.T) {
	for _, how := range []string{"viewer leaves", "context ends"} {
		t.Run(how, func(t *testing.T) {
			leakCheck(t)
			ap, cap, video := newApprover(t), &fakeCapturer{}, &fakeVideo{}
			opts := defaultOptions(newPeers(viewerPeer()), ap, cap, &fakeInjector{})
			opts.Video, opts.PauseErrors = video, []error{errSecureFake}
			r := startHost(t, opts, nil)
			vw := r.admit(t, "viewer", "127.0.0.1", "h264")
			nextUnit(t, vw)
			block := make(chan struct{})
			t.Cleanup(func() { close(block) })
			cap.setErr(errSecureFake)
			video.set(func() { video.err, video.block = errors.New("ffmpeg ended"), block })
			ap.waitState(t, StateSecureDesktop)
			time.Sleep(100 * time.Millisecond)
			video.set(func() { video.err, video.blocked = nil, false })
			cap.setErr(nil)
			waitFor(t, "the second start", func() (on bool) {
				video.set(func() { on = video.blocked })
				return
			})
			if how == "context ends" {
				r.cancel()
				r.returnsSoon(t)
				return
			}
			vw.m.Close()
			ap.endsSoon(t)
			video.set(func() { video.block = nil })
			nextUnit(t, r.admit(t, "viewer", "127.0.0.1", "h264"))
		})
	}
}

// A session that is over starts nothing, also when it was only waiting for
// the source: a start releases what a newer session runs.
func TestSessionThatIsOverStartsNoVideo(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	video := &fakeVideo{}
	_, _, err := newMedia(ctx, &fakeCapturer{}, video, &videoOwner{}, nil).screen().(session.VideoSource).StartVideo("h264", 1_000_000)
	if starts, _, _, _ := video.counts(); !errors.Is(err, errSessionOver) || starts != 0 {
		t.Fatalf("%d starts, %v", starts, err)
	}
}

func TestEncoderDyingOnSecureDesktop(t *testing.T) {
	start := func(t *testing.T) (*rig, *viewer, *fakeCapturer, *fakeVideo) {
		leakCheck(t)
		cap, video := &fakeCapturer{}, &fakeVideo{}
		opts := defaultOptions(newPeers(viewerPeer()), newApprover(t), cap, &fakeInjector{})
		opts.Video, opts.PauseErrors = video, []error{errSecureFake}
		r := startHost(t, opts, nil)
		vw := r.admit(t, "viewer", "127.0.0.1", "h264")
		nextUnit(t, vw)
		return r, vw, cap, video
	}
	die := errors.New("ffmpeg ended")

	t.Run("pauses and starts again", func(t *testing.T) {
		r, vw, cap, video := start(t)
		cap.setErr(errSecureFake)
		video.set(func() { video.err = die })
		r.ap.waitState(t, StateSecureDesktop)
		time.Sleep(600 * time.Millisecond)
		if !isOpen(vw.m) {
			t.Fatal("the session ended with the encoder")
		}
		drain(vw.video)
		video.set(func() { video.err = nil })
		cap.setErr(nil)
		r.ap.waitState(t, StateSharing)
		if u := nextUnit(t, vw); !u.Key {
			t.Fatal("video did not go on from a key")
		}
		vw.m.Close()
		r.ap.waitState(t, StateEnded)
		if starts, stops, _, _ := video.counts(); starts != 2 || stops != 2 {
			t.Fatalf("%d starts and %d stops, want two each", starts, stops)
		}
	})
	t.Run("another size after it", func(t *testing.T) {
		r, _, cap, video := start(t)
		cap.setErr(errSecureFake)
		video.set(func() { video.err = die })
		r.ap.waitState(t, StateSecureDesktop)
		time.Sleep(100 * time.Millisecond)
		video.set(func() { video.err, video.width = nil, 128 })
		cap.setErr(nil)
		if err := r.waitServe(t); err == nil {
			t.Fatal("Serve ended without saying the size changed")
		}
	})
	t.Run("screen changed size", func(t *testing.T) {
		r, _, cap, video := start(t)
		changed := errors.New("size changed")
		cap.setErr(changed)
		video.set(func() { video.err = die })
		if err := r.waitServe(t); !errors.Is(err, changed) {
			t.Fatalf("Serve returned %v", err)
		}
	})
	t.Run("encoder alone", func(t *testing.T) {
		r, vw, _, video := start(t)
		video.set(func() { video.err = die })
		waitClosed(t, vw, 5*time.Second)
		r.ap.waitState(t, StateEnded)
		video.set(func() { video.err = nil })
		nextUnit(t, r.admit(t, "viewer", "127.0.0.1", "h264"))
	})
}

func TestEachSessionGetsAFirstPicture(t *testing.T) {
	leakCheck(t)
	ap := newApprover(t)
	opts := defaultOptions(newPeers(viewerPeer()), ap, &fakeCapturer{still: true}, &fakeInjector{})
	opts.Video = &fakeVideo{}
	r := startHost(t, opts, nil)
	for _, codecs := range [][]string{nil, {"h264"}, nil} {
		vw := r.admit(t, "viewer", "127.0.0.1", codecs...)
		if codecs == nil {
			nextFrame(t, vw)
		} else {
			nextUnit(t, vw)
		}
		vw.m.Close()
		ap.waitState(t, StateEnded)
	}

	// A change that the probe of a video session used up is still told.
	m := newMedia(t.Context(), &fakeCapturer{still: true}, &fakeVideo{}, &videoOwner{}, nil)
	screen := m.screen()
	vs := screen.(session.VideoSource)
	if _, _, err := vs.StartVideo("h264", 1_000_000); err != nil {
		t.Fatal(err)
	}
	if _, err := vs.NextVideo(50 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := screen.Capture(); err != nil || !changed {
		t.Fatalf("changed %v, %v after the probe", changed, err)
	}
	if _, changed, _ := screen.Capture(); changed {
		t.Fatal("an unchanged screen was told as changed twice")
	}
}

func TestVideoThatFailsToStartGoesAsJPEG(t *testing.T) {
	leakCheck(t)
	opts := defaultOptions(newPeers(viewerPeer()), newApprover(t), &fakeCapturer{still: true}, &fakeInjector{})
	opts.Video = &fakeVideo{startErr: errors.New("no encoder")}
	r := startHost(t, opts, nil)
	vw := r.admit(t, "viewer", "127.0.0.1", "h264")
	nextFrame(t, vw)
	if geo := vw.v.Geometry(); geo == nil || geo.Codec != "jpeg" {
		t.Fatalf("screen opened as %+v", geo)
	}
}

func TestHangingPeersHoldNothingUp(t *testing.T) {
	setup := func(t *testing.T) (*rig, *peerList, *fakeInjector, *fakeClock, chan struct{}) {
		leakCheck(t)
		peers, inj, clock := newPeers(viewerPeer()), &fakeInjector{}, newClock()
		hang := make(chan struct{})
		r := startHost(t, defaultOptions(peers, newApprover(t), &fakeCapturer{}, inj), func(s *server) { s.timer = clock.timer })
		// Runs before the host is stopped by its own cleanup; a test that
		// checks the stop does it itself.
		t.Cleanup(func() { close(hang) })
		return r, peers, inj, clock, hang
	}
	stopsSoon := func(t *testing.T, r *rig, peers *peerList) {
		t.Helper()
		began := time.Now()
		if err := r.stop(); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took > 500*time.Millisecond {
			t.Fatalf("Serve took %v to return", took)
		}
		if n := peers.mostAtOnce(); n != 1 {
			t.Fatalf("%d calls to Peers at once", n)
		}
	}
	t.Run("at the hello", func(t *testing.T) {
		r, peers, _, _, hang := setup(t)
		peers.hangOn(hang)
		began := time.Now()
		refusedReason(t, r.await(t, r.dial("viewer", "127.0.0.1")).err)
		refusedReason(t, r.await(t, r.dial("viewer", "127.0.0.1")).err)
		if took := time.Since(began); took > 3*time.Second {
			t.Fatalf("two refusals took %v", took)
		}
		stopsSoon(t, r, peers)
	})
	t.Run("while asked, time up", func(t *testing.T) {
		r, peers, _, clock, hang := setup(t)
		c := r.dial("viewer", "127.0.0.1")
		r.ap.nextView(t)
		timer := clock.next(t)
		peers.hangOn(hang)
		time.Sleep(200 * time.Millisecond)
		timer.c <- time.Now()
		began := time.Now()
		refusedReason(t, r.await(t, c).err)
		if took := time.Since(began); took > 400*time.Millisecond {
			t.Fatalf("the end of the question waited %v for Peers", took)
		}
		stopsSoon(t, r, peers)
	})
	t.Run("while asked, stop", func(t *testing.T) {
		r, peers, _, _, hang := setup(t)
		c := r.dial("viewer", "127.0.0.1")
		r.ap.nextView(t)
		peers.hangOn(hang)
		time.Sleep(200 * time.Millisecond)
		stopsSoon(t, r, peers)
		r.await(t, c)
	})
	t.Run("in a session", func(t *testing.T) {
		r, peers, inj, _, hang := setup(t)
		vw := r.admit(t, "viewer", "127.0.0.1")
		r.grantControl(t, vw)
		press(t, vw, "left")
		waitFor(t, "held button", func() bool { return inj.holds() == 1 })
		peers.hangOn(hang)
		began := time.Now()
		waitClosed(t, vw, 2*time.Second)
		waitFor(t, "release", func() bool { return inj.holds() == 0 })
		r.ap.waitState(t, StateEnded)
		if took := time.Since(began); took > 2*time.Second {
			t.Fatalf("ending took %v", took)
		}
		stopsSoon(t, r, peers)
	})
}

func TestDeclinedPeerHasToWait(t *testing.T) {
	t.Run("viewing", func(t *testing.T) {
		leakCheck(t)
		ap, clock := newApprover(t), newClock()
		r := startHost(t, defaultOptions(newPeers(viewerPeer(), secondPeer()), ap, &fakeCapturer{}, &fakeInjector{}), func(s *server) { s.now = clock.now })
		for _, wait := range []time.Duration{5 * time.Second, 10 * time.Second} {
			c := r.dial("viewer", "127.0.0.1")
			ap.nextView(t)
			ap.viewYes <- false
			refusedReason(t, r.await(t, c).err)
			clock.advance(wait - time.Millisecond)
			r.refusedFor(t, "viewer", "127.0.0.1", "try again")
			ap.noQuestion(t, 50*time.Millisecond)
			clock.advance(time.Millisecond)
		}
		// A viewer that leaves while it is asked about has to wait as well.
		conn, err := net.Dial("tcp4", r.addr)
		if err != nil {
			t.Fatal(err)
		}
		go session.DialHello(conn, "viewer", nil, session.Hello{})
		ap.nextView(t)
		conn.Close()
		ap.waitState(t, StateEnded)
		ap.viewYes <- false // the dialog closes
		waitFor(t, "the slot", func() bool { r.srv.tellMu.Lock(); defer r.srv.tellMu.Unlock(); return r.srv.slot == 0 })
		r.refusedFor(t, "viewer", "127.0.0.1", "try again")
		// Another viewer does not, and a yes clears it.
		r.admit(t, "second", "127.0.0.2").m.Close()
		ap.waitState(t, StateEnded)
		clock.advance(20 * time.Second)
		r.admit(t, "viewer", "127.0.0.1").m.Close()
		ap.waitState(t, StateEnded)
		r.admit(t, "viewer", "127.0.0.1")
	})
	t.Run("control", func(t *testing.T) {
		leakCheck(t)
		ap, clock := newApprover(t), newClock()
		r := startHost(t, defaultOptions(newPeers(viewerPeer()), ap, &fakeCapturer{}, &fakeInjector{}), func(s *server) { s.now = clock.now })
		vw := r.admit(t, "viewer", "127.0.0.1")
		waitControlState(t, vw, "available")
		for i := range 20 {
			if err := vw.ctl.Request(); err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				ap.nextControl(t)
				ap.controlYes <- false
			}
			waitControlState(t, vw, "declined")
		}
		ap.noQuestion(t, 50*time.Millisecond)
		clock.advance(5 * time.Second)
		r.grantControl(t, vw)
	})
	t.Run("doubling and bound", func(t *testing.T) {
		c := &cooldown.Cooldown{}
		now, wants := time.Duration(0), []time.Duration{5, 10, 20, 40, 80, 160, 300, 300}
		for _, want := range wants {
			c.Declined("a", now)
			if got := c.Left("a", now); got != want*time.Second {
				t.Fatalf("rest %v, want %v s", got, want)
			}
			now += want * time.Second
		}
		if c.Left("a", now) != 0 {
			t.Fatal("rest did not end")
		}
		c.Cleared("a")
		c.Declined("a", now)
		if got := c.Left("a", now); got != 5*time.Second {
			t.Fatalf("rest %v after a yes", got)
		}
		for i := range 5 * cooldown.MaxResting {
			c.Declined(fmt.Sprint(i), now+time.Duration(i))
		}
		if c.Len() > cooldown.MaxResting {
			t.Fatalf("%d remembered", c.Len())
		}
	})
}

func TestLocalControls(t *testing.T) {
	leakCheck(t)
	ap, clock, inj := newApprover(t), newClock(), &fakeInjector{}
	started := make(chan Session, 4)
	opts := defaultOptions(newPeers(viewerPeer()), ap, &fakeCapturer{}, inj)
	opts.Started = func(s Session) { started <- s }
	r := startHost(t, opts, func(s *server) { s.now = clock.now })
	vw := r.admit(t, "viewer", "127.0.0.1")
	var first Session
	select {
	case first = <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("Started was not called")
	}
	r.grantControl(t, vw)
	press(t, vw, "left")
	waitFor(t, "held button", func() bool { return inj.holds() == 1 })
	bound := vw.ctl.Snapshot()
	first.RevokeControl()
	if inj.holds() != 0 {
		t.Fatal("RevokeControl returned with a button held")
	}
	first.RevokeControl()
	sendRaw(t, vw, session.InputEvent{ControlSession: bound.Session, ControlRequest: bound.Request, Kind: "pointer", Action: "down", Button: "right"})
	waitControlState(t, vw, "revoked")
	waitFor(t, "viewing told", func() bool { return ap.lastTold() == StateViewing })
	drain(vw.frames)
	nextFrame(t, vw)
	if len(inj.got()) != 1 {
		t.Fatal("input after RevokeControl")
	}
	// At once, a new request is declined unasked; after the rest it is asked.
	if err := vw.ctl.Request(); err != nil {
		t.Fatal(err)
	}
	waitControlState(t, vw, "declined")
	ap.noQuestion(t, 50*time.Millisecond)
	clock.advance(5 * time.Second)
	r.grantControl(t, vw)
	press(t, vw, "left")
	waitFor(t, "held button", func() bool { return inj.holds() == 1 })
	first.End()
	if inj.holds() != 0 {
		t.Fatal("End returned with a button held")
	}
	waitClosed(t, vw, 2*time.Second)
	ap.waitState(t, StateEnded)

	// Used late, the controls of a session that is over touch nothing.
	clock.advance(5 * time.Second)
	next := r.admit(t, "viewer", "127.0.0.1")
	second := <-started
	r.grantControl(t, next)
	press(t, next, "left")
	waitFor(t, "held button", func() bool { return inj.holds() == 1 })
	first.End()
	first.RevokeControl()
	time.Sleep(200 * time.Millisecond)
	if inj.holds() != 1 || !isOpen(next.m) {
		t.Fatal("an old session's controls reached the new one")
	}
	select {
	case <-started:
		t.Fatal("Started was called twice for a session")
	default:
	}
	// From many goroutines, and from Tell, which holds the host's own lock.
	for range 8 {
		go second.RevokeControl()
		go second.End()
	}
	waitClosed(t, next, 2*time.Second)
	ap.waitState(t, StateEnded)
}

func TestLocalControlsFromTell(t *testing.T) {
	leakCheck(t)
	ap := newApprover(t)
	var cur atomic.Value
	ap.onTell = func(state string) {
		if state == StateControlling {
			cur.Load().(Session).RevokeControl()
			cur.Load().(Session).End()
		}
	}
	opts := defaultOptions(newPeers(viewerPeer()), ap, &fakeCapturer{}, &fakeInjector{})
	opts.Started = func(s Session) { cur.Store(s) }
	r := startHost(t, opts, nil)
	vw := r.admit(t, "viewer", "127.0.0.1")
	waitFor(t, "Started", func() bool { return cur.Load() != nil })
	waitControlState(t, vw, "available")
	vw.ctl.Request()
	ap.nextControl(t)
	ap.controlYes <- true
	waitClosed(t, vw, 2*time.Second)
	ap.waitState(t, StateEnded)
}

func TestSilentServerEndsWorkspaceSession(t *testing.T) {
	t.Run("nobody can say", func(t *testing.T) {
		leakCheck(t)
		opts := defaultOptions(newPeers(workspacePeer("control")), newApprover(t), &fakeCapturer{}, &fakeInjector{})
		opts.ConfirmedFor = nil
		r := startHost(t, opts, nil)
		r.refusedFor(t, "viewer", "127.0.0.1", "cannot confirm")
		r.ap.noQuestion(t, 50*time.Millisecond)
	})
	for _, workspace := range []bool{true, false} {
		t.Run(fmt.Sprint("workspace ", workspace), func(t *testing.T) {
			leakCheck(t)
			clock := newClock()
			var silent atomic.Int64
			peer := viewerPeer()
			if workspace {
				peer = workspacePeer("control")
			}
			opts := defaultOptions(newPeers(peer), newApprover(t), &fakeCapturer{}, &fakeInjector{})
			opts.ConfirmedFor = func() time.Duration { return time.Duration(silent.Load()) }
			r := startHost(t, opts, func(s *server) { s.now = clock.now })
			silent.Store(int64(24 * time.Hour)) // the admission counts, though the server is long silent
			vw := r.admit(t, "viewer", "127.0.0.1")
			clock.advance(10*time.Minute - time.Second)
			time.Sleep(300 * time.Millisecond)
			if !isOpen(vw.m) {
				t.Fatal("ended before the limit")
			}
			silent.Store(int64(time.Minute)) // an answer
			time.Sleep(300 * time.Millisecond)
			clock.advance(9 * time.Minute)
			time.Sleep(300 * time.Millisecond)
			if !isOpen(vw.m) {
				t.Fatal("ended though the server had answered")
			}
			silent.Store(int64(10 * time.Minute))
			time.Sleep(300 * time.Millisecond)
			clock.advance(10 * time.Second) // the moment daemon.Trusted gives too
			if workspace {
				waitClosed(t, vw, 2*time.Second)
				return
			}
			time.Sleep(300 * time.Millisecond)
			if !isOpen(vw.m) {
				t.Fatal("a peer of no workspace was held to the workspace rule")
			}
		})
	}
}

func TestScreenRateLimitsVideo(t *testing.T) {
	for _, tc := range []struct {
		name string
		rate func(net.Addr) func() int
		want func(int) bool
	}{
		{"none given: as relayed", nil, func(b int) bool { return b > 0 && b < session.RelayedScreenBytesPerSecond*8 }},
		{"direct", func(from net.Addr) func() int {
			if from.(*net.TCPAddr).IP.String() != "127.0.0.1" {
				panic("asked about another address")
			}
			return func() int { return 0 }
		}, func(b int) bool { return b > session.RelayedScreenBytesPerSecond*8 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			leakCheck(t)
			video := &fakeVideo{}
			opts := defaultOptions(newPeers(viewerPeer()), newApprover(t), &fakeCapturer{}, &fakeInjector{})
			opts.Video, opts.ScreenRate = video, tc.rate
			r := startHost(t, opts, nil)
			nextUnit(t, r.admit(t, "viewer", "127.0.0.1", "h264"))
			var b int
			video.set(func() { b = video.bitrates[0] })
			if !tc.want(b) {
				t.Fatalf("video started at %d bits a second", b)
			}
		})
	}
}

func TestControlAnswerCountsAgainstCurrentAccess(t *testing.T) {
	leakCheck(t)
	peers, ap, inj := newPeers(workspacePeer("control")), newApprover(t), &fakeInjector{}
	ap.beforeControlAnswer = func() { peers.set(workspacePeer("view")) }
	r := startHost(t, defaultOptions(peers, ap, &fakeCapturer{}, inj), nil)
	vw := r.admit(t, "viewer", "127.0.0.1")
	waitControlState(t, vw, "available")
	vw.ctl.Request()
	ap.nextControl(t)
	ap.controlYes <- true
	waitFor(t, "a no", func() bool { s := vw.ctl.Snapshot().State; return s == "declined" || s == "revoked" })
	if ap.count(StateControlling) != 0 {
		t.Fatal("control was given to a viewer whose access had gone")
	}
}

func TestControlApprovalTimesOutAt30s(t *testing.T) {
	leakCheck(t)
	ap, clock := newApprover(t), newClock()
	r := startHost(t, defaultOptions(newPeers(viewerPeer()), ap, &fakeCapturer{}, &fakeInjector{}), func(s *server) { s.timer = clock.timer })
	vw := r.admit(t, "viewer", "127.0.0.1")
	clock.next(t)
	waitControlState(t, vw, "available")
	vw.ctl.Request()
	ap.nextControl(t)
	timer := clock.next(t)
	if timer.d != 30*time.Second {
		t.Fatalf("waits %v, want 30s", timer.d)
	}
	timer.c <- time.Now()
	waitControlState(t, vw, "declined")
	ap.controlYes <- true // too late
	time.Sleep(100 * time.Millisecond)
	if ap.count(StateControlling) != 0 || !isOpen(vw.m) {
		t.Fatal("a late yes counted, or viewing ended")
	}
}

func TestLastStateToldIsTheTrueOne(t *testing.T) {
	leakCheck(t)
	ap := newApprover(t)
	r := startHost(t, defaultOptions(newPeers(viewerPeer()), ap, &fakeCapturer{}, &fakeInjector{}), nil)
	vw := r.admit(t, "viewer", "127.0.0.1")
	waitControlState(t, vw, "available")
	for i := range 40 {
		if err := vw.ctl.Request(); err != nil {
			t.Fatal(err)
		}
		ap.nextControl(t)
		ap.controlYes <- true
		waitControlState(t, vw, "allowed")
		if err := vw.ctl.Withdraw(); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the host to hear of it", func() bool { return ap.lastTold() == StateViewing })
		time.Sleep(3 * time.Millisecond)
		if s := ap.lastTold(); s != StateViewing {
			t.Fatalf("round %d: told %q last", i, s)
		}
	}
}

// refusingInjector refuses ups while told to, and has no ReleaseAll.
type refusingInjector struct {
	plainInjector
	refuse atomic.Bool
}

func (i *refusingInjector) Inject(ev session.InputEvent) error {
	if ev.Action == "up" && i.refuse.Load() {
		return errors.New("refused")
	}
	return i.record(ev)
}

func TestInjectorWithoutReleaseAll(t *testing.T) {
	leakCheck(t)
	ap, inj := newApprover(t), &refusingInjector{}
	r := startHost(t, defaultOptions(newPeers(viewerPeer()), ap, &fakeCapturer{}, inj), nil)
	vw := r.admit(t, "viewer", "127.0.0.1")
	r.grantControl(t, vw)
	for i := range maxHeld + 8 {
		vw.v.SendInput(session.InputEvent{Kind: "key", Action: "down", Text: fmt.Sprint(i)})
	}
	vw.v.SendInput(session.InputEvent{Kind: "key", Text: "end"})
	waitFor(t, "input", func() bool { g := inj.got(); return len(g) > 0 && g[len(g)-1].Text == "end" })
	if n := len(inj.got()); n != maxHeld+1 {
		t.Fatalf("%d events injected, want %d held and one typed", n, maxHeld)
	}
	inj.refuse.Store(true)
	vw.m.Close()
	ap.waitState(t, StateEnded)
	inj.refuse.Store(false)
	waitFor(t, "the refused ups", func() bool { return len(inj.got()) == 2*maxHeld+1 })
}

// Every call to Peers has the whole second, also one that has to wait for the
// call before it, and no answer is older than that when it is used.
func TestEachCallToPeersHasItsOwnSecond(t *testing.T) {
	leakCheck(t)
	opts := defaultOptions(newPeers(), newApprover(t), &fakeCapturer{}, &fakeInjector{})
	var took atomic.Int64
	took.Store(int64(700 * time.Millisecond))
	opts.Peers = func() ([]daemon.SessionPeer, error) {
		time.Sleep(time.Duration(took.Load()))
		return []daemon.SessionPeer{viewerPeer()}, nil
	}
	s := newServer(opts)
	first := make(chan error, 1)
	go func() {
		_, err := s.evidence(t.Context(), false)
		first <- err
	}()
	waitFor(t, "the first call", func() bool {
		s.source.mu.Lock()
		defer s.source.mu.Unlock()
		return s.source.running != nil
	})
	began := s.since()
	ev, err := s.evidence(t.Context(), true)
	if err != nil {
		t.Fatalf("a fresh check beside a running one: %v", err)
	}
	if ev.at < began {
		t.Fatal("fresh evidence was asked for before the check began")
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}

	// Who joins a call late does not take its answer for a fresh one.
	took.Store(int64(1300 * time.Millisecond))
	go func() {
		_, err := s.evidence(t.Context(), false)
		first <- err
	}()
	time.Sleep(600 * time.Millisecond)
	joined := time.Now()
	if ev, err := s.evidence(t.Context(), false); err == nil {
		t.Fatalf("trusted evidence %v old", time.Duration(s.since()-ev.at))
	}
	if took := time.Since(joined); took > 550*time.Millisecond {
		t.Fatalf("waited %v more for a call that had 400ms left", took)
	}
	if err := <-first; !errors.Is(err, errNoEvidence) {
		t.Fatalf("a call that took too long gave %v", err)
	}
	waitFor(t, "the last call to end", func() bool {
		s.source.mu.Lock()
		defer s.source.mu.Unlock()
		return s.source.running == nil
	})
}

// A yes to a request that was gone by then is no yes: what kept the viewer
// waiting before goes on doubling.
func TestYesToARequestThatIsGoneIsADecline(t *testing.T) {
	leakCheck(t)
	ap, clock := newApprover(t), newClock()
	sessions := make(chan Session, 1)
	opts := defaultOptions(newPeers(viewerPeer()), ap, &fakeCapturer{}, &fakeInjector{})
	opts.Started = func(s Session) { sessions <- s }
	r := startHost(t, opts, func(s *server) { s.now = clock.now })
	vw := r.admit(t, "viewer", "127.0.0.1")
	host := <-sessions
	waitControlState(t, vw, "available")
	left := func() time.Duration { return r.srv.controlRest.Left(viewerKey, clock.now()) }
	ask := func() {
		t.Helper()
		if err := vw.ctl.Request(); err != nil {
			t.Fatal(err)
		}
		ap.nextControl(t)
	}
	ask()
	ap.controlYes <- false
	waitControlState(t, vw, "declined")
	clock.advance(5 * time.Second)
	for i, gone := range []func(){host.RevokeControl, func() { vw.ctl.Withdraw() }} {
		want := []time.Duration{10 * time.Second, 20 * time.Second}[i]
		ap.beforeControlAnswer = func() {
			gone()
			waitFor(t, "the request to go", func() bool { return host.(*viewerSession).gate.Snapshot().State != "pending" })
		}
		ask()
		ap.controlYes <- true
		waitFor(t, "a rest", func() bool { return left() > 0 })
		if got := left(); got != want {
			t.Fatalf("round %d: rests %v, want %v", i, got, want)
		}
		clock.advance(want)
	}
	// One that counts clears it.
	ap.beforeControlAnswer = nil
	ask()
	ap.controlYes <- true
	waitControlState(t, vw, "allowed")
	waitFor(t, "the clean slate", func() bool { return r.srv.controlRest.Last(viewerKey) == cooldown.Rest{} })
}

// Control taken back in the moment after it was given still makes the viewer
// wait: the yes does not clear a no that came after it.
func TestYesDoesNotClearALaterNo(t *testing.T) {
	c := &cooldown.Cooldown{}
	c.Declined("a", 0)
	before := c.Last("a")
	c.Declined("a", 5*time.Second)
	c.ClearedSince("a", before)
	if got := c.Left("a", 5*time.Second); got != 10*time.Second {
		t.Fatalf("rests %v, want 10s", got)
	}
	c.ClearedSince("a", c.Last("a"))
	if got := c.Left("a", 5*time.Second); got != 0 {
		t.Fatalf("rests %v after a yes", got)
	}
}

func TestEndedViewerHasToWait(t *testing.T) {
	leakCheck(t)
	ap, clock := newApprover(t), newClock()
	sessions := make(chan Session, 4)
	opts := defaultOptions(newPeers(viewerPeer()), ap, &fakeCapturer{}, &fakeInjector{})
	opts.Started = func(s Session) { sessions <- s }
	r := startHost(t, opts, func(s *server) { s.now = clock.now })
	vw := r.admit(t, "viewer", "127.0.0.1")
	host := <-sessions
	for range 3 {
		host.End() // counts once
	}
	waitClosed(t, vw, 2*time.Second)
	ap.waitState(t, StateEnded)
	r.refusedFor(t, "viewer", "127.0.0.1", "try again")
	ap.noQuestion(t, 50*time.Millisecond)
	clock.advance(5 * time.Second)

	// The controls of a session that ended by itself note nothing.
	next := r.admit(t, "viewer", "127.0.0.1")
	host = <-sessions
	next.m.Close()
	ap.waitState(t, StateEnded)
	host.End()
	r.admit(t, "viewer", "127.0.0.1")
}

// The secure desktop comes a second time before the encoder that was started
// after the first has given its key, and ends that encoder too.
func TestSecondSecureDesktopBeforeTheFirstKey(t *testing.T) {
	cap, video := &fakeCapturer{}, &fakeVideo{}
	m := newMedia(t.Context(), cap, video, &videoOwner{}, []error{errSecureFake})
	vs := m.screen().(session.VideoSource)
	if _, _, err := vs.StartVideo("h264", 1_000_000); err != nil {
		t.Fatal(err)
	}
	next := func(what string) session.VideoUnit {
		t.Helper()
		u, err := vs.NextVideo(20 * time.Millisecond)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return u
	}
	next("the start")
	die := errors.New("ffmpeg ended")
	cap.setErr(errSecureFake)
	video.set(func() { video.err = die })
	next("the first time in front")
	cap.setErr(nil)
	video.set(func() { video.err = nil })
	m.probedAt = time.Time{}
	video.set(func() { video.noKey = true })
	next("the restart, no key yet")
	if !m.needKey || !m.again {
		t.Fatal("the encoder was not started again")
	}
	cap.setErr(errSecureFake)
	m.probedAt = time.Time{}
	next("the second time in front")
	cap.setErr(nil)
	m.probedAt = time.Time{}
	video.set(func() { video.err = die })
	next("the encoder's end, seen after the pause")
	if starts, _, _, _ := video.counts(); starts != 3 {
		t.Fatalf("%d starts, want 3", starts)
	}
}

func TestListeningIsToldOnce(t *testing.T) {
	leakCheck(t)
	var told atomic.Int32
	opts := defaultOptions(newPeers(viewerPeer()), newApprover(t), &fakeCapturer{}, &fakeInjector{})
	opts.Listening = func() { told.Add(1) }
	r := startHost(t, opts, nil)
	waitFor(t, "Listening", func() bool { return told.Load() == 1 })
	r.admit(t, "viewer", "127.0.0.1")
	if err := r.stop(); err != nil || told.Load() != 1 {
		t.Fatalf("told %d times, %v", told.Load(), err)
	}
}

// A no goes on counting when the host starts again, as after a screen change.
func TestWaitsOutliveARestart(t *testing.T) {
	leakCheck(t)
	clock, rests := newClock(), NewRests()
	start := func(cap *fakeCapturer) *rig {
		opts := defaultOptions(newPeers(viewerPeer()), newApprover(t), cap, &fakeInjector{})
		opts.Rests = rests
		return startHost(t, opts, func(s *server) { s.now = clock.now })
	}
	cap := &fakeCapturer{}
	r := start(cap)
	vw := r.admit(t, "viewer", "127.0.0.1")
	waitControlState(t, vw, "available")
	vw.ctl.Request()
	r.ap.nextControl(t)
	r.ap.controlYes <- false
	waitControlState(t, vw, "declined")
	vw.m.Close()
	r.ap.waitState(t, StateEnded)
	c := r.dial("viewer", "127.0.0.1")
	r.ap.nextView(t)
	r.ap.viewYes <- false
	refusedReason(t, r.await(t, c).err)
	r.stop()

	r = start(&fakeCapturer{})
	r.refusedFor(t, "viewer", "127.0.0.1", "try again")
	r.ap.noQuestion(t, 50*time.Millisecond)
	if left := rests.control.Left(viewerKey, clock.now()); left != 5*time.Second {
		t.Fatalf("the wait for control is %v", left)
	}
	clock.advance(5 * time.Second)
	r.admit(t, "viewer", "127.0.0.1")
}

// The host stopping, or its screen failing, while a question is open is not
// the viewer's doing: nothing outlives it.
func TestInterruptedQuestionIsNoRefusal(t *testing.T) {
	for _, how := range []string{"view", "control", "control, screen gone"} {
		t.Run(how, func(t *testing.T) {
			leakCheck(t)
			rests, cap := NewRests(), &fakeCapturer{}
			opts := defaultOptions(newPeers(viewerPeer()), newApprover(t), cap, &fakeInjector{})
			opts.Rests = rests
			r := startHost(t, opts, nil)
			if how == "view" {
				c := r.dial("viewer", "127.0.0.1")
				r.ap.nextView(t)
				r.stop()
				r.await(t, c)
			} else {
				vw := r.admit(t, "viewer", "127.0.0.1")
				waitControlState(t, vw, "available")
				vw.ctl.Request()
				r.ap.nextControl(t)
				if how == "control" {
					r.stop()
				} else {
					cap.setErr(errors.New("size changed"))
					r.waitServe(t)
				}
			}
			for name, c := range map[string]*cooldown.Cooldown{"view": rests.view, "control": rests.control} {
				if got := c.Last(viewerKey); got != (cooldown.Rest{}) {
					t.Errorf("%s: has to wait %v", name, got.Wait)
				}
			}
		})
	}
}

// A yes to a viewer whose access went while it was asked about lets nobody
// in, so it does not end the waits either.
func TestViewYesClearsOnlyWhenItCounts(t *testing.T) {
	leakCheck(t)
	peers, ap, clock, rests := newPeers(workspacePeer("control")), newApprover(t), newClock(), NewRests()
	opts := defaultOptions(peers, ap, &fakeCapturer{}, &fakeInjector{})
	opts.Rests = rests
	r := startHost(t, opts, func(s *server) { s.now = clock.now })
	ask := func(yes bool) {
		t.Helper()
		c := r.dial("viewer", "127.0.0.1")
		ap.nextView(t)
		ap.viewYes <- yes
		refusedReason(t, r.await(t, c).err)
	}
	ask(false)
	clock.advance(5 * time.Second)
	ap.beforeViewAnswer = func() { peers.set(workspacePeer("see")) }
	ask(true)
	if got := rests.view.Last(viewerKey).Wait; got != 10*time.Second {
		t.Fatalf("a yes that let nobody in leaves a wait of %v, want 10s", got)
	}
	ap.beforeViewAnswer = nil
	peers.set(workspacePeer("control"))
	clock.advance(10 * time.Second)
	r.admit(t, "viewer", "127.0.0.1")
	if got := rests.view.Last(viewerKey); got != (cooldown.Rest{}) {
		t.Fatalf("a yes that counted leaves a wait of %v", got.Wait)
	}
}

// slowCapturer takes a picture as slowly as a large screen does, and can say
// without one what stands in the way.
type slowCapturer struct {
	fakeCapturer
	takes time.Duration
	looks atomic.Int32
}

func (c *slowCapturer) Capture() ([]byte, bool, error) {
	time.Sleep(c.takes)
	return c.fakeCapturer.Capture()
}

func (c *slowCapturer) Look() error {
	c.looks.Add(1)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Looking for the secure desktop must not hold the video up: a picture taken
// for that alone would stop it for as long as the picture takes.
func TestLookingForTheSecureDesktopMakesNoGap(t *testing.T) {
	leakCheck(t)
	cap := &slowCapturer{takes: 300 * time.Millisecond}
	m := newMedia(t.Context(), cap, &fakeVideo{}, &videoOwner{}, []error{errSecureFake})
	vs := m.screen().(session.VideoSource)
	if _, _, err := vs.StartVideo("h264", 1_000_000); err != nil {
		t.Fatal(err)
	}
	defer vs.StopVideo()
	units, gap := 0, time.Duration(0)
	for last, end := time.Now(), time.Now().Add(2500*time.Millisecond); time.Now().Before(end); {
		u, err := vs.NextVideo(100 * time.Millisecond)
		if err != nil || len(u.Data) == 0 {
			t.Fatalf("unit %d: %+v, %v", units, u, err)
		}
		units++
		gap, last = max(gap, time.Since(last)), time.Now()
	}
	t.Logf("%d units, the longest gap %v", units, gap)
	if n := cap.captures(); n != 0 {
		t.Errorf("%d pictures taken while video went", n)
	}
	if n := cap.looks.Load(); n < 2 || n > 4 {
		t.Errorf("looked at the desktop %d times in 2.5 s, want about once a second", n)
	}
	if gap >= cap.takes {
		t.Errorf("a gap of %v in the video", gap)
	}
}

// What a look finds counts as what a capture finds.
func TestLookPausesAndEndsVideo(t *testing.T) {
	leakCheck(t)
	cap, video := &slowCapturer{}, &fakeVideo{}
	opts := defaultOptions(newPeers(viewerPeer()), newApprover(t), nil, &fakeInjector{})
	opts.Capturer, opts.Video, opts.PauseErrors = cap, video, []error{errSecureFake}
	r := startHost(t, opts, nil)
	vw := r.admit(t, "viewer", "127.0.0.1", "h264")
	nextUnit(t, vw)

	cap.setErr(fmt.Errorf("look: %w", errSecureFake))
	r.ap.waitState(t, StateSecureDesktop)
	time.Sleep(150 * time.Millisecond)
	drain(vw.video)
	select {
	case u := <-vw.video:
		t.Fatalf("video came during the secure desktop: %+v", u)
	case <-time.After(400 * time.Millisecond):
	}
	cap.setErr(nil)
	r.ap.waitState(t, StateSharing)
	if u := nextUnit(t, vw); !u.Key {
		t.Fatal("video after the secure desktop did not begin with a key")
	}
	if n := cap.captures(); n != 0 {
		t.Fatalf("%d pictures taken while video went", n)
	}

	changed := errors.New("size changed")
	cap.setErr(changed)
	if err := r.waitServe(t); !errors.Is(err, changed) {
		t.Fatalf("Serve returned %v", err)
	}
}

// A daemon that does not answer once has not said no: the session goes on by
// the last good evidence, for as long as that counts and no longer.
func TestMissedAnswerIsNoRefusal(t *testing.T) {
	missed := fmt.Errorf("%w: busy", ErrNoAnswer)
	start := func(t *testing.T) (*rig, *peerList, *viewer, *fakeInjector) {
		leakCheck(t)
		peers, inj := newPeers(viewerPeer()), &fakeInjector{}
		r := startHost(t, defaultOptions(peers, newApprover(t), &fakeCapturer{}, inj), nil)
		vw := r.admit(t, "viewer", "127.0.0.1")
		r.grantControl(t, vw)
		press(t, vw, "left")
		waitFor(t, "held button", func() bool { return inj.holds() == 1 })
		return r, peers, vw, inj
	}
	t.Run("answers again", func(t *testing.T) {
		r, peers, vw, inj := start(t)
		for range 3 {
			peers.fail(missed)
			time.Sleep(400 * time.Millisecond)
			peers.fail(nil)
			time.Sleep(400 * time.Millisecond)
		}
		if !isOpen(vw.m) || inj.holds() != 1 || r.ap.count(StateEnded) != 0 {
			t.Fatalf("open %v, %d held, told %v", isOpen(vw.m), inj.holds(), r.ap.toldStates())
		}
		drain(vw.frames)
		nextFrame(t, vw)
	})
	t.Run("stays silent", func(t *testing.T) {
		r, peers, vw, inj := start(t)
		peers.fail(missed)
		began := time.Now()
		waitClosed(t, vw, 3*time.Second)
		took := time.Since(began)
		t.Logf("ended %v after the last answer", took)
		if took < staleAfter-2*checkEvery || took > 2*staleAfter {
			t.Errorf("ended after %v, want about %v", took, staleAfter)
		}
		waitFor(t, "release", func() bool { return inj.holds() == 0 })
		r.ap.waitState(t, StateEnded)
	})
	t.Run("an error that is an answer", func(t *testing.T) {
		_, peers, vw, _ := start(t)
		peers.fail(errors.New("credential refused"))
		began := time.Now()
		waitClosed(t, vw, 3*time.Second)
		if took := time.Since(began); took > staleAfter-checkEvery {
			t.Errorf("went on for %v after a refusal", took)
		}
	})
	t.Run("a no after it", func(t *testing.T) {
		_, peers, vw, _ := start(t)
		peers.fail(missed)
		time.Sleep(300 * time.Millisecond)
		if !isOpen(vw.m) {
			t.Fatal("a missed answer ended the session")
		}
		peers.set()
		peers.fail(nil)
		began := time.Now()
		waitClosed(t, vw, 3*time.Second)
		if took := time.Since(began); took > staleAfter-checkEvery {
			t.Errorf("went on for %v after the no", took)
		}
	})
	t.Run("while asked", func(t *testing.T) {
		leakCheck(t)
		peers := newPeers(viewerPeer())
		r := startHost(t, defaultOptions(peers, newApprover(t), &fakeCapturer{}, &fakeInjector{}), nil)
		c := r.dial("viewer", "127.0.0.1")
		r.ap.nextView(t)
		peers.fail(missed)
		time.Sleep(400 * time.Millisecond)
		peers.fail(nil)
		time.Sleep(400 * time.Millisecond)
		// And once more just as the person answers.
		peers.fail(missed)
		time.AfterFunc(300*time.Millisecond, func() { peers.fail(nil) })
		r.ap.viewYes <- true
		if d := r.await(t, c); d.err != nil {
			t.Fatal(d.err)
		}
	})
	t.Run("while asked, for too long", func(t *testing.T) {
		leakCheck(t)
		peers := newPeers(viewerPeer())
		r := startHost(t, defaultOptions(peers, newApprover(t), &fakeCapturer{}, &fakeInjector{}), nil)
		c := r.dial("viewer", "127.0.0.1")
		r.ap.nextView(t)
		peers.fail(missed)
		began := time.Now()
		refusedReason(t, r.await(t, c).err)
		if took := time.Since(began); took > 2*staleAfter {
			t.Errorf("the question stood for %v without evidence", took)
		}
	})
}
