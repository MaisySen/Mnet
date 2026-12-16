package session

import (
	"net"
	"testing"
	"time"
)

func waitClosed(t *testing.T, m *Mux) {
	t.Helper()
	select {
	case <-m.Closed():
	case <-time.After(2 * time.Second):
		t.Fatal("the session did not close")
	}
}

// A session the other side closed is told apart from one this side closed
// or gave up on: a viewer says that the host stopped sharing only when the
// host ended it.
func TestASessionKnowsWhetherTheOtherSideClosedIt(t *testing.T) {
	a, b := net.Pipe()
	near, far := newMux(a, StreamFile), newMux(b, StreamFile+1)
	near.start()
	far.start()
	far.Close()
	waitClosed(t, near)
	if !near.ClosedByPeer() {
		t.Fatal("the other side closed the session and this side does not know")
	}
	if far.ClosedByPeer() {
		t.Fatal("the side that closed the session counts it as closed by the other")
	}
}

func TestASessionThisSideGaveUpOnIsNotClosedByThePeer(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	// The other side never answers: the keepalive gives up.
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := b.Read(buf); err != nil {
				return
			}
		}
	}()
	m := newMux(a, StreamFile)
	m.start()
	m.Keepalive(5*time.Millisecond, 30*time.Millisecond)
	waitClosed(t, m)
	if m.ClosedByPeer() {
		t.Fatal("a silent path counts as the other side closing the session")
	}
}
