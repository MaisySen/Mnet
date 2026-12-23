package relay

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"fintex.au/mnet/internal/session"
)

// The screen pacer of a relayed session averages 125 KB/s but keeps up to
// two seconds of that unused (paceBurst in internal/session/pace.go), and a
// picture is sent whole: an H.264 keyframe of 40 to 80 KB leaves the phone
// at link speed and reaches the relay as one burst. What waits for one
// connection holds that burst, so a writer that is a moment behind drops
// nothing of a keyframe; dropped, the viewer's TCP stream stalls on
// retransmissions at every keyframe.
func TestTheQueueHoldsTheScreenPacersBurst(t *testing.T) {
	if burst := 2 * session.RelayedScreenBytesPerSecond; QueueBytes < burst {
		t.Fatalf("QueueBytes %d is less than the pacer's burst of %d bytes", QueueBytes, burst)
	}
	if QueueBytes > 256<<10 {
		t.Fatalf("QueueBytes %d is more than 256 KB a connection", QueueBytes)
	}
	// The count bound must not cut a burst of full WireGuard packets short
	// of the byte bound: a 1280-byte packet is 1312 bytes on the wire and
	// the relay frame adds the key.
	if full := QueueBytes / (KeyLen + 1312); queuePackets < full {
		t.Fatalf("queuePackets %d is fewer than the %d full packets QueueBytes holds", queuePackets, full)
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
	return newHeldRelayOn(t, NewHub(), 4)
}

// newHeldRelayOn attaches a held connection for the key made of seed.
func newHeldRelayOn(t *testing.T, h *Hub, seed byte) *heldRelay {
	t.Helper()
	key := EncodeKey(bytes.Repeat([]byte{seed}, KeyLen))
	hold := make(chan struct{})
	registered := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := Upgrade(&websocket.Upgrader{}, w, r)
		if err != nil {
			return
		}
		h.AttachScopedChecked("node-"+key, "net", key, ws, func() bool {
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
	r := &heldRelay{h: h, key: key, client: client, c: c, release: func() {
		if !once {
			once = true
			close(hold)
		}
	}}
	t.Cleanup(r.release)
	return r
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

// Small packets (acknowledgements, keepalives) are bounded by their count:
// a queue of them is held to queuePackets, far below QueueBytes.
func TestSmallPacketsAreBoundedByTheirCount(t *testing.T) {
	r := newHeldRelay(t)
	const size = 60
	for i := 0; i < queuePackets; i++ {
		if !r.h.ForwardScoped("net", r.key, r.key, numbered(i, size)) {
			t.Fatalf("small packet %d of %d was refused", i, queuePackets)
		}
	}
	if r.h.ForwardScoped("net", r.key, r.key, numbered(queuePackets, size)) {
		t.Fatalf("more than %d packets were queued", queuePackets)
	}
	r.release()
	r.read(t, queuePackets, size)
}

// A keyframe of 80 KB, in WireGuard packets of full size, arrives at the
// relay in one burst while the writer of its destination is busy. All of
// it is kept and arrives in order.
func TestAKeyframeBurstIsKeptWhileTheWriterIsBusy(t *testing.T) {
	r := newHeldRelay(t)
	const size = 1312 // a WireGuard transport packet carrying 1280 bytes
	n := (80<<10 + size - 1) / size
	for i := 0; i < n; i++ {
		start := time.Now()
		if !r.h.ForwardScoped("net", r.key, r.key, numbered(i, size)) {
			t.Fatalf("packet %d of an 80 KB keyframe (%d packets) was dropped", i, n)
		}
		if took := time.Since(start); took > forwardQueueWait/2 {
			t.Fatalf("packet %d of the keyframe waited %v for room", i, took)
		}
	}
	r.release()
	r.read(t, n, size)
}

// Many connections whose destinations cannot keep up hold at most
// HubQueueBytes between them, so the free host's memory is not theirs to
// fill: past it a packet waits a moment, as for a full queue, and is dropped.
func TestTheHubBoundsWhatAllItsQueuesHold(t *testing.T) {
	h := NewHub()
	h.maxQueued = 400 << 10 // more than one connection's queue
	const frame = KeyLen + 1312
	var held []*heldRelay
	total := 0
	for seed := byte(10); seed < 20; seed++ {
		r := newHeldRelayOn(t, h, seed)
		held = append(held, r)
		mine := 0
		for h.ForwardScoped("net", r.key, r.key, numbered(mine/frame, frame-KeyLen)) {
			mine += frame
		}
		total += mine
		if mine+frame <= QueueBytes {
			break // refused before its own queue was full: the hub's bound
		}
	}
	if len(held) != 2 || total > int(h.maxQueued) || total+frame <= int(h.maxQueued) {
		t.Fatalf("%d bytes queued across %d connections; one holds %d, the hub %d", total, len(held), QueueBytes, h.maxQueued)
	}
	for _, r := range held {
		// Read, or a writer stops where the system's socket buffer is full.
		go func() {
			for {
				if _, _, err := r.client.ReadMessage(); err != nil {
					return
				}
			}
		}()
		r.release()
	}
	// What leaves frees the hub's budget again.
	deadline := time.Now().Add(2 * time.Second)
	for h.queued.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d bytes still counted after every writer ran", h.queued.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Two devices send to one viewer whose queue is full. When its writer makes
// room, both get in: neither is left to wait out forwardQueueWait and drop
// its packet while there is room.
func TestEverySenderWaitingForRoomIsWoken(t *testing.T) {
	r := newHeldRelay(t)
	const size = 1312
	frames := 0
	for (frames+1)*(KeyLen+size) <= QueueBytes {
		if !r.h.ForwardScoped("net", r.key, r.key, numbered(frames, size)) {
			t.Fatalf("packet %d of a queue that has room was refused", frames)
		}
		frames++
	}
	results := make(chan bool, 2)
	for i := 0; i < 2; i++ {
		go func(i int) { results <- r.h.ForwardScoped("net", r.key, r.key, numbered(frames+i, size)) }(i)
	}
	time.Sleep(20 * time.Millisecond) // both are waiting for room
	r.release()
	for i := 0; i < 2; i++ {
		if !<-results {
			t.Fatal("a sender waiting for room was not woken when the writer made it")
		}
	}
}

// What a connection still had queued when it ended leaves the hub's bound
// with it, also when senders are queueing as it closes. Counted for ever, it
// would fill the bound a little with every phone that loses its network, until
// the relay refused every packet.
func TestAConnectionThatEndsFreesWhatItHeld(t *testing.T) {
	for round := 0; round < 20; round++ {
		h := NewHub()
		r := newHeldRelayOn(t, h, 30)
		var senders sync.WaitGroup
		for s := 0; s < 4; s++ {
			senders.Add(1)
			go func() {
				defer senders.Done()
				for i := 0; i < queuePackets; i++ {
					r.c.enqueue(queuedPacket{data: numbered(i, 60)})
				}
			}()
		}
		for h.queued.Load() == 0 {
			time.Sleep(time.Millisecond)
		}
		r.c.close()
		r.release()
		senders.Wait()
		deadline := time.Now().Add(2 * time.Second)
		for h.queued.Load() != 0 {
			if time.Now().After(deadline) {
				t.Fatalf("round %d: %d bytes still counted for a connection that ended", round, h.queued.Load())
			}
			time.Sleep(time.Millisecond)
		}
	}
}
