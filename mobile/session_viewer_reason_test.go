package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/session"
)

// hostAndViewer is one host node sharing and one viewer connected to it over
// loopback, with control negotiated.
func hostAndViewer(t *testing.T) (*Node, *SessionViewer, *viewerChecks, *controlEvents) {
	t.Helper()
	owner, viewerNode := &Node{}, &Node{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hostCB := &activeIdentityCallbacks{ownerCallbacks: ownerCallbacks{entered: make(chan struct{}), release: make(chan struct{})}, started: make(chan struct{})}
	close(hostCB.release)
	hostEvents := &controlEvents{events: make(chan session.ControlStatus, 16)}
	if err := owner.startSessionHostWithControlLookup(ln, "host", hostCB, time.Second, func() []daemon.SessionPeer {
		return []daemon.SessionPeer{{Name: "viewer", IPv4: "127.0.0.1", PublicKey: fixturePeerKey}}
	}, hostEvents); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.StopSessionHost)
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	checks := &viewerChecks{}
	v, err := viewerNode.connectAuthorizedSessionControl(conn, "viewer", checks, time.Second, func() []daemon.SessionPeer {
		return []daemon.SessionPeer{{Name: "host", IPv4: "127.0.0.1", PublicKey: fixturePeerKey}}
	}, &controlEvents{events: make(chan session.ControlStatus, 16)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Close)
	waitMobileControl(t, v, "available")
	return owner, v, checks, hostEvents
}

func askedControl(t *testing.T, v *SessionViewer, hostEvents *controlEvents) session.ControlStatus {
	t.Helper()
	if err := v.RequestControl(); err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-hostEvents.events:
		return request
	case <-time.After(time.Second):
		t.Fatal("the host never heard the request")
	}
	return session.ControlStatus{}
}

func controlReason(v *SessionViewer) string {
	var st session.ControlStatus
	_ = json.Unmarshal([]byte(v.ControlStatus()), &st)
	return st.Reason
}

// When the host's phone cannot give control until its owner turns on a
// setting (Mnet's Accessibility service), the viewer is told so, not only
// that control was declined. Viewing goes on, and a new request starts with
// no reason.
func TestTheViewerHearsThatTheHostMustTurnOnASettingFirst(t *testing.T) {
	owner, v, _, hostEvents := hostAndViewer(t)
	request := askedControl(t, v, hostEvents)
	if err := owner.RefuseSessionControlForSetting(request.Session, request.Request); err != nil {
		t.Fatal(err)
	}
	waitMobileControl(t, v, "declined")
	if got := controlReason(v); got != session.ControlReasonHostSetting {
		t.Fatalf("the viewer was told %q", got)
	}

	// Asked again after the setting is on: allowed, then the setting goes
	// off while control is on.
	request = askedControl(t, v, hostEvents)
	if controlReason(v) != "" {
		t.Fatalf("a new request kept the old reason %q", controlReason(v))
	}
	if err := owner.DecideSessionControl(request.Session, request.Request, true); err != nil {
		t.Fatal(err)
	}
	waitMobileControl(t, v, "allowed")
	if err := owner.RefuseSessionControlForSetting(request.Session, request.Request); err != nil {
		t.Fatal(err)
	}
	waitMobileControl(t, v, "revoked")
	if got := controlReason(v); got != session.ControlReasonHostSetting {
		t.Fatalf("after the setting went off the viewer was told %q", got)
	}
	if v.SendInputJSON(`{"kind":"pointer","action":"click"}`) == nil {
		t.Fatal("input was accepted after control ended")
	}
	select {
	case <-v.mux.Closed():
		t.Fatal("ending control ended the session")
	default:
	}

	// An ordinary decline carries no reason.
	request = askedControl(t, v, hostEvents)
	if err := owner.DecideSessionControl(request.Session, request.Request, false); err != nil {
		t.Fatal(err)
	}
	waitMobileControl(t, v, "declined")
	if got := controlReason(v); got != "" {
		t.Fatalf("a plain decline was given the reason %q", got)
	}
}

// A viewer whose session ended asks again by itself. When the host's device
// answers but nothing there accepts sessions, its owner has stopped sharing:
// the viewer says so and stops asking. Any other failure, and a host that
// closed one session but still shares, is tried again as before.
func TestADialRefusedByTheHostsDeviceMeansItStoppedSharing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // the device is there, nothing listens
	_, err = net.DialTimeout("tcp", addr, 2*time.Second)
	if err == nil {
		t.Skip("this system accepted a connection on a closed port")
	}
	got := sessionDialError(err)
	if !errors.Is(got, errNotSharing) || got.Error() != "session: not sharing" {
		t.Fatalf("a refused dial became %v", got)
	}
	timeout := &net.OpError{Op: "dial", Net: "tcp", Err: context.DeadlineExceeded}
	if errors.Is(sessionDialError(timeout), errNotSharing) {
		t.Fatal("a dial that timed out was taken for a host that stopped sharing")
	}
}

// After a no, or a request taken back before it was answered, the viewer's
// next request is declined without anyone at the phone being asked. A yes
// ends that.
func TestAViewerCannotAskForControlOverAndOver(t *testing.T) {
	owner, v, _, hostEvents := hostAndViewer(t)
	quietly := func(after string) {
		t.Helper()
		if owner.controlRest.Left(fixturePeerKey, bootclock.Running()) == 0 {
			t.Fatalf("no wait after %s", after)
		}
		if err := v.RequestControl(); err != nil {
			t.Fatal(err)
		}
		waitMobileControl(t, v, "declined")
		for {
			select {
			case st := <-hostEvents.events:
				if st.State == "pending" {
					t.Fatalf("asked again after %s", after)
				}
				continue
			case <-time.After(50 * time.Millisecond):
			}
			break
		}
		owner.controlRest.Cleared(fixturePeerKey)
	}
	request := askedControl(t, v, hostEvents)
	if err := owner.DecideSessionControl(request.Session, request.Request, false); err != nil {
		t.Fatal(err)
	}
	waitMobileControl(t, v, "declined")
	quietly("a no")

	askedControl(t, v, hostEvents)
	if err := v.CancelControlRequest(); err != nil {
		t.Fatal(err)
	}
	select { // the host's word of it, told after the wait began
	case <-hostEvents.events:
	case <-time.After(time.Second):
		t.Fatal("the host never heard that the request was taken back")
	}
	quietly("a request taken back")

	request = askedControl(t, v, hostEvents)
	if err := owner.DecideSessionControl(request.Session, request.Request, true); err != nil {
		t.Fatal(err)
	}
	waitMobileControl(t, v, "allowed")
	if err := v.control.Withdraw(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if owner.controlRest.Left(fixturePeerKey, bootclock.Running()) != 0 {
		t.Fatal("giving control back counts as a no")
	}
}
