package session

import (
	"encoding/binary"
	"net"
	"testing"
	"time"
)

// lagPeer is the far end of a mux, by hand: it reads pings and answers when told.
func lagPeer(t *testing.T) (*Mux, net.Conn, chan Frame) {
	t.Helper()
	a, b := net.Pipe()
	m := newMux(a, StreamFile+1)
	m.start()
	t.Cleanup(func() { m.Close(); b.Close() })
	pings := make(chan Frame, 16)
	go func() {
		for {
			f, err := readFrame(b)
			if err != nil {
				return
			}
			if f.Type == msgPing {
				pings <- f
			}
		}
	}()
	return m, b, pings
}

func lagPing(t *testing.T, pings chan Frame) Frame {
	t.Helper()
	select {
	case f := <-pings:
		return f
	case <-time.After(5 * time.Second):
		t.Fatal("no ping")
		return Frame{}
	}
}

func TestLagGrowsUntilTheFarEndAnswers(t *testing.T) {
	m, peer, pings := lagPeer(t)
	if lag := m.Lag(); lag != 0 {
		t.Fatalf("lag %v before anything was asked", lag)
	}
	ping := lagPing(t, pings)
	time.Sleep(30 * time.Millisecond)
	if lag := m.Lag(); lag < 30*time.Millisecond {
		t.Fatalf("lag %v after 30 ms without an answer", lag)
	}
	select {
	case <-pings:
		t.Fatal("asked again at once")
	case <-time.After(30 * time.Millisecond):
	}
	// The answer to something older says nothing of this question.
	old := binary.BigEndian.AppendUint64(nil, binary.BigEndian.Uint64(ping.Payload)-1)
	for _, payload := range [][]byte{old, nil} {
		if err := writeFrame(peer, Frame{StreamID: StreamControl, Type: msgPong, Priority: PriInteractive, Payload: payload}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(20 * time.Millisecond)
	if m.Lag() < 50*time.Millisecond {
		t.Fatal("an older answer counted")
	}
	if err := writeFrame(peer, Frame{StreamID: StreamControl, Type: msgPong, Priority: PriInteractive, Payload: ping.Payload}); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); m.Lag() >= 50*time.Millisecond; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the answer did not count")
		}
	}
	lagPing(t, pings) // and the next question went out
}

// A peer may skip an answer when it has no room for it. That must not look
// like a lost link for ever.
func TestLagAsksAgainWhenNoAnswerComes(t *testing.T) {
	m, peer, pings := lagPeer(t)
	m.Lag()
	lagPing(t, pings)
	time.Sleep(lagAskAgain + 20*time.Millisecond)
	if m.Lag() < lagAskAgain {
		t.Fatal("the first question was forgotten")
	}
	again := lagPing(t, pings)
	if err := writeFrame(peer, Frame{StreamID: StreamControl, Type: msgPong, Priority: PriInteractive, Payload: again.Payload}); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); m.Lag() >= lagAskAgain; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the second answer did not count")
		}
	}
}
