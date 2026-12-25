package mobile

import (
	"errors"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/session"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionStopDoesNotCloseAnotherNodeHost(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	owner := &Node{}
	sessMu.Lock()
	hosting = &sessionHostRun{owner: owner, listener: ln}
	sessMu.Unlock()
	defer owner.StopSessionHost()
	other := &Node{}
	other.StopSessionHost()
	c, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal("unrelated node stopped another host:", err)
	}
	c.Close()
}

type ownerCallbacks struct {
	entered  chan struct{}
	release  chan struct{}
	captures atomic.Int32
	ends     atomic.Int32
}

func (c *ownerCallbacks) Capture() ([]byte, error)      { c.captures.Add(1); return nil, nil }
func (c *ownerCallbacks) ScreenWidth() int              { return 16 }
func (c *ownerCallbacks) ScreenHeight() int             { return 16 }
func (c *ownerCallbacks) SetQuality(int)                {}
func (c *ownerCallbacks) StartVideo(string, int) string { return "" }
func (c *ownerCallbacks) NextVideo(int) []byte          { return nil }
func (c *ownerCallbacks) SetVideoBitrate(int)           {}
func (c *ownerCallbacks) RequestKeyFrame()              {}
func (c *ownerCallbacks) StopVideo()                    {}
func (c *ownerCallbacks) Inject(string)                 {}
func (c *ownerCallbacks) AcceptSession(string) bool     { close(c.entered); <-c.release; return true }
func (c *ownerCallbacks) OnChat(string)                 {}
func (c *ownerCallbacks) OnFile(string, int64)          {}
func (c *ownerCallbacks) OnSessionEnd()                 { c.ends.Add(1) }
func (c *ownerCallbacks) ControlInputs() string         { return "" }

func TestSessionLateConsentCannotReviveStoppedHost(t *testing.T) {
	owner, other := &Node{}, &Node{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cb := &ownerCallbacks{entered: make(chan struct{}), release: make(chan struct{})}
	if err := startFixtureSessionHost(owner, ln, "fixture", cb, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	defer owner.StopSessionHost()
	sessMu.Lock()
	old := hosting
	sessMu.Unlock()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	result := make(chan error, 1)
	go func() {
		m, e := session.Dial(conn, "viewer")
		if m != nil {
			m.Close()
		}
		result <- e
	}()
	select {
	case <-cb.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("consent not entered")
	}
	owner.StopSessionHost()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("stopped pending consent accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("accepted connection leaked during consent")
	}
	replacement, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := startFixtureSessionHost(other, replacement, "new", cb, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	defer other.StopSessionHost()
	close(cb.release)
	select {
	case <-old.done:
	case <-time.After(time.Second):
		t.Fatal("old consent worker did not exit")
	}
	// A stale run cannot clear the replacement, including explicit old cleanup.
	owner.stopSessionRun(old)
	sessMu.Lock()
	current := hosting
	sessMu.Unlock()
	if current == nil || current.owner != other {
		t.Fatal("old run removed replacement")
	}
	c, err := net.DialTimeout("tcp", replacement.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if cb.captures.Load() != 0 || cb.ends.Load() != 0 {
		t.Fatal("late consent started capture")
	}
}

func TestSessionCloseRefusesNewListener(t *testing.T) {
	n, err := NewNode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	n.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := n.startSessionHost(ln, "closed", &ownerCallbacks{}); err == nil {
		t.Fatal("closed node hosted")
	}
	if c, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second); err == nil {
		c.Close()
		t.Fatal("rejected listener leaked")
	}
}

func TestSessionStopActiveHostClosesMux(t *testing.T) {
	owner := &Node{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cb := &ownerCallbacks{entered: make(chan struct{}), release: make(chan struct{})}
	close(cb.release)
	if err := startFixtureSessionHost(owner, ln, "fixture", cb, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	defer owner.StopSessionHost()
	sessMu.Lock()
	run := hosting
	sessMu.Unlock()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	m, err := session.Dial(conn, "viewer")
	if err != nil {
		conn.Close()
		t.Fatal(err)
	}
	defer m.Close()
	deadline := time.Now().Add(time.Second)
	for cb.captures.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if cb.captures.Load() == 0 {
		t.Fatal("actual session host never captured")
	}
	stopped := make(chan struct{})
	go func() { owner.StopSessionHost(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("active stop deadlock")
	}
	select {
	case <-m.Closed():
	case <-time.After(time.Second):
		t.Fatal("active mux leaked")
	}
	select {
	case <-run.done:
	case <-time.After(time.Second):
		t.Fatal("active worker leaked")
	}
	if cb.ends.Load() != 1 {
		t.Fatal("session end callback count", cb.ends.Load())
	}
}

type retryCallbacks struct {
	ownerCallbacks
	decisions atomic.Int32
}

func (c *retryCallbacks) AcceptSession(string) bool { return c.decisions.Add(1) > 1 }
func TestSessionHostSurvivesRefusedAndMalformedPeer(t *testing.T) {
	owner := &Node{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cb := &retryCallbacks{}
	if err := startFixtureSessionHost(owner, ln, "fixture", cb, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	defer owner.StopSessionHost()
	sessMu.Lock()
	run := hosting
	sessMu.Unlock()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(time.Second))
	if m, err := session.Dial(c, "viewer"); err == nil {
		m.Close()
		t.Fatal("refusal accepted")
	}
	c.Close()
	malformed, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal("refusal killed hosting:", err)
	}
	// Asked again at once, nobody here is bothered.
	c, err = net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(time.Second))
	var no *session.RefusedError
	if _, err := session.Dial(c, "viewer"); !errors.As(err, &no) || no.Reason != "refused" { // what the apps take for a no
		t.Fatalf("a viewer that was just refused was told %v", err)
	}
	c.Close()
	if n := cb.decisions.Load(); n != 1 {
		t.Fatalf("a viewer that was just refused had %d questions asked", n)
	}
	owner.viewRest.Cleared(fixturePeerKey) // the wait is over
	malformed.Write([]byte("invalid peer"))
	malformed.Close()
	c, err = net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal("malformed peer killed hosting:", err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	m, err := session.Dial(c, "viewer")
	if err != nil {
		t.Fatal("later approved peer failed:", err)
	}
	defer m.Close()
	owner.StopSessionHost()
	select {
	case <-run.done:
	case <-time.After(time.Second):
		t.Fatal("worker not stopped")
	}
	if cb.decisions.Load() != 2 {
		t.Fatal("unexpected consent count", cb.decisions.Load())
	}
}

func TestSessionSilentPeerDeadlineAndApprovedRecovery(t *testing.T) {
	owner := &Node{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cb := &retryCallbacks{}
	cb.decisions.Store(1)
	if err := startFixtureSessionHost(owner, ln, "fixture", cb, 40*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	defer owner.StopSessionHost()
	silent, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	silent.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := silent.Read(make([]byte, 1)); err == nil {
		t.Fatal("silent peer remained open")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("server did not enforce handshake deadline")
	}
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	m, err := session.Dial(conn, "viewer")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	// The short initial deadline must not leak into the active mux.
	time.Sleep(100 * time.Millisecond)
	select {
	case <-m.Closed():
		t.Fatal("handshake deadline leaked into active session")
	default:
	}
	owner.StopSessionHost()
}

type failingCaptureCallbacks struct{ ownerCallbacks }

func (c *failingCaptureCallbacks) AcceptSession(string) bool { return true }
func (c *failingCaptureCallbacks) Capture() ([]byte, error) {
	c.captures.Add(1)
	return nil, fmt.Errorf("fixture capture failure")
}

func TestSessionCaptureFailureCleansAndAcceptsNextViewer(t *testing.T) {
	owner := &Node{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cb := &failingCaptureCallbacks{}
	if err := startFixtureSessionHost(owner, ln, "fixture", cb, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	defer owner.StopSessionHost()
	for attempt := int32(1); attempt <= 2; attempt++ {
		conn, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
			conn.Close()
			t.Fatal(err)
		}
		m, err := session.Dial(conn, "viewer")
		if err != nil {
			t.Fatal(err)
		}
		session.ConnectViewer(m)
		select {
		case <-m.Closed():
		case <-time.After(2 * time.Second):
			m.Close()
			t.Fatal("capture failure did not end viewer")
		}
		deadline := time.Now().Add(time.Second)
		for {
			sessMu.Lock()
			run := hosting
			ready := run != nil && run.owner == owner && run.active == nil && !run.stopped
			sessMu.Unlock()
			if ready && cb.ends.Load() == attempt {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("owner cleanup/end callback missing: ends%d", cb.ends.Load())
			}
			time.Sleep(time.Millisecond)
		}
	}
	if cb.captures.Load() != 2 || cb.ends.Load() != 2 {
		t.Fatalf("unexpected callbacks: captures%d ends%d", cb.captures.Load(), cb.ends.Load())
	}
}

func startFixtureSessionHost(n *Node, ln net.Listener, name string, cb HostCallbacks, timeout time.Duration) error {
	return n.startSessionHostWithPeerLookup(ln, name, cb, timeout, func() []daemon.SessionPeer {
		return []daemon.SessionPeer{{Name: "viewer", IPv4: "127.0.0.1", PublicKey: fixturePeerKey}}
	})
}
