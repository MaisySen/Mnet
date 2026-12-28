package mobile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/cooldown"
	"fintex.au/mnet/internal/session"
)

// aheadBy moves the time sessions are measured by.
func aheadBy(t *testing.T) func(time.Duration) {
	t.Helper()
	var ahead atomic.Int64
	t.Cleanup(func() { bootclock.Skip(-time.Duration(ahead.Load())) })
	return func(d time.Duration) { ahead.Add(int64(d)); bootclock.Skip(d) }
}

func (a *hostApp) told() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.events...)
}

// kinds is what the app was told, in order, without the details.
func (a *hostApp) kinds() string {
	var out []string
	for _, e := range a.told() {
		out = append(out, strings.SplitN(e, " ", 2)[0])
	}
	return strings.Join(out, " ")
}

func (r *workspaceRig) told(want string) {
	r.t.Helper()
	r.eventually(fmt.Sprintf("the app is told %q, not %q", r.app.kinds(), want), 5*time.Second, func() bool { return r.app.kinds() == want })
}

func (r *workspaceRig) from(n *rigNode, hello session.Hello) (*SessionViewer, *viewerApp, error) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := n.net.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(r.host.ip, SessionPort))
	if err != nil {
		return nil, nil, err
	}
	app := newViewerApp()
	app.codecs = r.codecs
	v, err := n.connectAuthorizedSessionHello(conn, n.d.Status().NodeName, app, 15*time.Second, n.d.SessionPeers, app, hello)
	if err == nil {
		r.t.Cleanup(func() { v.mux.Close() })
	}
	return v, app, err
}

func (r *workspaceRig) back(ticket string) (*SessionViewer, *viewerApp, error) {
	r.t.Helper()
	return r.from(r.viewer, session.Hello{Resume: ticket})
}

// refused checks that ticket opens nothing and that nobody was asked.
func (r *workspaceRig) refused(what, ticket string) {
	r.t.Helper()
	asked := r.app.count(&r.app.asked)
	if _, _, err := r.back(ticket); !errors.Is(err, errSessionEnded) {
		r.t.Fatalf("%s: %v, want %v", what, err, errSessionEnded)
	}
	if n := r.app.count(&r.app.asked); n != asked {
		r.t.Fatalf("%s: someone was asked", what)
	}
}

// admitted is a viewer someone at the host let in, with control when asked.
func (r *workspaceRig) admitted(control bool) (*SessionViewer, *viewerApp) {
	r.t.Helper()
	r.share("control")
	r.app.with(func() { r.app.autoDecide = true })
	v, app, err := r.from(r.viewer, session.Hello{})
	if err != nil {
		r.t.Fatal(err)
	}
	if v.ResumeTicket() == "" {
		r.t.Fatal("no ticket")
	}
	if control {
		r.eventually("control cannot be asked for", 5*time.Second, func() bool { return v.RequestControl() == nil })
		r.eventually("control", 5*time.Second, func() bool { return app.control() == "allowed" })
	}
	return v, app
}

// lose drops the connection as a network or a frozen app does: no goodbye.
func (r *workspaceRig) lose(v *SessionViewer) {
	r.t.Helper()
	v.mux.Close()
	r.eventually("the host does not notice", 5*time.Second, func() bool {
		sessMu.Lock()
		defer sessMu.Unlock()
		return hosting != nil && (hosting.session == nil || hosting.session.live == nil)
	})
}

func (r *workspaceRig) taps(v *SessionViewer) {
	r.t.Helper()
	before := r.app.count(&r.app.taps)
	r.eventually("taps do not arrive", 5*time.Second, func() bool { _ = v.SendInputJSON(tap); return r.app.count(&r.app.taps) > before })
}

func (r *workspaceRig) history(starts, ends int, by string) {
	r.t.Helper()
	r.eventually(fmt.Sprintf("history does not have %d starts and %d ends", starts, ends), 10*time.Second, func() bool {
		return len(r.multies.reported("session_start")) == starts && len(r.multies.reported("session_end")) == ends
	})
	if ends > 0 {
		if e := r.multies.reported("session_end")[ends-1]; e["endedBy"] != by {
			r.t.Fatalf("ended by %v, want %s", e["endedBy"], by)
		}
	}
}

// The reason for all of this: the connection drops, the viewer is back in the
// same session, with its picture and its control, and nobody is asked again.
func TestReturnAfterALostConnection(t *testing.T) {
	for _, direct := range []bool{false, true} {
		t.Run(map[bool]string{false: "relay", true: "direct"}[direct], func(t *testing.T) {
			r := newWorkspaceRigWith(t, direct)
			r.app.with(func() { r.app.still = fixtureJPEG() })
			v, app := r.admitted(true)
			if direct {
				for end := time.Now().Add(40 * time.Second); ; time.Sleep(50 * time.Millisecond) {
					if p := r.host.d.PeerStatuses(); len(p) == 1 && p[0].Online && p[0].Endpoint != "" && !p[0].Relay {
						break
					}
					if time.Now().After(end) {
						t.Skip("this computer has no address the two engines can reach each other at")
					}
				}
			}
			r.eventually("no picture", 5*time.Second, func() bool { return app.pictures() > 0 })
			first := v.ResumeTicket()
			r.lose(v)
			r.told("away")
			var away map[string]any
			json.Unmarshal([]byte(strings.SplitN(r.app.told()[0], " ", 2)[1]), &away)
			left := time.Until(time.UnixMilli(int64(away["until_ms"].(float64))))
			if away["viewer"] != "Sam" || away["viewer_device"] != "Sam's phone" || len(away) != 4 || left < 9*time.Minute || left > 10*time.Minute {
				t.Fatalf("OnViewerAway %v", away)
			}
			if v.ResumeTicket() != first {
				t.Fatal("the ticket is gone with the connection, when it is needed")
			}

			v, app, err := r.back(first)
			if err != nil {
				t.Fatal(err)
			}
			if got := v.ResumeTicket(); got == "" || got == first {
				t.Fatal("no new ticket")
			}
			r.told("away back")
			var back map[string]any
			json.Unmarshal([]byte(strings.SplitN(r.app.told()[1], " ", 2)[1]), &back)
			if back["session"] != away["session"] || back["viewer"] != "Sam" || back["viewer_device"] != "Sam's phone" || back["level"] != "control" || len(back) != 4 {
				t.Fatalf("OnViewerBack %v", back)
			}
			// The screen has not changed, so the app makes no new picture.
			r.eventually("the returned viewer sees nothing", 5*time.Second, func() bool { return app.pictures() > 0 })
			r.eventually("control does not come back", 5*time.Second, func() bool { return app.control() == "allowed" })
			r.taps(v)
			if r.app.count(&r.app.asked) != 1 || r.app.count(&r.app.ends) != 0 {
				t.Fatalf("asked %d times, ended %d times", r.app.asked, r.app.ends)
			}

			// And the goodbye ends it for good.
			ticket := v.ResumeTicket()
			v.Close()
			if v.ResumeTicket() != "" || v.SendInputJSON(tap) == nil {
				t.Fatal("a closed session still works")
			}
			r.told("away back end")
			r.refused("after End", ticket)
			r.history(1, 1, "viewer")
			if n := len(r.multies.reported("session_level")); n != 1 {
				t.Fatalf("control reported %d times", n)
			}
		})
	}
}

// The old connection still looks alive: the new one takes its place at once.
func TestReturnReplacesALivingConnection(t *testing.T) {
	r := newWorkspaceRig(t)
	v, old := r.admitted(true)
	ticket := v.ResumeTicket()

	// What is refused leaves the living connection alone.
	for what, wrong := range map[string]string{"a made up ticket": newTicket(), "half a ticket": ticket[:20], "a longer ticket": ticket + "A", "spaces": " " + ticket} {
		r.refused(what, wrong)
	}
	r.taps(v)
	select {
	case <-old.closed:
		t.Fatal("a refused return ended the session")
	default:
	}

	began := time.Now()
	next, app, err := r.back(ticket)
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("took %s", took)
	}
	select {
	case <-old.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("two connections in one session")
	}
	r.eventually("control", 5*time.Second, func() bool { return app.control() == "allowed" })
	r.taps(next)
	r.told("back")
	if r.app.count(&r.app.ends) != 0 {
		t.Fatal("the session ended")
	}
	r.history(1, 0, "")
}

// A ticket works once. It is used up when its viewer has the new one, so an
// attempt that dies on the way does not lock the viewer out.
func TestTicketIsUsedUpByAnArrivalNotByAnAttempt(t *testing.T) {
	r := newWorkspaceRig(t)
	v, _ := r.admitted(false)
	ticket := v.ResumeTicket()
	r.lose(v)
	// The host lets it in, but the viewer is gone before it hears of it.
	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		conn, err := r.viewer.net.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(r.host.ip, SessionPort))
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		m, fresh, err := session.DialHello(conn, r.viewer.d.Status().NodeName, nil, session.Hello{ResumeV1: true, Resume: ticket})
		if err != nil || fresh == "" || fresh == ticket {
			t.Fatalf("attempt %d: %v", i, err)
		}
		m.Close()
		r.eventually("the host does not notice", 5*time.Second, func() bool {
			sessMu.Lock()
			defer sessMu.Unlock()
			return hosting.session != nil && hosting.session.live == nil
		})
	}
	v, _, err := r.back(ticket)
	if err != nil {
		t.Fatalf("a weak connection locked the viewer out: %v", err)
	}
	r.eventually("the new ticket is not confirmed", 5*time.Second, func() bool {
		sessMu.Lock()
		defer sessMu.Unlock()
		return hosting.session.previous == ""
	})
	second := v.ResumeTicket()
	r.refused("a used ticket while its successor is in use", ticket)
	r.lose(v)
	r.refused("a used ticket", ticket)
	if _, _, err = r.back(second); err != nil {
		t.Fatal(err)
	}
	r.history(1, 0, "")
}

func TestTicketOfAnotherDeviceOpensNothing(t *testing.T) {
	r := newWorkspaceRig(t)
	maya := r.third()
	v, _ := r.admitted(false)
	ticket := v.ResumeTicket()
	for _, state := range []string{"connected", "away"} {
		if state == "away" {
			r.lose(v)
		}
		asked := r.app.count(&r.app.asked)
		if _, _, err := r.from(maya, session.Hello{Resume: ticket}); !errors.Is(err, errSessionEnded) {
			t.Fatalf("%s: another device got in with the ticket: %v", state, err)
		}
		if r.app.count(&r.app.asked) != asked {
			t.Fatal("someone was asked")
		}
	}
	if _, _, err := r.back(ticket); err != nil {
		t.Fatalf("the ticket was spoiled by someone else: %v", err)
	}
}

func TestTimeToComeBackRunsOut(t *testing.T) {
	r := newWorkspaceRig(t)
	pass := aheadBy(t)
	v, _ := r.admitted(false)
	r.lose(v)
	pass(awayLimit - 2*time.Second)
	v, _, err := r.back(v.ResumeTicket())
	if err != nil {
		t.Fatalf("just in time: %v", err)
	}
	r.lose(v)
	pass(awayLimit + time.Second)
	r.refused("too late", v.ResumeTicket())
	r.told("away back away gone end")
	r.history(1, 1, "lost")

	// Eight hours after it was admitted, however often the viewer came back.
	r.app.with(func() { r.app.events = nil })
	v, _, err = r.from(r.viewer, session.Hello{})
	if err != nil {
		t.Fatal(err)
	}
	pass(resumeLimit - 5*time.Minute)
	r.lose(v)
	r.told("away")
	var away map[string]any
	json.Unmarshal([]byte(strings.SplitN(r.app.told()[0], " ", 2)[1]), &away)
	if left := time.Until(time.UnixMilli(int64(away["until_ms"].(float64)))); left > 5*time.Minute {
		t.Fatalf("told it may come back for %s, past the eight hours", left)
	}
	v, _, err = r.back(v.ResumeTicket())
	if err != nil {
		t.Fatal(err)
	}
	pass(6 * time.Minute)
	if v.mux.PeerEnded() {
		t.Fatal("a running session ends after eight hours")
	}
	ticket := v.ResumeTicket()
	r.refused("past eight hours, still connected", ticket)
	r.lose(v)
	r.told("away back end")
	r.refused("past eight hours", ticket)
}

// Everything that ends a session also ends the way back, at once, and tells
// the app and the history once.
func TestNoWayBackOnceItEnded(t *testing.T) {
	for name, c := range map[string]struct {
		do   func(r *workspaceRig)
		by   string
		told string
	}{
		"Stop":                   {func(r *workspaceRig) { r.host.EndActiveSession(false) }, "host", "away gone end"},
		"access taken away":      {func(r *workspaceRig) { r.share("none") }, "permission", "away gone end"},
		"lowered to see":         {func(r *workspaceRig) { r.share("see") }, "permission", "away gone end"},
		"lowered at the device":  {func(r *workspaceRig) { _ = r.sharing.SetGrant("person", "usr_sam", "none") }, "permission", "away gone end"},
		"the viewer was removed": {func(r *workspaceRig) { r.remove(rigViewer) }, "permission", "away gone end"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newWorkspaceRig(t)
			v, _ := r.admitted(true)
			r.lose(v)
			r.told("away")
			began := time.Now()
			c.do(r)
			r.told(c.told)
			if took := time.Since(began); took > 3*time.Second {
				t.Fatalf("took %s", took)
			}
			r.history(1, 1, c.by)
			if name == "Stop" {
				r.refused(name, v.ResumeTicket())
				return
			}
			if strings.Contains(name, "lowered at") || name == "access taken away" {
				// Given again: the old session stays over all the same.
				_ = r.sharing.SetGrant("person", "usr_sam", "control")
				r.share("control")
				r.refused(name, v.ResumeTicket())
			}
		})
	}
}

func TestNoWayBackWithoutAlwaysAllow(t *testing.T) {
	for name, do := range map[string]func(r *workspaceRig){
		"paused":  func(r *workspaceRig) { _ = r.host.PauseAlways() },
		"cleared": func(r *workspaceRig) { _ = r.sharing.ClearAlways("person", "usr_sam") },
	} {
		t.Run(name, func(t *testing.T) {
			r := newWorkspaceRig(t)
			r.share("control")
			if err := r.sharing.SetAlways("person", "usr_sam", "control", time.Now().Add(time.Hour).UnixMilli()); err != nil {
				t.Fatal(err)
			}
			v, app, err := r.from(r.viewer, session.Hello{UserVerified: true})
			if err != nil {
				t.Fatal(err)
			}
			r.eventually("control", 5*time.Second, func() bool { return app.control() == "allowed" })
			r.lose(v)
			// It may come back without confirming its user again.
			v, app, err = r.back(v.ResumeTicket())
			if err != nil {
				t.Fatal(err)
			}
			r.eventually("control does not come back", 5*time.Second, func() bool { return app.control() == "allowed" })
			r.lose(v)
			do(r)
			r.told("away back away gone end")
			r.refused(name, v.ResumeTicket())
			if r.app.count(&r.app.asked) != 0 || len(r.app.unattended) != 1 {
				t.Fatalf("asked %d times, %d times told it began", r.app.asked, len(r.app.unattended))
			}
		})
	}
}

func TestNoWayBackPastAnotherViewer(t *testing.T) {
	r := newWorkspaceRig(t)
	maya := r.third()
	v, _ := r.admitted(false)
	r.lose(v)
	// Refused: the one who is away may still come back.
	r.app.with(func() { r.app.answer = false })
	if _, _, err := r.from(maya, session.Hello{}); err == nil {
		t.Fatal("let in")
	}
	v, _, err := r.back(v.ResumeTicket())
	if err != nil {
		t.Fatalf("a refused viewer cost the other one its session: %v", err)
	}
	r.lose(v)
	r.app.with(func() { r.app.answer = true })
	r.host.viewRest = cooldown.Cooldown{} // the wait after the no is over
	if _, _, err := r.from(maya, session.Hello{}); err != nil {
		t.Fatal(err)
	}
	r.told("away back away gone end")
	r.refused("another viewer is there", v.ResumeTicket())
	r.history(2, 1, "lost")
}

// Someone is being asked about another viewer: the return does not wait.
func TestReturnDoesNotWaitForAQuestion(t *testing.T) {
	r := newWorkspaceRig(t)
	maya := r.third()
	v, _ := r.admitted(false)
	r.lose(v)
	hold := make(chan struct{})
	r.app.with(func() { r.app.hold = hold; r.app.answer = false })
	asked := make(chan error, 1)
	go func() { _, _, err := r.from(maya, session.Hello{}); asked <- err }()
	r.eventually("nobody is asked", 10*time.Second, func() bool { return r.app.count(&r.app.asked) == 2 })
	began := time.Now()
	if _, _, err := r.back(v.ResumeTicket()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("waited %s", took)
	}
	close(hold)
	if err := <-asked; err == nil {
		t.Fatal("let in")
	}
}

func TestNoWayBackAfterSharingStarts(t *testing.T) {
	r := newWorkspaceRig(t)
	v, _ := r.admitted(false)
	r.lose(v)
	r.host.StopSessionHost()
	r.told("away gone end")
	for _, old := range []bool{false, true} {
		ln := r.listen()
		// Started anew, and once with the call that never gives tickets.
		var sharing SharingCallbacks = r.app
		if old {
			sharing = nil
		}
		if err := r.host.startSessionHostSharing(ln, r.host.d.Status().NodeName, r.app, 15*time.Second, r.host.d.SessionPeers, r.app, sharing); err != nil {
			t.Fatal(err)
		}
		r.refused("sharing was started anew", v.ResumeTicket())
		if old {
			next, _, err := r.from(r.viewer, session.Hello{})
			if err != nil || next.ResumeTicket() != "" {
				t.Fatalf("a host without sharing callbacks gave a ticket: %v", err)
			}
			next.Close()
		}
		r.host.StopSessionHost()
	}
}

// Control comes back as it was, never as more.
func TestControlOnReturn(t *testing.T) {
	r := newWorkspaceRig(t)
	v, app := r.admitted(false)
	notMore := func(step string, v *SessionViewer, app *viewerApp) {
		t.Helper()
		time.Sleep(300 * time.Millisecond)
		taps := r.app.count(&r.app.taps)
		_ = v.SendInputJSON(tap)
		time.Sleep(100 * time.Millisecond)
		if app.control() == "allowed" || r.app.count(&r.app.taps) != taps {
			t.Fatalf("%s: control is %q", step, app.control())
		}
	}
	again := func() {
		t.Helper()
		r.lose(v)
		var err error
		if v, app, err = r.back(v.ResumeTicket()); err != nil {
			t.Fatal(err)
		}
	}
	again()
	notMore("never asked for", v, app)

	on := func() {
		t.Helper()
		r.eventually("control", 5*time.Second, func() bool {
			if app.control() != "allowed" {
				_ = v.RequestControl()
			}
			return app.control() == "allowed"
		})
	}
	on()
	again()
	on()
	// Taken back at the host.
	var st session.ControlStatus
	json.Unmarshal([]byte(r.host.SessionControlStatus()), &st)
	if err := r.host.RevokeSessionControl(st.Session, st.Request); err != nil {
		t.Fatal(err)
	}
	again()
	notMore("taken back", v, app)
	on()
	json.Unmarshal([]byte(r.host.SessionControlStatus()), &st)
	if err := r.host.PauseSessionControl(st.Session, st.Request); err != nil {
		t.Fatal(err)
	}
	again()
	notMore("paused", v, app)
	// Taken back while the viewer is away.
	on()
	json.Unmarshal([]byte(r.host.SessionControlStatus()), &st)
	r.lose(v)
	if err := r.host.RevokeSessionControl(st.Session, st.Request); err != nil {
		t.Fatal(err)
	}
	var err error
	if v, app, err = r.back(v.ResumeTicket()); err != nil {
		t.Fatal(err)
	}
	notMore("taken back while away", v, app)
	// Lowered while away.
	on()
	r.lose(v)
	r.share("view")
	if v, app, err = r.back(v.ResumeTicket()); err != nil {
		t.Fatal(err)
	}
	notMore("lowered while away", v, app)
	r.eventually("the app is told that it may still control", 2*time.Second, func() bool {
		all := r.app.told()
		last := all[len(all)-1]
		return strings.HasPrefix(last, "back ") && strings.Contains(last, `"level":"view"`)
	})
	// Raised again: it does not get back what it did not have when it dropped.
	r.lose(v)
	r.share("control")
	if v, app, err = r.back(v.ResumeTicket()); err != nil {
		t.Fatal(err)
	}
	notMore("raised while away", v, app)
	r.history(1, 0, "")
}

// Away with a connection that lives on: no picture, no input, nothing held.
func TestAwayAndBackOnALivingConnection(t *testing.T) {
	r := newWorkspaceRig(t)
	r.app.with(func() { r.app.still, r.app.moving = fixtureJPEG(), true })
	v, app := r.admitted(true)
	r.eventually("no picture", 5*time.Second, func() bool { return app.pictures() > 2 })
	if err := v.SendInputJSON(`{"kind":"pointer","action":"down","button":"left","x":3,"y":4}`); err != nil {
		t.Fatal(err)
	}
	r.eventually("the press does not arrive", 5*time.Second, func() bool { return r.app.count(&r.app.taps) == 1 })
	v.Away()
	r.told("away")
	r.eventually("a button stays pressed", 2*time.Second, func() bool {
		r.app.mu.Lock()
		defer r.app.mu.Unlock()
		return len(r.app.inputs) == 2 && strings.Contains(r.app.inputs[1], `"action":"cancel"`) && strings.Contains(r.app.inputs[1], `"button":"left"`)
	})
	time.Sleep(200 * time.Millisecond)
	pictures, taps := app.pictures(), r.app.count(&r.app.taps)
	_ = v.SendInputJSON(tap)
	time.Sleep(500 * time.Millisecond)
	if app.pictures() != pictures || r.app.count(&r.app.taps) != taps {
		t.Fatalf("%d pictures and %d taps while away", app.pictures()-pictures, r.app.count(&r.app.taps)-taps)
	}
	if err := v.Back(); err != nil {
		t.Fatal(err)
	}
	r.told("away back")
	r.eventually("no picture after coming back", 5*time.Second, func() bool { return app.pictures() > pictures })
	r.taps(v)

	// Away, and then the connection goes: one absence, not two.
	v.Away()
	r.told("away back away")
	r.lose(v)
	if err := v.Back(); err == nil {
		t.Fatal("back on a connection that is gone")
	}
	if _, _, err := r.back(v.ResumeTicket()); err != nil {
		t.Fatal(err)
	}
	r.told("away back away back")
	r.history(1, 0, "")
}

func TestAwayTooLongOnALivingConnection(t *testing.T) {
	r := newWorkspaceRig(t)
	pass := aheadBy(t)
	v, app := r.admitted(false)
	v.Away()
	r.told("away")
	pass(awayLimit + time.Second)
	r.told("away gone end")
	<-app.closed
	if v.Back() == nil {
		t.Fatal("back")
	}
	r.refused("too long away", v.ResumeTicket())
}

// What the viewer held down when it was lost is let go of.
func TestLostViewerLetsGo(t *testing.T) {
	r := newWorkspaceRig(t)
	v, _ := r.admitted(true)
	_ = v.SendInputJSON(`{"kind":"pointer","action":"down","button":"left","x":3,"y":4}`)
	r.eventually("the press does not arrive", 5*time.Second, func() bool { return r.app.count(&r.app.taps) == 1 })
	r.lose(v)
	r.eventually("the button stays pressed", 2*time.Second, func() bool { return r.app.count(&r.app.taps) == 2 })
	r.app.mu.Lock()
	defer r.app.mu.Unlock()
	if !strings.Contains(r.app.inputs[1], `"action":"cancel"`) {
		t.Fatalf("inputs %v", r.app.inputs)
	}
}

// Stop and a return at the same moment: Stop wins, whichever came first.
func TestStopAgainstAReturn(t *testing.T) {
	r := newWorkspaceRig(t)
	v, _ := r.admitted(false)
	for i := 0; i < 40; i++ {
		ticket := v.ResumeTicket()
		if i%2 == 0 {
			r.lose(v) // and half of them while the old connection lives
		}
		var both sync.WaitGroup
		both.Add(2)
		var came *SessionViewer
		go func() { defer both.Done(); came, _, _ = r.back(ticket) }()
		go func() {
			defer both.Done()
			time.Sleep(time.Duration(i) * 300 * time.Microsecond)
			r.host.EndActiveSession(false)
		}()
		both.Wait()
		if came != nil {
			select {
			case <-came.mux.Closed():
			case <-time.After(2 * time.Second):
				t.Fatalf("round %d: the viewer is still there after Stop", i)
			}
		}
		r.eventually("the session is not over", 2*time.Second, func() bool {
			sessMu.Lock()
			defer sessMu.Unlock()
			return hosting.session == nil
		})
		r.refused(fmt.Sprintf("round %d", i), ticket)
		if came != nil {
			r.refused(fmt.Sprintf("round %d, new ticket", i), came.ResumeTicket())
		}
		r.eventually("ended more or less than once", 2*time.Second, func() bool { return r.app.count(&r.app.ends) == i+1 })
		var err error
		if v, _, err = r.from(r.viewer, session.Hello{}); err != nil {
			t.Fatal(err)
		}
	}
}

// An app from before on either side: no ticket, and it is as it was.
func TestOldAppsHaveNoWayBack(t *testing.T) {
	r := newWorkspaceRig(t)
	r.share("control")
	dial := func(h session.Hello) (*session.Mux, string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		conn, err := r.viewer.net.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(r.host.ip, SessionPort))
		if err != nil {
			t.Fatal(err)
		}
		return session.DialHello(conn, r.viewer.d.Status().NodeName, nil, h)
	}
	// An old viewer: its session ends when its connection does.
	m, ticket, err := dial(session.Hello{ControlV1: true})
	if err != nil || ticket != "" {
		t.Fatalf("ticket %v, %v", ticket != "", err)
	}
	m.Close()
	r.told("end")
	r.history(1, 1, "viewer")

	// An old host does not know the field. It must refuse without asking:
	// this is its rule, as version 0.10.0 has it.
	a, z := net.Pipe()
	asked := false
	go func() {
		_, _ = session.AcceptHello(z, "host", func(h session.Hello, _ net.Addr) session.Answer {
			if !h.RequireAttendedView {
				asked = true
			}
			return session.Answer{Reason: "attended viewing requires a local approval host"}
		})
	}()
	if _, _, err := session.DialHello(a, "viewer", nil, session.Hello{Resume: ticketFixture}); err == nil || asked {
		t.Fatalf("an old host would ask: %v", err)
	}
	// And a new host that gives no tickets, such as the desktop's.
	a, z = net.Pipe()
	go func() {
		_, _ = session.AcceptAttended(z, "host", func(session.Hello, net.Addr) (bool, string) { asked = true; return true, "" })
	}()
	if _, _, err := session.DialHello(a, "viewer", nil, session.Hello{Resume: ticketFixture}); err == nil || asked {
		t.Fatalf("a host without tickets asked: %v", err)
	}
	if _, err := (&Node{}).ResumeSession("100.64.0.9", "", noViewer{}, nil); !errors.Is(err, errSessionEnded) {
		t.Fatalf("without a ticket: %v", err)
	}
}

func fixtureJPEG() []byte {
	var b bytes.Buffer
	_ = jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 16, 16)), nil)
	return b.Bytes()
}

const ticketFixture = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// The screen cannot be captured any more: there is nothing to come back to.
func TestNoWayBackToAScreenThatIsGone(t *testing.T) {
	r := newWorkspaceRig(t)
	v, app := r.admitted(false)
	r.app.with(func() { r.app.fails = true })
	<-app.closed
	r.told("end")
	r.refused("the screen is gone", v.ResumeTicket())
}

// third enrolls one more person's device that may control the host.
func (r *workspaceRig) third() *rigNode {
	r.t.Helper()
	const id = "enr_third"
	r.multies.mu.Lock()
	r.multies.devices[id] = &rigDevice{ID: id, Owner: "usr_maya", OwnerName: "Maya", Name: "Maya's phone", Platform: "android", Rev: 1}
	url := r.multies.control
	r.multies.mu.Unlock()
	n := r.join(url, id)
	r.multies.change(id, func(*rigDevice) {})
	r.multies.change(rigHost, func(d *rigDevice) {
		d.Grants = append(d.Grants, map[string]any{"kind": "person", "id": "usr_maya", "level": "control"})
	})
	r.eventually("Maya is not on the map", 10*time.Second, func() bool { p := peerOf(n, rigHost); return p != nil && p.YourAccess == "control" })
	return n
}

func (r *workspaceRig) remove(id string) {
	r.multies.mu.Lock()
	r.multies.devices[id].Removed = true
	r.multies.mu.Unlock()
	r.multies.post("/api/multies/revoked", map[string]any{"enrollment_ids": []string{id}})
}

// An encoder that starts and makes nothing would leave the viewer with no
// screen. The host ends the screen after videoFirstKey, the viewer comes back
// to the same session as it does after any lost connection, and from then on
// the session goes as pictures: the encoder is not tried again.
func TestAScreenWhoseVideoNeverStartsComesBackAsPictures(t *testing.T) {
	r := newWorkspaceRig(t)
	r.codecs = "h264"
	r.app.with(func() { r.app.still = fixtureJPEG(); r.app.video = "16x16" })
	v, app := r.admitted(false)
	ticket := v.ResumeTicket()
	r.eventually("video does not start", 5*time.Second, func() bool { return r.app.count(&r.app.videoStarts) == 1 })
	began := time.Now()
	select {
	case <-app.closed:
	case <-time.After(videoFirstKey + 5*time.Second):
		t.Fatal("a screen with no video stayed connected")
	}
	if took := time.Since(began); took < videoFirstKey-time.Second {
		t.Fatalf("the screen ended after %v, before the encoder had its time", took)
	}
	if app.pictures() != 0 {
		t.Fatalf("%d pictures came while video was asked for", app.pictures())
	}
	r.told("away")
	r.eventually("the encoder is not released", 5*time.Second, func() bool { return r.app.count(&r.app.videoStops) == 1 })
	_, back, err := r.back(ticket)
	if err != nil {
		t.Fatal(err)
	}
	r.eventually("the viewer that came back sees nothing", 5*time.Second, func() bool { return back.pictures() > 0 })
	r.told("away back")
	if n := r.app.count(&r.app.videoStarts); n != 1 {
		t.Fatalf("video was started %d times, want once: the session goes on as pictures", n)
	}
	if r.app.count(&r.app.ends) != 0 {
		t.Fatal("the session ended")
	}
}
