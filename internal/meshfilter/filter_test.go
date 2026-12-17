package meshfilter

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/netip"
	"os"
	"slices"
	"sync"
	"testing"

	"golang.zx2c4.com/wireguard/tun"
)

// memoryTUN hands out queued packets and keeps what is written to it.
type memoryTUN struct {
	mu      sync.Mutex
	out     [][]byte // what the operating system sends
	written [][]byte
	calls   int
	fail    error
}

func (m *memoryTUN) File() *os.File           { return nil }
func (m *memoryTUN) MTU() (int, error)        { return 1280, nil }
func (m *memoryTUN) Name() (string, error)    { return "memory", nil }
func (m *memoryTUN) Events() <-chan tun.Event { return nil }
func (m *memoryTUN) Close() error             { return nil }
func (m *memoryTUN) BatchSize() int           { return 8 }
func (m *memoryTUN) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for n < len(bufs) && len(m.out) > 0 {
		sizes[n] = copy(bufs[n][offset:], m.out[0])
		m.out = m.out[1:]
		n++
	}
	return n, nil
}
func (m *memoryTUN) Write(bufs [][]byte, offset int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	if m.fail != nil {
		return 0, m.fail
	}
	for _, b := range bufs {
		m.written = append(m.written, append([]byte(nil), b[offset:]...))
	}
	return len(bufs), nil
}

var (
	self   = netip.MustParseAddr("100.64.0.1")
	friend = netip.MustParseAddr("100.64.0.2") // may view this device
	other  = netip.MustParseAddr("100.64.0.3") // paired, may not
)

func ipv4(proto uint8, src, dst netip.Addr, payload []byte) []byte {
	b := make([]byte, 20+len(payload))
	b[0] = 0x45
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
	b[8], b[9] = 64, proto
	s, d := src.As4(), dst.As4()
	copy(b[12:], s[:])
	copy(b[16:], d[:])
	copy(b[20:], payload)
	return b
}
func tcp(src, dst netip.Addr, sport, dport uint16, flags uint8) []byte {
	b := make([]byte, 24)
	binary.BigEndian.PutUint16(b[0:], sport)
	binary.BigEndian.PutUint16(b[2:], dport)
	b[12], b[13] = 5<<4, flags
	return ipv4(protoTCP, src, dst, b)
}
func udp(src, dst netip.Addr, sport, dport uint16) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint16(b[0:], sport)
	binary.BigEndian.PutUint16(b[2:], dport)
	return ipv4(protoUDP, src, dst, b)
}
func icmp(src, dst netip.Addr, kind uint8, id uint16, body []byte) []byte {
	b := make([]byte, 8, 8+len(body))
	b[0] = kind
	binary.BigEndian.PutUint16(b[4:], id)
	return ipv4(protoICMP, src, dst, append(b, body...))
}

func rulesFor(viewers ...netip.Addr) Rules {
	views := func(a netip.Addr) bool { return slices.Contains(viewers, a) }
	return Rules{Self: self, Peers: []Peer{{Addr: friend, Key: "key-friend", Views: views(friend)}, {Addr: other, Key: "key-other", Views: views(other)}}, SessionPort: 5909}
}

func send(t *testing.T, f *Tunnel, m *memoryTUN, pkt []byte) {
	t.Helper()
	m.mu.Lock()
	m.out = append(m.out, pkt)
	m.mu.Unlock()
	bufs, sizes := [][]byte{make([]byte, 1500)}, make([]int, 1)
	if n, err := f.Read(bufs, sizes, 16); n != 1 || err != nil || !bytes.Equal(bufs[0][16:16+sizes[0]], pkt) {
		t.Fatalf("an outgoing packet was changed: %d %v", n, err)
	}
}

func arrives(t *testing.T, f *Tunnel, m *memoryTUN, pkt []byte) bool {
	t.Helper()
	m.mu.Lock()
	before := len(m.written)
	m.mu.Unlock()
	if n, err := f.Write([][]byte{append(make([]byte, 16), pkt...)}, 16); n != 1 || err != nil {
		t.Fatalf("write says %d %v", n, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.written) > before && !bytes.Equal(m.written[before], pkt) {
		t.Fatal("a packet was changed on the way")
	}
	return len(m.written) == before+1
}

func newFilter(r *Rules) (*Tunnel, *memoryTUN, *uint32) {
	m, clock := &memoryTUN{}, new(uint32)
	f := New(m)
	f.flows.clock = func() uint32 { return *clock }
	*clock = 1000
	if r != nil {
		f.Enforce(*r)
	}
	return f, m, clock
}

func TestOnlySessionsOfViewersAndOwnAnswersGetIn(t *testing.T) {
	r := rulesFor(friend)
	f, m, _ := newFilter(&r)
	for _, c := range []struct {
		name string
		pkt  []byte
		want bool
	}{
		{"viewer opens a session", tcp(friend, self, 40000, 5909, flagSYN), true},
		{"viewer's session data", tcp(friend, self, 40000, 5909, flagACK), true},
		{"a paired device that may not view", tcp(other, self, 40000, 5909, flagSYN), false},
		{"a stranger", tcp(netip.MustParseAddr("100.64.9.9"), self, 40000, 5909, flagSYN), false},
		{"this device's own address as the source", tcp(self, self, 40000, 5909, flagSYN), false},
		{"file sharing", tcp(friend, self, 40000, 445, flagSYN), false},
		{"remote desktop", tcp(friend, self, 40000, 3389, flagSYN), false},
		{"session port as the source", tcp(friend, self, 5909, 22, flagSYN), false},
		{"an answer nobody asked for", tcp(friend, self, 443, 50000, flagSYN|flagACK), false},
		{"udp to the session port", udp(friend, self, 40000, 5909), false},
		{"dns", udp(friend, self, 40000, 53), false},
		{"ping", icmp(friend, self, echoRequest, 7, nil), false},
		{"ping answer nobody asked for", icmp(friend, self, echoReply, 7, nil), false},
		{"an error about nothing", icmp(friend, self, unreachable, 0, udp(self, friend, 1, 2)), false},
		{"another protocol", ipv4(47, friend, self, make([]byte, 20)), false},
		{"this device's address on another network", tcp(friend, netip.MustParseAddr("192.168.1.5"), 40000, 445, flagSYN), false},
		{"loopback", tcp(friend, netip.MustParseAddr("127.0.0.1"), 40000, 5909, flagSYN), false},
		{"everyone's address", udp(friend, netip.MustParseAddr("255.255.255.255"), 137, 137), false},
		{"multicast", udp(friend, netip.MustParseAddr("224.0.0.251"), 5353, 5353), false},
		{"nothing", nil, false},
		{"half a header", tcp(friend, self, 40000, 5909, flagSYN)[:19], false},
		{"no tcp header", tcp(friend, self, 40000, 5909, flagSYN)[:30], false},
	} {
		if got := arrives(t, f, m, c.pkt); got != c.want {
			t.Errorf("%s: arrives %v, want %v", c.name, got, c.want)
		}
	}
	// Pieces of a packet, and a packet with a source route.
	for name, change := range map[string]func([]byte){
		"first piece":    func(b []byte) { binary.BigEndian.PutUint16(b[6:], 0x2000) },
		"later piece":    func(b []byte) { binary.BigEndian.PutUint16(b[6:], 3) },
		"length too big": func(b []byte) { binary.BigEndian.PutUint16(b[2:], 2000) },
		"version 6":      func(b []byte) { b[0] = 0x65 },
		"options":        func(b []byte) { b[0] = 0x46 },
	} {
		pkt := tcp(friend, self, 40000, 5909, flagSYN)
		change(pkt)
		if arrives(t, f, m, pkt) {
			t.Errorf("%s gets in", name)
		}
	}
}

func TestAnswersToOwnFlows(t *testing.T) {
	r := rulesFor()
	f, m, clock := newFilter(&r)
	// TCP: from the first packet to well after the last.
	send(t, f, m, tcp(self, other, 50000, 443, flagSYN))
	if !arrives(t, f, m, tcp(other, self, 443, 50000, flagSYN|flagACK)) || !arrives(t, f, m, tcp(other, self, 443, 50000, flagACK)) {
		t.Fatal("answers to an own connection are dropped")
	}
	for name, pkt := range map[string][]byte{
		"another port here":         tcp(other, self, 443, 50001, flagACK),
		"another port there":        tcp(other, self, 444, 50000, flagACK),
		"another device":            tcp(friend, self, 443, 50000, flagACK),
		"a new connection on it":    tcp(other, self, 443, 50000, flagSYN),
		"the same ports over udp":   udp(other, self, 443, 50000),
		"an error about it, forged": icmp(other, self, unreachable, 0, tcp(self, other, 50001, 443, flagACK)),
	} {
		if arrives(t, f, m, pkt) {
			t.Errorf("%s gets in", name)
		}
	}
	if !arrives(t, f, m, icmp(other, self, unreachable, 0, tcp(self, other, 50000, 443, flagACK)[:28])) {
		t.Error("an error about an own connection is dropped")
	}
	*clock += 2 * 3600
	if !arrives(t, f, m, tcp(other, self, 443, 50000, flagACK)) {
		t.Error("a connection that was quiet for two hours is cut")
	}
	*clock += 601
	if arrives(t, f, m, tcp(other, self, 443, 50000, flagACK)) {
		t.Error("a connection this device stopped using is remembered, kept alive by the far end")
	}
	// UDP and ping.
	send(t, f, m, udp(self, other, 50000, 53))
	send(t, f, m, icmp(self, other, echoRequest, 77, nil))
	if !arrives(t, f, m, udp(other, self, 53, 50000)) || !arrives(t, f, m, icmp(other, self, echoReply, 77, nil)) {
		t.Error("answers over udp or to a ping are dropped")
	}
	if arrives(t, f, m, icmp(other, self, echoReply, 78, nil)) {
		t.Error("an answer to another ping gets in")
	}
	*clock += 181
	if arrives(t, f, m, udp(other, self, 53, 50000)) || arrives(t, f, m, icmp(other, self, echoReply, 77, nil)) {
		t.Error("udp or ping is remembered for too long")
	}
	// A connection that ended is soon forgotten.
	send(t, f, m, tcp(self, other, 50002, 443, flagSYN))
	arrives(t, f, m, tcp(other, self, 443, 50002, flagSYN|flagACK))
	arrives(t, f, m, tcp(other, self, 443, 50002, flagRST))
	*clock += 121
	if arrives(t, f, m, tcp(other, self, 443, 50002, flagACK)) {
		t.Error("an ended connection is remembered")
	}
}

// Losing access ends an open session with the next packet, although this
// device has been sending on it, and gaining it back needs nothing else.
func TestLosingAccessDropsTheNextPacket(t *testing.T) {
	r := rulesFor(friend)
	f, m, _ := newFilter(&r)
	if !arrives(t, f, m, tcp(friend, self, 40000, 5909, flagSYN)) {
		t.Fatal("fixture")
	}
	send(t, f, m, tcp(self, friend, 5909, 40000, flagSYN|flagACK))
	send(t, f, m, tcp(self, friend, 5909, 40000, flagACK))
	f.Enforce(rulesFor())
	m.written = nil
	if _, err := f.Write([][]byte{append(make([]byte, 16), tcp(friend, self, 40000, 5909, flagACK)...)}, 16); err != nil {
		t.Fatal(err)
	}
	if len(m.written) != 1 || binary.BigEndian.Uint16(m.written[0][2:]) != 40 {
		t.Fatalf("more than the bare answer gets in: %x", m.written)
	}
	f.Enforce(rulesFor(friend))
	if !arrives(t, f, m, tcp(friend, self, 40000, 5909, flagACK)) {
		t.Fatal("access given back does not count")
	}
}

// A device that just lost its view gets nothing in any more, but its open
// connection is still answered, without what it carries, so that its app
// learns of the end. Nothing new is opened, and not for long.
func TestAClosedSessionIsStillAnswered(t *testing.T) {
	r := rulesFor(friend)
	f, m, now := newFilter(&r)
	const ack, push, fin = flagACK, 8, flagFIN
	out := func(pkt []byte) []byte {
		m.written = nil
		if n, err := f.Write([][]byte{append(make([]byte, 16), pkt...)}, 16); n != 1 || err != nil {
			t.Fatalf("write says %d %v", n, err)
		}
		if len(m.written) == 0 {
			return nil
		}
		return m.written[0]
	}
	if got := out(tcp(friend, self, 4000, 5909, ack|push)); len(got) != 44 {
		t.Fatalf("a viewer's data: %d bytes", len(got))
	}
	r = rulesFor()
	f.Enforce(r)
	f.Enforce(r) // the next map says the same
	data := tcp(friend, self, 4000, 5909, ack|push|fin)
	copy(data[40:], "data")
	got := out(data)
	if got == nil {
		t.Fatal("the far end can not be answered")
	}
	total := int(binary.BigEndian.Uint16(got[2:]))
	if total != 40 || bytes.Contains(got, []byte("data")) || got[33] != ack {
		t.Fatalf("%d bytes get in, flags %x: %x", total, got[33], got)
	}
	if sum := checksum(got[:20], 0); sum != 0 {
		t.Fatalf("IP checksum off by %x", sum)
	}
	if sum := checksum(got[20:40], pseudo(got[:20], 20)); sum != 0 {
		t.Fatalf("TCP checksum off by %x", sum)
	}
	for name, pkt := range map[string][]byte{
		"a new connection":       tcp(friend, self, 4000, 5909, flagSYN),
		"an answer to none":      tcp(friend, self, 4000, 5909, flagSYN|ack),
		"without an answer":      tcp(friend, self, 4000, 5909, push),
		"another port":           tcp(friend, self, 4000, 445, ack),
		"UDP to the port":        udp(friend, self, 4000, 5909),
		"one that never had any": tcp(other, self, 4000, 5909, ack),
	} {
		if out(pkt) != nil {
			t.Errorf("%s gets in", name)
		}
	}
	*now += leftFor + 1
	if out(tcp(friend, self, 4000, 5909, ack)) != nil {
		t.Error("still answered much later")
	}
	// The address given to another device.
	r = rulesFor(friend)
	f.Enforce(r)
	r = rulesFor()
	r.Peers[0].Key = "key-new"
	f.Enforce(r)
	if out(tcp(friend, self, 4000, 5909, ack)) != nil {
		t.Error("another device inherits it")
	}
}

// A map that was withdrawn for a moment does not cut this device's own
// connections; another device with the address inherits none.
func TestFlowsFollowTheDeviceNotTheAddress(t *testing.T) {
	r := rulesFor()
	f, m, _ := newFilter(&r)
	send(t, f, m, tcp(self, other, 50000, 443, flagSYN))
	send(t, f, m, tcp(self, friend, 50000, 443, flagSYN))
	gone := rulesFor()
	gone.Peers = nil
	f.Enforce(gone)
	f.Enforce(rulesFor())
	if !arrives(t, f, m, tcp(other, self, 443, 50000, flagACK)) {
		t.Error("a connection was cut by a map that was away for a moment")
	}
	f.Enforce(gone)
	next := rulesFor()
	next.Peers[1].Key = "key-another"
	f.Enforce(next)
	if arrives(t, f, m, tcp(other, self, 443, 50000, flagACK)) {
		t.Error("the next device with that address inherits a connection")
	}
	if !arrives(t, f, m, tcp(friend, self, 443, 50000, flagACK)) {
		t.Error("a device that stayed lost its connection")
	}
	moved := rulesFor()
	moved.Self = netip.MustParseAddr("100.64.0.50")
	f.Enforce(moved)
	f.Enforce(rulesFor())
	if arrives(t, f, m, tcp(friend, self, 443, 50000, flagACK)) {
		t.Error("connections of an earlier address are remembered")
	}
}

// Outside a workspace the filter is not there: every packet passes, whole
// batches go on as one, and nothing is remembered.
func TestInertWithoutRules(t *testing.T) {
	f, m, _ := newFilter(nil)
	for _, pkt := range [][]byte{tcp(friend, self, 1, 445, flagSYN), udp(friend, self, 1, 2), icmp(friend, self, echoRequest, 1, nil), {}, {1, 2, 3}, make([]byte, 60)} {
		if !arrives(t, f, m, pkt) {
			t.Fatalf("%x is dropped", pkt)
		}
	}
	send(t, f, m, tcp(self, other, 50000, 443, flagSYN))
	for i := range f.flows.slots {
		for _, e := range f.flows.slots[i] {
			if e.state != stateFree {
				t.Fatal("a flow is remembered")
			}
		}
	}
	m.calls = 0
	batch := [][]byte{udp(friend, self, 1, 2), udp(friend, self, 3, 4)}
	if n, err := f.Write(batch, 0); n != 2 || err != nil || m.calls != 1 {
		t.Fatalf("%d %v in %d calls", n, err, m.calls)
	}
	if f.Enforcing() {
		t.Fatal("enforcing")
	}
}

// A subnet this device serves: for devices that may view it and what is
// behind them, in any protocol, and never for its own addresses there. (Until
// the security review of December 2026 any paired device got through.)
func TestRoutedTrafficIsForViewersOnly(t *testing.T) {
	r := rulesFor(friend)
	r.Routes = []netip.Prefix{netip.MustParsePrefix("192.168.7.0/24"), netip.MustParsePrefix("fd00::/64"), netip.MustParsePrefix("100.64.0.0/10")}
	r.Own = []netip.Addr{netip.MustParseAddr("192.168.7.1"), netip.MustParseAddr("192.168.7.255"), netip.MustParseAddr("fd00::1")}
	r.Peers[0].Behind = []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16"), netip.MustParsePrefix("10.3.0.0/16"), netip.MustParsePrefix("fd01::/64")}
	r.Peers[1].Behind = []netip.Prefix{netip.MustParsePrefix("10.2.0.0/16"), netip.MustParsePrefix("10.3.4.0/24")}
	f, m, _ := newFilter(&r)
	to := netip.MustParseAddr("192.168.7.9")
	addr := netip.MustParseAddr
	v6 := func(src, dst string) []byte {
		b := make([]byte, 48)
		b[0] = 0x60
		copy(b[8:], addr(src).AsSlice())
		copy(b[24:], addr(dst).AsSlice())
		return b
	}
	piece := udp(friend, to, 1, 2)
	binary.BigEndian.PutUint16(piece[6:], 0x2000)
	broken := tcp(friend, self, 1, 445, flagSYN)
	binary.BigEndian.PutUint16(broken[2:], 2000) // not whole, but still for this device
	for _, c := range []struct {
		name string
		pkt  []byte
		want bool
	}{
		{"a viewer, tcp", tcp(friend, to, 1, 445, flagSYN), true},
		{"a viewer, udp", udp(friend, to, 1, 2), true},
		{"a viewer, a piece", piece, true},
		{"behind a viewer", tcp(addr("10.1.2.3"), to, 1, 445, flagSYN), true},
		{"behind a viewer, ipv6", v6("fd01::5", "fd00::9"), true},
		{"paired only", tcp(other, to, 1, 445, flagSYN), false},
		{"behind one that is paired only", tcp(addr("10.2.2.3"), to, 1, 445, flagSYN), false},
		{"behind both", tcp(addr("10.3.4.5"), to, 1, 445, flagSYN), false},
		{"a stranger", tcp(addr("100.64.9.9"), to, 1, 445, flagSYN), false},
		{"this device's address there", tcp(friend, addr("192.168.7.1"), 1, 445, flagSYN), false},
		{"everyone there", udp(friend, addr("192.168.7.255"), 1, 137), false},
		{"this device's ipv6 address there", v6("fd01::5", "fd00::1"), false},
		{"outside", udp(friend, addr("192.168.8.9"), 1, 2), false},
		{"outside, ipv6", v6("fd01::5", "fe80::1"), false},
		{"this device as ipv6", v6("fd01::5", "::ffff:100.64.0.1"), false},
		{"this device, broken", broken, false},
	} {
		if got := arrives(t, f, m, c.pkt); got != c.want {
			t.Errorf("%s: arrives %v, want %v", c.name, got, c.want)
		}
	}
	f.Enforce(rulesFor(friend))
	if arrives(t, f, m, tcp(friend, to, 1, 445, flagSYN)) {
		t.Error("a route that is no longer served still carries")
	}
}

func TestBatchKeepsOrderAndReportsFailures(t *testing.T) {
	r := rulesFor(friend)
	f, m, _ := newFilter(&r)
	good := func(i uint16) []byte { return tcp(friend, self, i, 5909, flagACK) }
	bad := udp(friend, self, 1, 1)
	batch := [][]byte{bad, good(1), good(2), bad, bad, good(3), bad}
	keep := append([][]byte(nil), batch...)
	if n, err := f.Write(batch, 0); n != len(batch) || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	for i := range batch {
		if &batch[i][0] != &keep[i][0] {
			t.Fatal("WireGuard's own list was changed")
		}
	}
	if len(m.written) != 3 || !bytes.Equal(m.written[0], good(1)) || !bytes.Equal(m.written[1], good(2)) || !bytes.Equal(m.written[2], good(3)) {
		t.Fatalf("%d packets written", len(m.written))
	}
	m.fail = errors.New("closed")
	if _, err := f.Write([][]byte{bad, good(1)}, 0); err == nil {
		t.Fatal("a failed write is hidden")
	}
}

// Memory is bounded whatever this device does, and a busy connection
// survives a flood of new ones.
func TestFlowTableIsBounded(t *testing.T) {
	r := rulesFor()
	f, m, clock := newFilter(&r)
	send(t, f, m, tcp(self, friend, 50000, 443, flagSYN))
	arrives(t, f, m, tcp(friend, self, 443, 50000, flagSYN|flagACK))
	for i := 0; i < 60000; i++ {
		f.outbound(f.rules.Load(), udp(self, other, uint16(i), 53), *clock)
	}
	if len(f.flows.slots) != buckets {
		t.Fatal("the table grew")
	}
	if !arrives(t, f, m, tcp(friend, self, 443, 50000, flagACK)) {
		t.Fatal("an open connection was pushed out by short ones")
	}
}

func TestConcurrentUse(t *testing.T) {
	r := rulesFor(friend)
	f := New(&memoryTUN{})
	f.Enforce(r)
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(3)
		go func() {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				f.outbound(f.rules.Load(), tcp(self, other, uint16(i), 443, flagSYN), f.flows.now())
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				f.Write([][]byte{tcp(other, self, 443, uint16(i), flagACK)}, 0)
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				next := rulesFor(friend)
				if i%2 == 0 {
					next.Peers = nil
				}
				f.Enforce(next)
			}
		}()
	}
	wg.Wait()
}

type discardTUN struct{ memoryTUN }

func (*discardTUN) Write(bufs [][]byte, _ int) (int, error) { return len(bufs), nil }

func BenchmarkInbound(b *testing.B) {
	f := New(&discardTUN{})
	f.Enforce(rulesFor(friend))
	f.outbound(f.rules.Load(), tcp(self, other, 50000, 443, flagSYN), f.flows.now())
	for name, pkt := range map[string][]byte{"session": tcp(friend, self, 40000, 5909, flagACK), "answer": tcp(other, self, 443, 50000, flagACK), "dropped": tcp(other, self, 40000, 445, flagSYN)} {
		b.Run(name, func(b *testing.B) {
			batch := [][]byte{pkt}
			b.ReportAllocs()
			for b.Loop() {
				f.Write(batch, 0)
			}
		})
	}
	b.Run("inert", func(b *testing.B) {
		f := New(&discardTUN{})
		batch := [][]byte{udp(friend, self, 1, 2)}
		b.ReportAllocs()
		for b.Loop() {
			f.Write(batch, 0)
		}
	})
	b.Run("outbound", func(b *testing.B) {
		pkt := tcp(self, other, 50000, 443, flagACK)
		r := f.rules.Load()
		b.ReportAllocs()
		for b.Loop() {
			f.outbound(r, pkt, f.flows.now())
		}
	})
}

// No allocation for any packet, so a flood costs no memory.
func TestNoAllocationPerPacket(t *testing.T) {
	f := New(&discardTUN{})
	r := rulesFor(friend)
	r.Routes = []netip.Prefix{netip.MustParsePrefix("192.168.7.0/24")}
	f.Enforce(r)
	for name, pkt := range map[string][]byte{
		"session": tcp(friend, self, 40000, 5909, flagACK), "dropped": tcp(other, self, 1, 445, flagSYN), "udp": udp(other, self, 1, 2),
		"error": icmp(other, self, unreachable, 0, udp(self, other, 1, 2)), "routed": udp(other, netip.MustParseAddr("192.168.7.1"), 1, 2),
	} {
		batch := [][]byte{pkt}
		if n := testing.AllocsPerRun(1000, func() { f.Write(batch, 0) }); n != 0 {
			t.Errorf("%s: %v allocations", name, n)
		}
	}
	for name, pkt := range map[string][]byte{"tcp": tcp(self, other, 50000, 443, flagSYN), "udp": udp(self, other, 50000, 53)} {
		if n := testing.AllocsPerRun(1000, func() { f.outbound(f.rules.Load(), pkt, 1) }); n != 0 {
			t.Errorf("outgoing %s: %v allocations", name, n)
		}
	}
}

// No packet, however broken, stops the filter; and whatever it lets through
// to this device without own flows is whole TCP to the session port from the
// one device that may view it.
func FuzzInbound(f *testing.F) {
	for _, seed := range [][]byte{nil, {0x45}, tcp(friend, self, 40000, 5909, flagSYN), tcp(friend, self, 1, 445, flagSYN), udp(friend, self, 1, 5909),
		icmp(friend, self, unreachable, 0, tcp(self, friend, 1, 2, 0)), icmp(friend, self, timeExceeded, 0, udp(self, friend, 1, 2)[:28]), icmp(other, self, echoReply, 9, nil)} {
		f.Add(seed)
	}
	m := &discardTUN{}
	t0 := New(m)
	t0.Enforce(rulesFor(friend))
	f.Fuzz(func(t *testing.T, b []byte) {
		r := t0.rules.Load()
		if t0.inbound(r, b, 1) {
			if len(b) < 40 || b[0] != 0x45 || b[9] != protoTCP || !bytes.Equal(b[12:16], friend.AsSlice()) || !bytes.Equal(b[16:20], self.AsSlice()) ||
				binary.BigEndian.Uint16(b[22:]) != 5909 || binary.BigEndian.Uint16(b[6:])&0x3fff != 0 {
				t.Fatalf("let in: %x", b)
			}
		}
		// Reading an outgoing packet never fails either. Its flows go into a
		// table of their own, so the statement above stays true.
		out := New(m)
		out.Enforce(rulesFor())
		out.outbound(out.rules.Load(), b, 1)
		out.inbound(out.rules.Load(), b, 1)
	})
}
