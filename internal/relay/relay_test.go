package relay

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestReplacementWhileForwarding(t *testing.T) {
	h := NewHub()
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	var handlers sync.WaitGroup
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		handlers.Add(1)
		defer handlers.Done()
		h.Attach("node", key, ws, nil)
	}))
	defer srv.Close()
	done := make(chan struct{})
	var forwarding sync.WaitGroup
	forwarding.Add(1)
	go func() {
		defer forwarding.Done()
		for {
			select {
			case <-done:
				return
			default:
				h.Forward(key, key, []byte("packet"))
			}
		}
	}()
	defer func() { close(done); forwarding.Wait() }()
	var prev *websocket.Conn
	defer func() {
		if prev != nil {
			prev.Close()
		}
	}()
	for i := 0; i < 30; i++ {
		c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		mt, payload, err := c.ReadMessage()
		if err != nil {
			c.Close()
			t.Fatal(err)
		}
		if mt != websocket.BinaryMessage || len(payload) != KeyLen+6 {
			c.Close()
			t.Fatalf("bad packet: %d %d", mt, len(payload))
		}
		// Leave the previous connection open until replaced, to exercise
		// replacement concurrent with forwarding, without closing send queues.
		if prev != nil {
			prev.Close()
		}
		prev = c
		if i == 29 {
			h.Detach("node")
			c.Close()
		}
	}
	handlers.Wait()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.conns) != 0 || len(h.ByNodeID) != 0 {
		t.Fatalf("relay state leaked: %d %d", len(h.conns), len(h.ByNodeID))
	}
}

func TestScopedForwardDoesNotCrossNetworks(t *testing.T) {
	h := NewHub()
	src := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	dst := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	a := &conn{send: make(chan queuedPacket, 1), done: make(chan struct{})}
	b := &conn{send: make(chan queuedPacket, 1), done: make(chan struct{})}
	h.conns["network-a\x00"+dst] = a
	h.conns["network-b\x00"+dst] = b
	if !h.ForwardScoped("network-a", src, dst, []byte("scoped")) {
		t.Fatal("same-network route denied")
	}
	select {
	case <-a.send:
	default:
		t.Fatal("packet not delivered in source scope")
	}
	select {
	case <-b.send:
		t.Fatal("identical key in different network received packet")
	default:
	}
	if h.ForwardScoped("network-missing", src, dst, []byte("cross-network")) {
		t.Fatal("packet escaped source scope")
	}
	if h.ForwardScoped("network-a", src, dst, make([]byte, MaxPacket+1)) {
		t.Fatal("oversized packet admitted")
	}
}

// A relay writer can lag briefly during a TCP burst. Keep the bounded
// queue, but do not discard immediately before its writer gets scheduled.
func TestForwardWaitsForBriefQueuePressure(t *testing.T) {
	h := NewHub()
	key := EncodeKey(bytes.Repeat([]byte{7}, KeyLen))
	c := &conn{send: make(chan queuedPacket, 1), done: make(chan struct{})}
	c.send <- queuedPacket{data: []byte("older packet")}
	h.conns["scope\x00"+key] = c
	result := make(chan bool, 1)
	go func() { result <- h.ForwardScoped("scope", key, key, []byte("new packet")) }()
	select {
	case ok := <-result:
		t.Fatalf("did not wait: %v", ok)
	case <-time.After(10 * time.Millisecond):
	}
	<-c.send
	select {
	case ok := <-result:
		if !ok {
			t.Fatal("dropped brief burst")
		}
	case <-time.After(time.Second):
		t.Fatal("stalled")
	}
	if got := <-c.send; !bytes.Equal(got.data[KeyLen:], []byte("new packet")) {
		t.Fatal("wrong frame")
	}
}

func TestForwardQueueWaitIsBoundedAndDetachInterrupts(t *testing.T) {
	for _, detach := range []bool{false, true} {
		t.Run(fmt.Sprint(detach), func(t *testing.T) {
			h := NewHub()
			key := EncodeKey(bytes.Repeat([]byte{8}, KeyLen))
			c := &conn{send: make(chan queuedPacket, 1), done: make(chan struct{})}
			c.send <- queuedPacket{data: []byte("full")}
			h.conns["\x00"+key] = c
			result := make(chan bool, 1)
			start := time.Now()
			go func() { result <- h.Forward(key, key, []byte("blocked")) }()
			if detach {
				time.Sleep(10 * time.Millisecond)
				close(c.done)
			}
			select {
			case ok := <-result:
				if ok {
					t.Fatal("full queue accepted")
				}
			case <-time.After(time.Second):
				t.Fatal("unbounded enqueue")
			}
			if !detach && time.Since(start) < forwardQueueWait/2 {
				t.Fatal("returned before bounded grace")
			}
		})
	}
}

func TestQueuedPacketRechecksRevocation(t *testing.T) {
	h := NewHub()
	key := EncodeKey(bytes.Repeat([]byte{9}, KeyLen))
	c := &conn{send: make(chan queuedPacket, 1), done: make(chan struct{})}
	h.conns["\x00"+key] = c
	allowed := true
	if !h.ForwardScopedChecked("", key, key, []byte("queued-before-expiry"), func() bool { return allowed }) {
		t.Fatal("enqueue")
	}
	allowed = false
	p := <-c.send
	if p.permitted() {
		t.Fatal("stale authorization retained after enqueue")
	}
}

func TestSlowDestinationDoesNotHoldHubLock(t *testing.T) {
	h := NewHub()
	src := EncodeKey(bytes.Repeat([]byte{1}, KeyLen))
	slow := EncodeKey(bytes.Repeat([]byte{2}, KeyLen))
	fast := EncodeKey(bytes.Repeat([]byte{3}, KeyLen))
	a := &conn{send: make(chan queuedPacket, 1), done: make(chan struct{})}
	a.send <- queuedPacket{data: []byte("full")}
	b := &conn{send: make(chan queuedPacket, 1), done: make(chan struct{})}
	h.conns["\x00"+slow] = a
	h.conns["\x00"+fast] = b
	done := make(chan bool, 1)
	go func() { done <- h.Forward(src, slow, []byte("waiting")) }()
	start := time.Now()
	if !h.Forward(src, fast, []byte("unrelated")) {
		t.Fatal("unrelated peer blocked")
	}
	if time.Since(start) > forwardQueueWait/2 {
		t.Fatal("hub-wide head-of-line blocking")
	}
	close(a.done)
	<-done
}

// The admission check runs after the connection is registered, so a Detach
// that ran too early is made up for. A refused connection is closed, never
// listed as online, and an admitted one behaves exactly as before.
func TestAttachScopedCheckedDropsAnUnadmittedConnection(t *testing.T) {
	h := NewHub()
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	admit := make(chan bool, 1)
	registered := make(chan bool, 1)
	returned := make(chan struct{}, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		h.AttachScopedChecked("node", "net", key, ws, func() bool {
			registered <- h.OnlineNodes()["node"]
			return <-admit
		}, nil)
		returned <- struct{}{}
	}))
	defer srv.Close()
	dial := func() *websocket.Conn {
		t.Helper()
		c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	refused := dial()
	defer refused.Close()
	if !<-registered {
		t.Fatal("admission was asked before the connection was registered, so an early Detach could be missed")
	}
	admit <- false
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("unadmitted connection kept being served")
	}
	if h.OnlineNodes()["node"] || len(h.OnlineMap()) != 0 {
		t.Fatal("unadmitted connection listed as online")
	}
	refused.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := refused.ReadMessage(); err == nil {
		t.Fatal("unadmitted connection delivered a message")
	} else if timeout, ok := err.(interface{ Timeout() bool }); ok && timeout.Timeout() {
		t.Fatal("unadmitted connection left open")
	}
	admitted := dial()
	defer admitted.Close()
	<-registered
	admit <- true
	deadline := time.Now().Add(2 * time.Second)
	for !h.ForwardScoped("net", key, key, []byte("packet")) {
		if time.Now().After(deadline) {
			t.Fatal("admitted connection does not receive traffic")
		}
		time.Sleep(5 * time.Millisecond)
	}
	admitted.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, payload, err := admitted.ReadMessage(); err != nil || !bytes.HasSuffix(payload, []byte("packet")) {
		t.Fatalf("admitted connection: %q %v", payload, err)
	}
	if !h.OnlineNodes()["node"] {
		t.Fatal("admitted connection not listed as online")
	}
}

// Some proxies answer pings themselves, so a client behind one hears nothing
// on a quiet connection. Data must reach it too, and must not be a packet.
func TestQuietConnectionGetsDataNotOnlyPings(t *testing.T) {
	previous := pingEvery
	pingEvery = 20 * time.Millisecond
	defer func() { pingEvery = previous }()
	h := NewHub()
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	attached := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(attached)
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		h.Attach("node", key, ws, nil)
	}))
	defer srv.Close()
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { c.Close(); <-attached }()
	for i := 0; i < 2; i++ {
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		kind, msg, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("a quiet connection got no data: %v", err)
		}
		if kind != websocket.BinaryMessage || len(msg) >= KeyLen+1 {
			t.Fatalf("got kind %d with %d bytes; a client could take it for a packet", kind, len(msg))
		}
	}
}
