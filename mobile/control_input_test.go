package mobile

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/session"
)

// inputApp records what the phone is told to inject and says which inputs it takes.
type inputApp struct {
	ownerCallbacks
	mu     sync.Mutex
	inputs string
	got    []string
	// When set, the next ControlInputs reads its answer, says so on entered,
	// and waits for gate before it returns it: a slow read of an old value.
	gate, entered chan struct{}
}

func (a *inputApp) AcceptSession(string) bool { return true }
func (a *inputApp) Inject(ev string)          { a.mu.Lock(); a.got = append(a.got, ev); a.mu.Unlock() }
func (a *inputApp) ControlInputs() string {
	a.mu.Lock()
	inputs, gate, entered := a.inputs, a.gate, a.entered
	a.gate = nil
	a.mu.Unlock()
	if gate != nil {
		close(entered)
		<-gate
	}
	return inputs
}

func (a *inputApp) events() []session.InputEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []session.InputEvent
	for _, raw := range a.got {
		var ev session.InputEvent
		_ = json.Unmarshal([]byte(raw), &ev)
		out = append(out, ev)
	}
	return out
}

// controlPair connects a viewer to a host whose app is cb and has the viewer allowed.
func controlPair(t *testing.T, cb HostCallbacks) (*Node, *SessionViewer, session.ControlStatus) {
	t.Helper()
	owner, viewerNode := &Node{}, &Node{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hostEvents := &controlEvents{events: make(chan session.ControlStatus, 16)}
	if err := owner.startSessionHostWithControlLookup(ln, "host", cb, time.Second, func() []daemon.SessionPeer {
		return []daemon.SessionPeer{{Name: "viewer", IPv4: "127.0.0.1", PublicKey: fixturePeerKey}}
	}, hostEvents); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.StopSessionHost)
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	v, err := viewerNode.connectAuthorizedSessionControl(conn, "viewer", &viewerChecks{}, time.Second, func() []daemon.SessionPeer {
		return []daemon.SessionPeer{{Name: "host", IPv4: "127.0.0.1", PublicKey: fixturePeerKey}}
	}, &controlEvents{events: make(chan session.ControlStatus, 16)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Close)
	waitMobileControl(t, v, "available")
	if v.RequestControl() != nil {
		t.Fatal("request failed")
	}
	var request session.ControlStatus
	select {
	case request = <-hostEvents.events:
	case <-time.After(time.Second):
		t.Fatal("host heard no request")
	}
	if err := owner.DecideSessionControl(request.Session, request.Request, true); err != nil {
		t.Fatal(err)
	}
	waitMobileControl(t, v, "allowed")
	return owner, v, request
}

func waitEvents(t *testing.T, app *inputApp, n int) []session.InputEvent {
	t.Helper()
	until := time.Now().Add(2 * time.Second)
	for time.Now().Before(until) {
		if ev := app.events(); len(ev) >= n {
			return ev
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("wanted %d events, got %v", n, app.events())
	return nil
}

func TestReleaseCancelsHeldPointersByID(t *testing.T) {
	app := &inputApp{}
	owner, v, request := controlPair(t, app)
	for _, id := range []int{3, 7} {
		if err := v.SendInputJSON(`{"kind":"pointer","action":"down","id":` + string(rune('0'+id)) + `,"x":10,"y":10,"fw":100,"fh":200}`); err != nil {
			t.Fatal(err)
		}
	}
	waitEvents(t, app, 2)
	if owner.RevokeSessionControl(request.Session, request.Request) != nil {
		t.Fatal("revoke failed")
	}
	ev := waitEvents(t, app, 4)
	cancels := map[int]bool{}
	for _, e := range ev[2:] {
		if e.Kind != "pointer" || e.Action != "cancel" {
			t.Fatalf("wanted a cancel, got %+v", e)
		}
		cancels[e.ID] = true
	}
	if !cancels[3] || !cancels[7] || len(ev) != 4 {
		t.Fatalf("wanted cancels for ids 3 and 7, got %+v", ev)
	}
}

func TestUpAndCancelRetireAHeldPointer(t *testing.T) {
	app := &inputApp{}
	owner, v, request := controlPair(t, app)
	for _, a := range []string{`{"kind":"pointer","action":"down","id":1,"x":1,"y":1}`, `{"kind":"pointer","action":"up","id":1,"x":1,"y":1}`,
		`{"kind":"pointer","action":"down","id":2,"x":1,"y":1}`, `{"kind":"pointer","action":"cancel","id":2}`} {
		if err := v.SendInputJSON(a); err != nil {
			t.Fatal(err)
		}
	}
	waitEvents(t, app, 4)
	if owner.RevokeSessionControl(request.Session, request.Request) != nil {
		t.Fatal("revoke failed")
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(app.events()); n != 4 {
		t.Fatalf("nothing should be released, got %d events", n)
	}
}

// The app acts on a key or a navigation event whatever its action says, so one
// that says down is not held: sent again as an up it would run a second time,
// after its viewer has gone.
var pressedKeys = []string{
	`{"kind":"key","action":"down","text":"a"}`,
	`{"kind":"key","action":"down","key":"enter"}`,
	`{"kind":"nav","action":"down","key":"back"}`,
}

func TestKeysAndNavigationAreNotReplayedAfterALinkDrop(t *testing.T) {
	r := newWorkspaceRig(t)
	v, _ := r.admitted(true)
	letGoOfOneFinger(t, r, v, func() { r.lose(v) })
}

func TestKeysAndNavigationAreNotReplayedWhenTheViewerGoesAway(t *testing.T) {
	r := newWorkspaceRig(t)
	v, _ := r.admitted(true)
	letGoOfOneFinger(t, r, v, v.Away)
}

// letGoOfOneFinger has the viewer send the pressed keys and one finger down,
// and leave: the finger's cancel is all the phone hears after it.
func letGoOfOneFinger(t *testing.T, r *workspaceRig, v *SessionViewer, leave func()) {
	t.Helper()
	for _, ev := range append([]string{`{"kind":"pointer","action":"down","id":4,"x":3,"y":4}`}, pressedKeys...) {
		if err := v.SendInputJSON(ev); err != nil {
			t.Fatal(err)
		}
	}
	sent := 1 + len(pressedKeys)
	inputs := func() []string {
		r.app.mu.Lock()
		defer r.app.mu.Unlock()
		return append([]string(nil), r.app.inputs...)
	}
	r.eventually("the input does not arrive", 5*time.Second, func() bool { return len(inputs()) == sent })
	leave()
	r.eventually("the finger stays down", 5*time.Second, func() bool { return len(inputs()) > sent })
	time.Sleep(200 * time.Millisecond)
	after := inputs()[sent:]
	if len(after) != 1 || !strings.Contains(after[0], `"kind":"pointer"`) || !strings.Contains(after[0], `"action":"cancel"`) || !strings.Contains(after[0], `"id":4`) {
		t.Fatalf("after the viewer left the phone was sent %v", after)
	}
}

// A finger the host has no room to remember could never be let go of, so its
// down is not passed on. One that is held already may go down again.
func TestADownPastTheCapIsNotForwarded(t *testing.T) {
	app := &inputApp{}
	owner, v, request := controlPair(t, app)
	send := func(action string, id int) {
		t.Helper()
		if err := v.SendInputJSON(fmt.Sprintf(`{"kind":"pointer","action":%q,"id":%d,"x":1,"y":1}`, action, id)); err != nil {
			t.Fatal(err)
		}
	}
	for id := 1; id <= maxHeldPointers; id++ {
		send("down", id)
	}
	send("down", maxHeldPointers+1)
	send("down", 1)
	send("up", 2)
	send("down", maxHeldPointers+2)
	n := maxHeldPointers + 3
	ev := waitEvents(t, app, n)
	for i, want := range []struct {
		action string
		id     int
	}{{"down", 1}, {"up", 2}, {"down", maxHeldPointers + 2}} {
		if got := ev[maxHeldPointers+i]; got.Action != want.action || got.ID != want.id {
			t.Fatalf("event %d after the table filled is %+v, wanted %s of %d", i, got, want.action, want.id)
		}
	}
	if owner.RevokeSessionControl(request.Session, request.Request) != nil {
		t.Fatal("revoke failed")
	}
	time.Sleep(200 * time.Millisecond)
	// Every finger that went down is let go of, and no other.
	down := map[int]bool{}
	for _, e := range app.events() {
		if e.Action == "down" {
			down[e.ID] = true
		} else {
			delete(down, e.ID)
		}
	}
	if len(down) != 0 || len(app.events()) != n+maxHeldPointers {
		t.Fatalf("still down: %v after %d events", down, len(app.events()))
	}
}

func TestHostInputsFromApp(t *testing.T) {
	app := &inputApp{inputs: "touch,nav,text"}
	_, v, _ := controlPair(t, app)
	if got := v.ControlInputs(); got != "touch,nav,text" {
		t.Fatalf("viewer heard %q", got)
	}
}

func TestViewerWithoutInputsHearsNone(t *testing.T) {
	app := &inputApp{}
	_, v, _ := controlPair(t, app)
	if got := v.ControlInputs(); got != "" {
		t.Fatalf("viewer heard %q", got)
	}
	if (&SessionViewer{}).ControlInputs() != "" {
		t.Fatal("no control should say none")
	}
}

func waitInputs(t *testing.T, v *SessionViewer, want string) {
	t.Helper()
	until := time.Now().Add(2 * time.Second)
	for time.Now().Before(until) {
		if v.ControlInputs() == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("viewer heard %q, wanted %q", v.ControlInputs(), want)
}

// Mnet's Accessibility service connecting or going changes what the phone
// takes while a viewer has control: the app says so, the viewer hears it, and
// its input still arrives.
func TestRefreshControlInputsReachesTheViewer(t *testing.T) {
	app := &inputApp{}
	owner, v, _ := controlPair(t, app)
	if got := v.ControlInputs(); got != "" {
		t.Fatalf("viewer heard %q before the service connected", got)
	}
	app.mu.Lock()
	app.inputs = "touch,nav,text"
	app.mu.Unlock()
	owner.RefreshControlInputs()
	waitInputs(t, v, "touch,nav,text")
	waitMobileControl(t, v, "allowed")
	if err := v.SendInputJSON(`{"kind":"pointer","action":"down","id":1,"x":1,"y":1}`); err != nil {
		t.Fatal(err)
	}
	if ev := waitEvents(t, app, 1); ev[0].Action != "down" || ev[0].ID != 1 {
		t.Fatalf("got %+v", ev)
	}
	app.mu.Lock()
	app.inputs = ""
	app.mu.Unlock()
	owner.RefreshControlInputs()
	waitInputs(t, v, "")
	// Another node, and a node that hosts nothing, change nothing.
	(&Node{}).RefreshControlInputs()
	owner.StopSessionHost()
	owner.RefreshControlInputs()
}

// What the phone takes can change before a request comes (the service
// connected while nobody asked). The request the app is told about must still
// be the one it reads back: the app drops a status whose revision is not the
// current one, and the person would never be asked.
func TestARequestAfterTheInputsChangedIsTheCurrentOne(t *testing.T) {
	app := &inputApp{}
	owner, viewerNode := &Node{}, &Node{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hostEvents := &controlEvents{events: make(chan session.ControlStatus, 16)}
	if err := owner.startSessionHostWithControlLookup(ln, "host", app, time.Second, func() []daemon.SessionPeer {
		return []daemon.SessionPeer{{Name: "viewer", IPv4: "127.0.0.1", PublicKey: fixturePeerKey}}
	}, hostEvents); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.StopSessionHost)
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	v, err := viewerNode.connectAuthorizedSessionControl(conn, "viewer", &viewerChecks{}, time.Second, func() []daemon.SessionPeer {
		return []daemon.SessionPeer{{Name: "host", IPv4: "127.0.0.1", PublicKey: fixturePeerKey}}
	}, &controlEvents{events: make(chan session.ControlStatus, 16)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Close)
	waitMobileControl(t, v, "available")
	app.mu.Lock()
	app.inputs = "touch,nav"
	app.mu.Unlock()
	if v.RequestControl() != nil {
		t.Fatal("request failed")
	}
	var told session.ControlStatus
	select {
	case told = <-hostEvents.events:
	case <-time.After(time.Second):
		t.Fatal("host heard no request")
	}
	var now session.ControlStatus
	if err := json.Unmarshal([]byte(owner.SessionControlStatus()), &now); err != nil {
		t.Fatal(err)
	}
	if told.State != "pending" || told.Revision != now.Revision {
		t.Fatalf("the app was told %+v, and reads %+v", told, now)
	}
	waitInputs(t, v, "touch,nav")
	if err := owner.DecideSessionControl(told.Session, told.Request, true); err != nil {
		t.Fatal(err)
	}
	waitMobileControl(t, v, "allowed")
}

// Two refreshes at once: one reads the app's old answer slowly while the app
// changes and the other reads the new one. The old answer is never set last.
func TestInputsAreNeverSetStale(t *testing.T) {
	app := &inputApp{inputs: "touch"}
	owner, v, _ := controlPair(t, app)
	waitInputs(t, v, "touch")
	gate, entered := make(chan struct{}), make(chan struct{})
	app.mu.Lock()
	app.gate, app.entered = gate, entered
	app.mu.Unlock()
	first, second := make(chan struct{}), make(chan struct{})
	go func() { owner.RefreshControlInputs(); close(first) }()
	<-entered
	app.mu.Lock()
	app.inputs = "touch,nav"
	app.mu.Unlock()
	go func() { owner.RefreshControlInputs(); close(second) }()
	time.Sleep(50 * time.Millisecond)
	close(gate)
	<-first
	<-second
	var st session.ControlStatus
	if err := json.Unmarshal([]byte(owner.SessionControlStatus()), &st); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(st.Inputs, ","); got != "touch,nav" {
		t.Fatalf("the phone says it takes %q, but the app said touch,nav last", got)
	}
	waitInputs(t, v, "touch,nav")
}
