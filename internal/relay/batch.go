package relay

import (
	"bufio"
	"net"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/gorilla/websocket"
)

// Batched writes. Every relayed packet is one WebSocket message, which is
// what every client reads, and gorilla writes each message to the socket
// on its own. A burst of video is then one system call a packet, on a host
// that has a fraction of a CPU. The hub's writer instead holds the socket's
// writes while it writes what is queued, and sends it all in one write.
//
// The holding sits below gorilla: gorilla still frames and orders every
// message under its own write lock, including a pong it sends from the read
// side while a batch is held, which simply leaves with the batch.

// Upgrade is u.Upgrade for a relay connection: the socket it gives the hub
// can batch its writes. A connection upgraded any other way still works,
// one write a packet.
func Upgrade(u *websocket.Upgrader, w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	return u.Upgrade(&batchWriter{ResponseWriter: w}, r, nil)
}

// batchWriter hands gorilla a batchConn when it takes over the connection.
type batchWriter struct{ http.ResponseWriter }

func (b *batchWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, rw, err := http.NewResponseController(b.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	return &batchConn{Conn: c}, rw, nil
}

func (b *batchWriter) Unwrap() http.ResponseWriter { return b.ResponseWriter }

// batchConn is a net.Conn whose writes can be held and sent as one.
type batchConn struct {
	net.Conn
	mu      sync.Mutex
	holding bool
	buf     []byte
	writes  atomic.Int64 // writes to the socket, for tests
}

func (c *batchConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.holding {
		c.buf = append(c.buf, p...)
		return len(p), nil
	}
	c.writes.Add(1)
	return c.Conn.Write(p)
}

// hold keeps the writes that follow until flush. Nil-safe: a connection
// without batching writes each message at once.
func (c *batchConn) hold() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.holding = true
	c.mu.Unlock()
}

// flush sends what was held in one write and stops holding.
func (c *batchConn) flush() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.holding = false
	if len(c.buf) == 0 {
		return nil
	}
	c.writes.Add(1)
	_, err := c.Conn.Write(c.buf)
	if cap(c.buf) > keptBatch {
		c.buf = nil // a burst's buffer is not kept by a connection gone quiet
	} else {
		c.buf = c.buf[:0]
	}
	return err
}
