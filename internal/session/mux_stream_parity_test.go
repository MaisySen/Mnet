package session

import (
	"encoding/json"
	"testing"
	"time"
)

// Each side allocates dynamic stream ids from its own parity so both can open
// without coordination. Nothing stopped the peer from sending OPEN for an id
// in the local side's range first: it was dispatched as a peer stream, and the
// next local Open() then took the same id and replaced its table entry, so two
// owners shared one stream. An id the local side has not allocated yet is a
// protocol error and ends the session.
func TestPeerCannotOpenAStreamIDTheLocalSideAllocates(t *testing.T) {
	client, host := pipe(t)
	defer client.Close()
	defer host.Close()
	incoming := make(chan Stream, 4)
	host.OnStream(func(s Stream) { incoming <- s })
	// The host allocates 5, 7, 9...; the client claims 5 before the host does.
	if err := client.send(StreamFile+1, msgOpen, PriBulk, []byte(`{"name":"claimed","size":1}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-incoming:
		local, err := host.Open(PriBulk, json.RawMessage(`{}`))
		t.Fatalf("peer opened id %d in the host's range; the host's own Open then returned id %d (%v)", s.ID, local.ID, err)
	case <-host.Closed():
	case <-time.After(2 * time.Second):
		t.Fatal("wrong-parity OPEN neither refused nor dispatched")
	}
	if _, err := host.Open(PriBulk, json.RawMessage(`{}`)); err == nil {
		t.Fatal("stream opened on a session ended for a protocol error")
	}
}

// The peer's own parity keeps working, in both directions.
func TestPeerOpensInItsOwnStreamRange(t *testing.T) {
	client, host := pipe(t)
	defer client.Close()
	defer host.Close()
	atHost, atClient := make(chan Stream, 1), make(chan Stream, 1)
	host.OnStream(func(s Stream) { atHost <- s })
	client.OnStream(func(s Stream) { atClient <- s })
	fromClient, err := client.Open(PriBulk, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	fromHost, err := host.Open(PriBulk, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		got  chan Stream
		want uint32
	}{{atHost, fromClient.ID}, {atClient, fromHost.ID}} {
		select {
		case s := <-c.got:
			if s.ID != c.want {
				t.Fatalf("stream %d arrived as %d", c.want, s.ID)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("stream %d was not delivered", c.want)
		}
	}
	if fromClient.ID%2 == fromHost.ID%2 {
		t.Fatalf("both sides allocated the same parity: %d and %d", fromClient.ID, fromHost.ID)
	}
}

// A reply can still be in flight when the local side gives up on a stream it
// opened: the peer's first DATA is preceded by an implicit OPEN echo. That
// late echo is not a new peer stream and not a protocol error. It is ignored,
// with its data, and the session continues.
func TestLateOpenEchoForAReleasedLocalStreamIsIgnored(t *testing.T) {
	client, host := pipe(t)
	defer client.Close()
	defer host.Close()
	incoming := make(chan Stream, 4)
	host.OnStream(func(s Stream) { incoming <- s })
	local, err := host.Open(PriBulk, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	local.release()
	if err := client.SendBytes(local.ID, PriBulk, []byte("late reply")); err != nil {
		t.Fatal(err)
	}
	// A following stream in the client's own range proves the echo was read.
	next, err := client.Open(PriBulk, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-incoming:
		if s.ID != next.ID {
			t.Fatalf("late echo for released local stream %d was dispatched as a peer stream (got %d)", local.ID, s.ID)
		}
	case <-host.Closed():
		t.Fatal("late echo for a released local stream ended the session")
	case <-time.After(2 * time.Second):
		t.Fatal("following stream was not delivered")
	}
	host.streamMu.Lock()
	_, retained := host.streams[local.ID]
	host.streamMu.Unlock()
	if retained || host.inboundBytes.Load() != 0 {
		t.Fatalf("late echo retained state: entry=%v bytes=%d", retained, host.inboundBytes.Load())
	}
}
