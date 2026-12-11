package session

import (
	"testing"
	"time"
)

// The read loop answered PING with a blocking send. A peer that stops reading
// fills the outbound queue; its next PING then parked the read loop inside
// that send, so nothing it sent afterwards (input withdrawal, stream resets,
// chat) was read until the keepalive deadline closed the session. A PONG that
// cannot be queued is skipped: the read loop must keep reading.
func TestPingWithFullOutboundQueueDoesNotStallReadLoop(t *testing.T) {
	m, peer := fullKeepaliveQueue(t)
	opened := make(chan Stream, 1)
	m.OnStream(func(s Stream) { opened <- s })
	wrote := make(chan error, 1)
	go func() {
		err := writeFrame(peer, Frame{StreamID: StreamControl, Type: msgPing, Priority: PriInteractive, Payload: make([]byte, 8)})
		if err == nil {
			err = writeFrame(peer, Frame{StreamID: StreamChat, Type: msgOpen, Priority: PriChat, Payload: []byte(`{}`)})
		}
		wrote <- err
	}()
	select {
	case s := <-opened:
		if s.ID != StreamChat {
			t.Fatalf("unexpected stream %d", s.ID)
		}
	case <-m.Closed():
		t.Fatal("session closed instead of reading past the PING")
	case <-time.After(2 * time.Second):
		t.Fatal("read loop stalled answering a PING while the outbound queue was full")
	}
	if err := <-wrote; err != nil {
		t.Fatal(err)
	}
	m.wmu.Lock()
	queued := m.queuedBytes
	m.wmu.Unlock()
	if queued != maxQueuedBytes {
		t.Fatalf("skipped PONG changed the saturated queue: %d", queued)
	}
}

// With capacity available a PING is still answered with its payload.
func TestPingIsAnsweredWhenOutboundCapacityExists(t *testing.T) {
	client, host := pipe(t)
	defer client.Close()
	defer host.Close()
	if client.RTT() != 0 {
		t.Fatal("RTT measured before any ping")
	}
	client.Keepalive(5*time.Millisecond, time.Second)
	deadline := time.Now().Add(2 * time.Second)
	for client.RTT() <= 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if client.RTT() <= 0 {
		t.Fatal("PING was not answered")
	}
}
