package relay

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"fintex.au/mnet/internal/session"
)

// The relay carries screen video at about the rate a relayed session is
// held to. What waits for one connection is about a tenth of a second of
// that: more would be delay, and a sender over it is the sender's to pace.
func TestTheQueueHoldsAboutATenthOfASecondOfTheScreenAllowance(t *testing.T) {
	if QueueBytes != session.RelayedScreenBytesPerSecond/10 {
		t.Fatalf("QueueBytes %d, a tenth of a second of %d bytes a second is %d", QueueBytes, session.RelayedScreenBytesPerSecond, session.RelayedScreenBytesPerSecond/10)
	}
	if QueueBytes < 4*(KeyLen+MaxPacket) {
		t.Fatalf("QueueBytes %d holds fewer than four of the largest packets", QueueBytes)
	}
}

// heldRelay is one hub connection whose writer does not start until
// release is called: what is forwarded before waits in its queue.
type heldRelay struct {
	h       *Hub
	key     string
	client  *websocket.Conn
	release func()
	c       *conn
}

func newHeldRelay(t *testing.T) *heldRelay {
	t.Helper()
	h := NewHub()
	key := EncodeKey(bytes.Repeat([]byte{4}, KeyLen))
	hold := make(chan struct{})
	registered := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := Upgrade(&websocket.Upgrader{}, w, r)
		if err != nil {
			return
		}
		h.AttachScopedChecked("node", "net", key, ws, func() bool {
			close(registered)
			<-hold
			return true
		}, nil)
	}))
	t.Cleanup(srv.Close)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	<-registered
	h.mu.Lock()
	c := h.conns["net\x00"+key]
	h.mu.Unlock()
	if c.batch == nil {
		t.Fatal("Upgrade did not give the hub a socket it can batch")
	}
	var once bool
	return &heldRelay{h: h, key: key, client: client, c: c, release: func() {
		if !once {
			once = true
			close(hold)
		}
	}}
}

func numbered(i, size int) []byte {
	p := make([]byte, size)
	p[0] = 4
	binary.BigEndian.PutUint32(p[4:], uint32(i))
	return p
}

func (r *heldRelay) read(t *testing.T, n, size int) {
	t.Helper()
	for i := 0; i < n; i++ {
		r.client.SetReadDeadline(time.Now().Add(2 * time.Second))
		kind, msg, err := r.client.ReadMessage()
		if err != nil {
			t.Fatalf("packet %d of %d: %v", i, n, err)
		}
		if kind != websocket.BinaryMessage || len(msg) != KeyLen+size || binary.BigEndian.Uint32(msg[KeyLen+4:]) != uint32(i) {
			t.Fatalf("packet %d of %d arrived as %d bytes, number %d", i, n, len(msg), binary.BigEndian.Uint32(msg[KeyLen+4:]))
		}
	}
}

// A keyframe is a burst of full packets. What is queued when the writer
// runs leaves in one write to the socket, not one write a packet: on the
// free host's fraction of a CPU each write is time the relay does not have.
// Each packet is still its own WebSocket message, as every client reads.
func TestABurstLeavesInOneWrite(t *testing.T) {
	r := newHeldRelay(t)
	const n, size = 9, 1200
	for i := 0; i < n; i++ {
		if !r.h.ForwardScoped("net", r.key, r.key, numbered(i, size)) {
			t.Fatalf("packet %d of a burst within the queue was refused", i)
		}
	}
	before := r.c.batch.writes.Load()
	r.release()
	r.read(t, n, size)
	if writes := r.c.batch.writes.Load() - before; writes != 1 {
		t.Fatalf("%d packets took %d writes", n, writes)
	}
}

// A destination that cannot keep up holds at most its queue. A sender over
// it waits a moment for the writer, then the packet is dropped as a full
// network would drop it; what was queued still arrives, in order.
func TestAStalledDestinationHoldsAtMostItsQueue(t *testing.T) {
	r := newHeldRelay(t)
	const size = 1200
	accepted := 0
	var refusal time.Duration
	for {
		start := time.Now()
		if !r.h.ForwardScoped("net", r.key, r.key, numbered(accepted, size)) {
			refusal = time.Since(start)
			break
		}
		accepted++
		if accepted > 1000 {
			t.Fatal("the queue has no bound")
		}
	}
	if queued := accepted * (KeyLen + size); queued > QueueBytes || queued+KeyLen+size <= QueueBytes {
		t.Fatalf("%d bytes queued before a refusal; the queue holds %d", queued, QueueBytes)
	}
	if refusal < forwardQueueWait/2 || refusal > time.Second {
		t.Fatalf("the refusal came after %v; the sender waits about %v", refusal, forwardQueueWait)
	}
	r.release()
	r.read(t, accepted, size)
}

// Small packets (acknowledgements, keepalives) are counted by their bytes
// too, so a queue of them is not cut at a count meant for full ones.
func TestSmallPacketsFillTheQueueByTheirSize(t *testing.T) {
	r := newHeldRelay(t)
	const size = 60
	want := QueueBytes / (KeyLen + size)
	for i := 0; i < want; i++ {
		if !r.h.ForwardScoped("net", r.key, r.key, numbered(i, size)) {
			t.Fatalf("small packet %d of %d was refused", i, want)
		}
	}
	r.release()
	r.read(t, want, size)
}
