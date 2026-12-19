package control

// Coordinated hole punching. Two devices whose traffic goes through the
// relay are asked, at the same moment and over their map polls, to try a
// direct path to each other. The relay is the real one; the devices are
// WebSocket and HTTP clients speaking the wire format of the engine.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

type punchFixture struct {
	srv  *httptest.Server
	s    *Server
	st   *Store
	a, b *netmap.JoinResponse
	keyA string
	keyB string
}

func newPunchFixture(t *testing.T) *punchFixture {
	t.Helper()
	s, st, key := fileServer(t)
	f := &punchFixture{s: s, st: st, keyA: fixturePubKey(1), keyB: fixturePubKey(2)}
	var err error
	if f.a, err = st.Join(netmap.JoinRequest{Network: "home", Name: "phone", PubKey: f.keyA, AuthKey: key.Key}); err != nil {
		t.Fatal(err)
	}
	if f.b, err = st.Join(netmap.JoinRequest{Network: "home", Name: "tablet", PubKey: f.keyB, AuthKey: key.Key}); err != nil {
		t.Fatal(err)
	}
	f.srv = httptest.NewServer(s.Handler())
	t.Cleanup(f.srv.Close)
	return f
}

// poll holds a map long poll for node, as the engine does, and delivers what
// it answers. canPunch adds the parameter a device sends when it can.
func (f *punchFixture) poll(t *testing.T, ctx context.Context, node *netmap.JoinResponse, canPunch bool) <-chan *netmap.Map {
	t.Helper()
	q := "/api/map?wait=1&since=" + strconv.FormatInt(f.st.Version(), 10)
	if canPunch {
		q += "&" + netmap.PunchParam + "=1"
	}
	out := make(chan *netmap.Map, 1)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.srv.URL+q, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Node-ID", node.NodeID)
	req.Header.Set("X-Node-Token", node.NodeToken)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			out <- nil
			return
		}
		defer resp.Body.Close()
		var m netmap.Map
		if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&m) != nil {
			out <- nil
			return
		}
		out <- &m
	}()
	return out
}

// waitPolling waits until the server holds a poll that can take a punch.
func (f *punchFixture) waitPolling(t *testing.T, node *netmap.JoinResponse, key string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !f.s.punch.polling(f.networkOf(t, node), key) {
		if time.Now().After(deadline) {
			t.Fatal("the long poll did not reach the server")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f *punchFixture) networkOf(t *testing.T, node *netmap.JoinResponse) string {
	t.Helper()
	m, err := f.st.Map(node.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	return m.Self.NetworkID
}

// relayed sends n bytes in packets of size from a to b through the relay.
func (f *punchFixture) relayed(t *testing.T, n, size int) {
	t.Helper()
	from, to := dialRelay(t, f.srv, *f.a), dialRelay(t, f.srv, *f.b)
	go func() {
		for {
			if _, _, err := to.ReadMessage(); err != nil {
				return
			}
		}
	}()
	dst, err := relay.DecodeKey(f.keyB)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !f.bothOnline() {
		if time.Now().After(deadline) {
			t.Fatal("the receiver never held a relay connection")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for sent := 0; sent < n; sent += size {
		frame := append(append([]byte{}, dst...), make([]byte, size)...)
		frame[relay.KeyLen] = 4 // a WireGuard transport message, as far as the relay cares
		if err := from.WriteMessage(websocket.BinaryMessage, frame); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *punchFixture) bothOnline() bool {
	online := f.s.hub.OnlineNodes()
	return online[f.a.NodeID] && online[f.b.NodeID]
}

func hintFor(m *netmap.Map, peer string) bool {
	if m == nil {
		return false
	}
	for _, p := range m.Punch {
		if p.Peer == peer && p.ID > 0 {
			return true
		}
	}
	return false
}

// Screen video between two phones on different networks goes through the
// relay until a direct path is found. The relay sees that traffic, and asks
// both phones at once, by ending their map polls, to try their direct
// addresses: most NATs and carrier firewalls let a path through only when
// both sides send at about the same moment.
func TestRelayedTrafficAsksBothDevicesToTryADirectPath(t *testing.T) {
	f := newPunchFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pollA, pollB := f.poll(t, ctx, f.a, true), f.poll(t, ctx, f.b, true)
	f.waitPolling(t, f.a, f.keyA)
	f.waitPolling(t, f.b, f.keyB)
	f.relayed(t, 24<<10, 1200)
	for _, c := range []struct {
		name string
		poll <-chan *netmap.Map
		peer string
	}{{"phone", pollA, f.keyB}, {"tablet", pollB, f.keyA}} {
		select {
		case m := <-c.poll:
			if !hintFor(m, c.peer) {
				t.Fatalf("the %s's poll ended without asking it to punch to its peer: %+v", c.name, m)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("the %s was not asked to try a direct path", c.name)
		}
	}
	// The word is given once: the next poll waits again.
	again := f.poll(t, ctx, f.a, true)
	select {
	case m := <-again:
		t.Fatalf("the next poll answered at once: %+v", m)
	case <-time.After(500 * time.Millisecond):
	}
}

// A device of 0.11.0 does not say it can punch. Its poll is not ended by
// relayed traffic, and its peer is not asked either: one side alone cannot
// open a path that needs both.
func TestDevicesThatCannotPunchAreNotAsked(t *testing.T) {
	f := newPunchFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pollA, pollB := f.poll(t, ctx, f.a, true), f.poll(t, ctx, f.b, false)
	f.waitPolling(t, f.a, f.keyA)
	time.Sleep(100 * time.Millisecond) // the old device's poll is on its way too
	f.relayed(t, 64<<10, 1200)
	select {
	case m := <-pollA:
		t.Fatalf("a device whose peer cannot punch was woken: %+v", m)
	case m := <-pollB:
		t.Fatalf("a device that cannot punch was woken: %+v", m)
	case <-time.After(1500 * time.Millisecond):
	}
}

// Keepalives, handshakes and the odd ping go through the relay all the time
// and need no direct path.
func TestLittleRelayedTrafficAsksForNothing(t *testing.T) {
	f := newPunchFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pollA := f.poll(t, ctx, f.a, true)
	f.poll(t, ctx, f.b, true)
	f.waitPolling(t, f.a, f.keyA)
	f.waitPolling(t, f.b, f.keyB)
	f.relayed(t, 4<<10, 148)
	select {
	case m := <-pollA:
		t.Fatalf("keepalive-sized traffic asked for a punch: %+v", m)
	case <-time.After(time.Second):
	}
}

// Two devices behind NATs no punch gets through stay on the relay for the
// whole session. They are asked again, but less and less often, so a long
// session does not wake both phones every few seconds.
func TestAPairThatStaysOnTheRelayIsAskedLessAndLessOften(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	p := newPunchBook()
	p.now = func() time.Time { return now }
	for _, key := range []string{"A", "B"} {
		p.poll("net", key, func() {})()
	}
	var asked []time.Duration
	start := now
	for step := 0; step < 60*60; step++ { // an hour of 125 KB/s screen video
		now = start.Add(time.Duration(step) * time.Second)
		if step%40 == 0 {
			for _, key := range []string{"A", "B"} {
				p.poll("net", key, func() {})() // the devices keep polling
			}
		}
		for i := 0; i < 100; i++ {
			p.relayed("net", "A", "B", 1250)
		}
		if hints := p.take("net", "B"); len(hints) > 0 {
			asked = append(asked, now.Sub(start))
		}
	}
	if len(asked) == 0 || asked[0] != 0 {
		t.Fatalf("the first punch came at %v", asked)
	}
	for i := 1; i < len(asked); i++ {
		gap := asked[i] - asked[i-1]
		if gap < punchFirstBackoff || i > 1 && gap < asked[i-1]-asked[i-2] && gap < punchMaxBackoff {
			t.Fatalf("punches at %v: the gaps do not grow", asked)
		}
	}
	if len(asked) > 12 {
		t.Fatalf("%d punches in an hour: %v", len(asked), asked)
	}
}

// A hint is for the moment the peer was asked too: a late one is dropped.
func TestAHintIsTakenOnceAndGoesStale(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	p := newPunchBook()
	p.now = func() time.Time { return now }
	for _, key := range []string{"A", "B"} {
		p.poll("net", key, func() {})()
	}
	p.relayed("net", "A", "B", punchBytes)
	if hints := p.take("net", "A"); len(hints) != 1 || hints[0].Peer != "B" {
		t.Fatalf("A was given %+v", hints)
	}
	if hints := p.take("net", "A"); len(hints) != 0 {
		t.Fatalf("a hint was given twice: %+v", hints)
	}
	now = now.Add(punchHintFor + time.Second)
	if hints := p.take("net", "B"); len(hints) != 0 {
		t.Fatalf("a stale hint was given: %+v", hints)
	}
}

// Identical keys in two networks are two devices, as the relay keeps them.
func TestPunchesStayInsideTheirNetwork(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	p := newPunchBook()
	p.now = func() time.Time { return now }
	for _, network := range []string{"one", "two"} {
		for _, key := range []string{"A", "B"} {
			p.poll(network, key, func() {})()
		}
	}
	p.relayed("one", "A", "B", punchBytes)
	if hints := p.take("two", "B"); len(hints) != 0 {
		t.Fatalf("a device of another network was asked: %+v", hints)
	}
	if hints := p.take("one", "B"); len(hints) != 1 {
		t.Fatalf("the peer was given %+v", hints)
	}
}
