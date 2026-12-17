package session

import (
	"encoding/json"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/compat0100"
)

// The released apps read the new hello, and their own says nothing about a
// confirmed user.
func TestHelloWithAndWithoutConfirmedUser(t *testing.T) {
	b, _ := json.Marshal(Hello{Version: protoVersion, NodeName: "phone", Want: "screen", ControlV1: true, UserVerified: true})
	var old compat0100.Hello
	if err := json.Unmarshal(b, &old); err != nil || old.NodeName != "phone" || !old.ControlV1 || old.Version != protoVersion {
		t.Fatalf("version 0.10.0 reads %+v: %v", old, err)
	}
	b, _ = json.Marshal(compat0100.Hello{Version: protoVersion, NodeName: "phone", Want: "screen", ControlV1: true})
	var now Hello
	if err := json.Unmarshal(b, &now); err != nil || now.UserVerified {
		t.Fatalf("an old hello reads %+v: %v", now, err)
	}
	if b, _ = json.Marshal(Hello{}); string(b) != `{"version":0,"nodeName":"","want":""}` {
		t.Fatalf("an unconfirmed hello changed: %s", b)
	}
	for _, verified := range []bool{false, true} {
		a, z := net.Pipe()
		got := make(chan bool, 1)
		go Accept(z, "host", func(h Hello, _ net.Addr) (bool, string) { got <- h.UserVerified; return false, "no" })
		DialVerified(a, "viewer", nil, true, verified)
		if <-got != verified {
			t.Fatalf("sent %v, received the opposite", verified)
		}
	}
}

func grantedPair(t *testing.T, granted func() bool) (*HostControl, *ViewerControl, *atomic.Int32) {
	t.Helper()
	a, z := net.Pipe()
	asked := &atomic.Int32{}
	host := NewGrantedHostControl(func(st ControlStatus) {
		if st.State == "pending" {
			asked.Add(1)
		}
	}, granted)
	viewer := NewViewerControl(nil)
	accepted := make(chan *Mux, 1)
	go func() {
		m, _ := Accept(z, "host", func(Hello, net.Addr) (bool, string) { return true, "" })
		accepted <- m
	}()
	vm, err := DialWithControl(a, "viewer", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	hm := <-accepted
	t.Cleanup(func() { vm.Close(); hm.Close() })
	ConnectViewerWithOptions(vm, ViewerOptions{Control: viewer})
	host.Start(hm)
	return host, viewer, asked
}

func reaches(t *testing.T, c *ViewerControl, state string) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); c.Snapshot().State != state; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("control is %q, want %q", c.Snapshot().State, state)
		}
	}
}

// For a viewer always allowed to control the channel starts allowed, without
// the viewer's app or anyone at the host doing anything. Once someone at the
// host takes it back, the next request is asked about.
func TestGrantedControlStartsAllowedUntilTakenBack(t *testing.T) {
	var grant atomic.Bool
	grant.Store(true)
	host, viewer, asked := grantedPair(t, grant.Load)
	reaches(t, viewer, "allowed")
	if viewer.Withdraw() != nil {
		t.Fatal("cannot give it back")
	}
	reaches(t, viewer, "declined")
	time.Sleep(20 * time.Millisecond)
	if err := viewer.Request(); err != nil {
		t.Fatal(err)
	}
	reaches(t, viewer, "allowed")
	if asked.Load() != 0 {
		t.Fatal("someone was asked")
	}
	st := host.Snapshot()
	if err := host.Revoke(st.Session, st.Request); err != nil {
		t.Fatal(err)
	}
	reaches(t, viewer, "revoked")
	if err := viewer.Request(); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(3 * time.Second); asked.Load() != 1; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("given again without asking after it was taken back")
		}
	}
	if viewer.Snapshot().State == "allowed" {
		t.Fatal("allowed")
	}
}

func TestGrantIsAskedAboutEveryTime(t *testing.T) {
	_, viewer, asked := grantedPair(t, func() bool { return false })
	for end := time.Now().Add(3 * time.Second); asked.Load() != 1; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("nobody was asked")
		}
	}
	if st := viewer.Snapshot().State; st != "pending" {
		t.Fatalf("control is %q", st)
	}
}

func TestWhoEndedTheSession(t *testing.T) {
	pair := func() (*Mux, *Mux, net.Conn) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		out := make(chan *Mux, 1)
		go func() {
			m, _ := Listen(ln, "host", func(Hello, net.Addr) (bool, string) { return true, "" })
			out <- m
		}()
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		v, err := Dial(conn, "viewer")
		if err != nil {
			t.Fatal(err)
		}
		return <-out, v, conn
	}
	h, v, _ := pair()
	v.Close()
	<-h.Closed()
	if !h.PeerEnded() {
		t.Error("a viewer that left counts as lost")
	}
	h, v, conn := pair()
	conn.(*net.TCPConn).SetLinger(0) // leaves with a reset
	v.Close()
	<-h.Closed()
	if !h.PeerEnded() {
		t.Error("a viewer that left with something unread counts as lost")
	}
	h, v, _ = pair()
	h.Close()
	if h.PeerEnded() {
		t.Error("ended here, but the viewer is named")
	}
	v.Close()
	h, v, _ = pair()
	h.Keepalive(10*time.Millisecond, time.Nanosecond)
	<-h.Closed()
	if h.PeerEnded() {
		t.Error("a silent path counts as the viewer leaving")
	}
	v.Close()
	if endedByPeer(&net.OpError{Err: timeoutError{}}) || !endedByPeer(io.EOF) {
		t.Error("timeout or end of stream")
	}
}

type timeoutError struct{}

func (timeoutError) Error() string { return "i/o timeout" }
func (timeoutError) Timeout() bool { return true }
