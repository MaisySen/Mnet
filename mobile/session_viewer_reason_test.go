package mobile

import (
	"encoding/json"
	"net"
	"testing"
	"time"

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
	if v.EndedByHost() {
		t.Fatal("ending control ended the session")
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

// When the host stops sharing, the viewer can tell that the host ended the
// session, and says so instead of trying to reconnect to a screen that is
// no longer shared.
func TestTheViewerCanTellTheHostStoppedSharing(t *testing.T) {
	owner, v, checks, _ := hostAndViewer(t)
	if v.EndedByHost() {
		t.Fatal("a running session counts as ended by the host")
	}
	owner.StopSessionHost()
	until := time.Now().Add(2 * time.Second)
	for checks.closed.Load() == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if checks.closed.Load() == 0 {
		t.Fatal("the viewer never heard the session close")
	}
	if !v.EndedByHost() {
		t.Fatal("the viewer cannot tell that the host stopped sharing")
	}
}

// The viewer's own End is not the host stopping.
func TestTheViewersOwnEndIsNotTheHostStopping(t *testing.T) {
	_, v, checks, _ := hostAndViewer(t)
	v.Close()
	until := time.Now().Add(2 * time.Second)
	for checks.closed.Load() == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if v.EndedByHost() {
		t.Fatal("the viewer's own End counts as the host stopping")
	}
}
