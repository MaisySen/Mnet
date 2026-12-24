// Package relay moves WireGuard packets between nodes that cannot reach
// each other directly, the same role DERP plays for Tailscale. Packets are
// already WireGuard encrypted, so the relay never sees plaintext.
//
// Wire protocol over one WebSocket:
//
//	client -> server: [32 byte destination pubkey][wireguard packet]
//	server -> client: [32 byte source pubkey][wireguard packet]
package relay

import (
	"encoding/base64"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// KeyLen is the raw size of a WireGuard public key.
	KeyLen = 32
	// MaxPacket bounds a single relayed datagram.
	MaxPacket = 2048

	// PingInterval is how often the hub pings every relay connection. A
	// client that has heard nothing for well over this long has lost the
	// path and should reconnect rather than wait for TCP to notice.
	PingInterval = 45 * time.Second

	writeWait = 10 * time.Second
	pongWait  = 60 * time.Second
	// A short, bounded wait absorbs scheduler bursts without unbounded
	// queues or holding the hub lock while a destination is slow.
	forwardQueueWait = 100 * time.Millisecond

	// QueueBytes bounds what waits for one connection: the screen pacer's
	// burst. A relayed session averages 125 KB/s but keeps up to two seconds
	// of that unused, and sends a picture whole (session.pacer), so an H.264
	// keyframe of 40 to 80 KB reaches the relay at link speed, in one burst.
	// The queue holds such a burst while the destination's writer is a
	// moment behind; dropped, the viewer's TCP stream would stall on
	// retransmissions at every keyframe. A burst over it waits
	// forwardQueueWait for the writer and is then dropped, as a full
	// network drops it.
	QueueBytes = 256 << 10
	// queuePackets bounds the count as well, which is what holds a queue of
	// small packets (acknowledgements, keepalives): QueueBytes of full
	// WireGuard packets is about 195.
	queuePackets = 256
	// HubQueueBytes bounds what all of a hub's queues hold together, so that
	// destinations that cannot keep up cannot fill the free host's memory
	// between them: past it a packet waits as for a full queue.
	HubQueueBytes = 64 << 20
	// batchBytes bounds what one write to the socket carries, and
	// keptBatch what a connection keeps of its batch buffer between writes.
	batchBytes = 64 << 10
	keptBatch  = 16 << 10
)

// pingEvery is PingInterval; tests shorten it.
var pingEvery = PingInterval

// keepAlive is the data frame sent with every ping.
var keepAlive = []byte{0}

// EncodeKey turns a raw 32 byte key into its standard base64 form.
func EncodeKey(raw []byte) string { return base64.StdEncoding.EncodeToString(raw) }

// DecodeKey parses a base64 WireGuard key.
func DecodeKey(s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != KeyLen {
		return nil, errors.New("bad wireguard key")
	}
	return b, nil
}

// Hub tracks the live relay connections of every node.
type Hub struct {
	mu    sync.Mutex
	conns map[string]*conn // network + NUL + public key -> connection
	// queued is what all queues hold together, at most maxQueued
	// (HubQueueBytes; tests lower it).
	queued    atomic.Int64
	maxQueued int64
	room      signal // fired when any queue frees bytes
	// ByNodeID lets the control server mark presence and clean up on delete.
	ByNodeID map[string]string // node ID -> scoped connection key
}

type queuedPacket struct {
	data    []byte
	allowed func() bool
}

func (p queuedPacket) permitted() bool { return p.allowed == nil || p.allowed() }

type conn struct {
	ws     *websocket.Conn
	send   chan queuedPacket
	done   chan struct{}
	once   sync.Once
	nodeID string
	// queued is the bytes waiting in send; room wakes a sender waiting for
	// some to leave. batch, when the socket came from Upgrade, lets the
	// writer send what is queued in one write.
	queued atomic.Int64
	room   signal
	batch  *batchConn
	// hub counts what this queue holds toward the hub's bound; nil in tests
	// that make a conn by hand.
	hub *Hub
}

// take counts n queued bytes, and give frees them.
func (c *conn) take(n int64) {
	c.queued.Add(n)
	if c.hub != nil {
		c.hub.queued.Add(n)
	}
}

func (c *conn) give(n int64) {
	c.queued.Add(-n)
	if c.hub != nil {
		c.hub.queued.Add(-n)
	}
}

// fits reports whether n more bytes may wait in this queue.
func (c *conn) fits(n int64) bool {
	if c.queued.Load()+n > QueueBytes {
		return false
	}
	return c.hub == nil || c.hub.queued.Load()+n <= c.hub.maxQueued
}

// drop frees what still waits in the queue of a closed connection: nothing
// writes it any more, and the hub's bound must not go on counting it.
func (c *conn) drop() {
	for {
		select {
		case p := <-c.send:
			c.give(int64(len(p.data)))
		default:
			c.room.fire()
			if c.hub != nil {
				c.hub.room.fire()
			}
			return
		}
	}
}

// queuedOne counts n bytes just queued. A send may win against the close of
// the connection and land after its last drop, so it looks once more.
func (c *conn) queuedOne(n int64) bool {
	c.take(n)
	select {
	case <-c.done:
		c.drop()
		return false
	default:
		return true
	}
}

func (c *conn) close() { c.once.Do(func() { close(c.done); c.ws.Close() }) }

// NewHub makes an empty hub.
func NewHub() *Hub {
	return &Hub{conns: map[string]*conn{}, ByNodeID: map[string]string{}, maxQueued: HubQueueBytes}
}

// Online reports whether a node currently holds a relay connection.
func (h *Hub) Online(pubkey string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.conns["\x00"+pubkey]
	return ok
}

// OnlineMap returns a pubkey -> online snapshot.
func (h *Hub) OnlineMap() map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]bool, len(h.conns))
	for k := range h.conns {
		if i := strings.IndexByte(k, 0); i >= 0 {
			k = k[i+1:]
		}
		out[k] = true
	}
	return out
}

// OnlineNodes returns node-ID presence without collapsing identical public
// keys belonging to different networks. It describes relay connections only,
// not direct-path connectivity or a device health check.
func (h *Hub) OnlineNodes() map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]bool, len(h.ByNodeID))
	for id, key := range h.ByNodeID {
		c := h.conns[key]
		if c == nil || c.nodeID != id {
			continue
		}
		select {
		case <-c.done:
			continue
		default:
			out[id] = true
		}
	}
	return out
}

// Attach registers a websocket for a node pubkey and pumps it until it
// dies. nodeID may be empty.
func (h *Hub) Attach(nodeID, pubkey string, ws *websocket.Conn, onPacket func(src, dst string, payload []byte)) {
	h.AttachScoped(nodeID, "", pubkey, ws, onPacket)
}

// AttachScoped isolates identical public keys and destinations by network.
func (h *Hub) AttachScoped(nodeID, scope, pubkey string, ws *websocket.Conn, onPacket func(src, dst string, payload []byte)) {
	h.AttachScopedChecked(nodeID, scope, pubkey, ws, nil, onPacket)
}

// AttachScopedChecked asks admitted once, after the connection is
// registered and before it is pumped, and drops the connection when the
// answer is no. The caller authorized the node before a network round trip
// (the WebSocket upgrade). A node removed in that gap has already had Detach
// run against nothing; because this check follows the registration, either
// it or a later Detach always sees the connection.
func (h *Hub) AttachScopedChecked(nodeID, scope, pubkey string, ws *websocket.Conn, admitted func() bool, onPacket func(src, dst string, payload []byte)) {
	key := scope + "\x00" + pubkey
	c := &conn{ws: ws, send: make(chan queuedPacket, queuePackets), done: make(chan struct{}), nodeID: nodeID, hub: h}
	c.batch, _ = ws.NetConn().(*batchConn)
	h.mu.Lock()
	if old := h.conns[key]; old != nil {
		old.close()
		if old.nodeID != "" {
			delete(h.ByNodeID, old.nodeID)
		}
	}
	h.conns[key] = c
	if nodeID != "" {
		h.ByNodeID[nodeID] = key
	}
	h.mu.Unlock()

	var writer sync.WaitGroup
	defer func() {
		c.close()
		writer.Wait()
		c.drop()
		h.mu.Lock()
		if h.conns[key] == c {
			delete(h.conns, key)
			if nodeID != "" {
				delete(h.ByNodeID, nodeID)
			}
		}
		h.mu.Unlock()
	}()
	if admitted != nil && !admitted() {
		return
	}
	writer.Add(1)
	// Gorilla permits one concurrent data writer. Ping and data share
	// this loop; closing the socket interrupts either a blocked read/write.
	go func() {
		defer writer.Done()
		defer c.close()
		t := time.NewTicker(pingEvery)
		defer t.Stop()
		for {
			select {
			case <-c.done:
				return
			case p := <-c.send:
				if c.writeQueued(p) != nil {
					return
				}
			case <-t.C:
				// A proxy in front of the hub may answer pings itself and never
				// pass them on. The client then hears nothing and reconnects.
				// A data frame always arrives; it is too short to be a packet,
				// so every client drops it and only notes that the path works.
				c.ws.SetWriteDeadline(time.Now().Add(writeWait))
				if err := c.ws.WriteMessage(websocket.BinaryMessage, keepAlive); err != nil {
					return
				}
				c.ws.SetWriteDeadline(time.Now().Add(writeWait))
				if err := c.ws.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			}
		}
	}()

	ws.SetReadLimit(MaxPacket + KeyLen + 16)
	ws.SetReadDeadline(time.Now().Add(pongWait))
	ws.SetPongHandler(func(string) error {
		ws.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})
	for {
		mt, msg, err := ws.ReadMessage()
		if err != nil {
			return
		}
		if mt != websocket.BinaryMessage || len(msg) < KeyLen+1 {
			continue
		}
		dst := EncodeKey(msg[:KeyLen])
		payload := msg[KeyLen:]
		if onPacket != nil {
			onPacket(pubkey, dst, payload)
			continue
		}
		h.ForwardScoped(scope, pubkey, dst, payload)
	}
}

// Detach drops the relay connection for a node, if any. Used when the
// node is deleted so a stale socket cannot keep receiving traffic.
func (h *Hub) Detach(nodeID string) {
	h.mu.Lock()
	pubkey, ok := h.ByNodeID[nodeID]
	var c *conn
	if ok {
		c = h.conns[pubkey]
	}
	h.mu.Unlock()
	if c != nil {
		c.close()
	}
}

// Forward hands a packet from src to dst. False when dst is offline.
func (h *Hub) Forward(src, dst string, payload []byte) bool {
	return h.ForwardScoped("", src, dst, payload)
}

func (h *Hub) ForwardScoped(scope, src, dst string, payload []byte) bool {
	return h.ForwardScopedChecked(scope, src, dst, payload, nil)
}

// ForwardScopedChecked revalidates queued traffic immediately before the
// destination write. Authorization may change during bounded queue pressure.
func (h *Hub) ForwardScopedChecked(scope, src, dst string, payload []byte, allowed func() bool) bool {
	if len(payload) == 0 || len(payload) > MaxPacket {
		return false
	}
	h.mu.Lock()
	c := h.conns[scope+"\x00"+dst]
	h.mu.Unlock()
	if c == nil {
		return false
	}
	srcRaw, err := DecodeKey(src)
	if err != nil {
		return false
	}
	frame := make([]byte, 0, KeyLen+len(payload))
	frame = append(frame, srcRaw...)
	frame = append(frame, payload...)
	return c.enqueue(queuedPacket{data: frame, allowed: allowed})
}

// enqueue queues p for the writer while the queue holds less than
// QueueBytes and queuePackets, and the hub less than its bound. Over any of
// them it waits up to forwardQueueWait for the writer to make room, never
// holding the hub lock, and then refuses.
func (c *conn) enqueue(p queuedPacket) bool {
	n := int64(len(p.data))
	if c.fits(n) {
		select {
		case <-c.done:
			return false
		case c.send <- p:
			return c.queuedOne(n)
		default:
		}
	}
	timer := time.NewTimer(forwardQueueWait)
	defer timer.Stop()
	for {
		// Taken before room is looked at, so that room made after the look
		// still wakes this sender.
		room := c.room.wait()
		var hubRoom <-chan struct{}
		if c.hub != nil {
			hubRoom = c.hub.room.wait()
		}
		send := c.send
		if !c.fits(n) {
			send = nil // wait for room instead
		}
		select {
		case <-c.done:
			return false
		case send <- p:
			return c.queuedOne(n)
		case <-room:
		case <-hubRoom:
		case <-timer.C:
			return false // bounded backpressure, never stall another peer indefinitely
		}
	}
}

// signal wakes every goroutine waiting on it at once.
type signal struct {
	mu sync.Mutex
	ch chan struct{}
}

func (s *signal) wait() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ch == nil {
		s.ch = make(chan struct{})
	}
	return s.ch
}

func (s *signal) fire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ch != nil {
		close(s.ch)
		s.ch = nil
	}
}

// writeQueued writes first and whatever else is queued, up to batchBytes,
// as one write to the socket. Each packet stays one WebSocket message: a
// client reads one packet from each and drops a longer message.
func (c *conn) writeQueued(first queuedPacket) error {
	c.batch.hold()
	err := c.writePacket(first)
	for size := len(first.data); err == nil && size < batchBytes; {
		select {
		case p := <-c.send:
			size += len(p.data)
			err = c.writePacket(p)
			continue
		default:
		}
		break
	}
	if ferr := c.batch.flush(); err == nil {
		err = ferr
	}
	c.room.fire()
	if c.hub != nil {
		c.hub.room.fire()
	}
	return err
}

func (c *conn) writePacket(p queuedPacket) error {
	c.give(int64(len(p.data)))
	if !p.permitted() {
		return nil
	}
	select {
	case <-c.done:
		return net.ErrClosed
	default:
	}
	c.ws.SetWriteDeadline(time.Now().Add(writeWait))
	return c.ws.WriteMessage(websocket.BinaryMessage, p.data)
}
