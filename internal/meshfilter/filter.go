// Package meshfilter decides which packets from the mesh reach this device.
//
// In a workspace network a device accepts only: answers to what it started
// itself, TCP to the session port from a device that may view it, and ICMP
// errors about what it started itself. Everything else is dropped without an
// answer, so folders, printers and other services stay closed. In any other
// network the filter does nothing at all.
//
// It wraps the tunnel WireGuard reads from and writes to. WireGuard has
// already tied a packet's source address to the key that sent it.
package meshfilter

import (
	"encoding/binary"
	"math/rand/v2"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

// Rules is what the filter enforces. It is replaced whole, never changed.
type Rules struct {
	// Self is this device's mesh address.
	Self netip.Addr
	// Peers are the paired devices.
	Peers []Peer
	// Routes are the networks behind this device that it carries traffic for.
	// Only devices that may view this one, and what is behind them, reach
	// them.
	Routes []netip.Prefix
	// Own are this device's other addresses. They are closed even when a
	// route contains them.
	Own []netip.Addr
	// SessionPort is the one port a viewer may open.
	SessionPort uint16
}

// Peer is a paired device: its mesh address and its WireGuard public key.
type Peer struct {
	Addr netip.Addr
	Key  string
	// Views: it may view this device.
	Views bool
	// Behind are the networks it carries traffic for.
	Behind []netip.Prefix
}

type rules struct {
	self    uint32 // 0: no address yet, so nothing is for this device
	viewers map[uint32]struct{}
	routes  []netip.Prefix
	own     map[netip.Addr]struct{}
	behind  []behind
	port    uint16
	// left are the devices that lost their view lately, with when that was.
	left map[uint32]uint32
}

// leftFor is how many seconds a device that lost its view is still answered
// on the session port. After that its own end has long given up.
const leftFor = 120

// behind is a network that sends through a peer.
type behind struct {
	prefix netip.Prefix
	views  bool
}

// Tunnel is a tun.Device that filters what WireGuard writes to it.
type Tunnel struct {
	tun.Device
	rules atomic.Pointer[rules] // nil: not a workspace network, nothing is filtered
	flows flowTable

	mu sync.Mutex
	// holders is the key each address was last seen with. An address given
	// to another device must not inherit what was started with the first.
	holders map[uint32]string
}

// New wraps device. Until Enforce is called nothing is filtered.
func New(device tun.Device) *Tunnel {
	t := &Tunnel{Device: device}
	t.flows.init()
	return t
}

func number(a netip.Addr) (uint32, bool) {
	a = a.Unmap()
	if !a.Is4() {
		return 0, false
	}
	b := a.As4()
	return binary.BigEndian.Uint32(b[:]), true
}

// Enforce makes r the rules from the next packet on. A device that may no
// longer view this one loses its open connections with that packet: nothing it
// sends gets in, except that it is still receiving (answerable).
func (t *Tunnel) Enforce(r Rules) {
	t.mu.Lock()
	defer t.mu.Unlock()
	next := &rules{viewers: map[uint32]struct{}{}, port: r.SessionPort, routes: append([]netip.Prefix(nil), r.Routes...), own: make(map[netip.Addr]struct{}, len(r.Own))}
	next.self, _ = number(r.Self)
	for _, a := range r.Own {
		next.own[a.Unmap().WithZone("")] = struct{}{}
	}
	moved := map[uint32]bool{}
	if t.holders == nil {
		t.holders = map[uint32]string{}
	}
	for _, p := range r.Peers {
		if n, ok := number(p.Addr); ok {
			if key, before := t.holders[n]; before && key != p.Key {
				moved[n] = true
			}
			t.holders[n] = p.Key
			if p.Views {
				next.viewers[n] = struct{}{}
			}
		}
		for _, prefix := range p.Behind {
			next.behind = append(next.behind, behind{prefix, p.Views})
		}
	}
	if old := t.rules.Load(); old != nil && old.self == next.self {
		now := t.flows.now()
		next.left = map[uint32]uint32{}
		keep := func(n, since uint32) {
			if _, may := next.viewers[n]; !may && !moved[n] && now-since <= leftFor {
				next.left[n] = since
			}
		}
		for n, since := range old.left {
			keep(n, since)
		}
		for n := range old.viewers {
			keep(n, now)
		}
	}
	old := t.rules.Swap(next)
	if old != nil && old.self != next.self {
		t.flows.forget(func(uint32) bool { return true })
	} else if len(moved) > 0 {
		t.flows.forget(func(remote uint32) bool { return moved[remote] })
	}
}

// Enforcing reports whether the filter is on.
func (t *Tunnel) Enforcing() bool { return t.rules.Load() != nil }

// Read passes this device's own packets to WireGuard and remembers what they
// start.
func (t *Tunnel) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	n, err := t.Device.Read(bufs, sizes, offset)
	if r := t.rules.Load(); r != nil && n > 0 {
		now := t.flows.now()
		for i := 0; i < n; i++ {
			t.outbound(r, bufs[i][offset:offset+sizes[i]], now)
		}
	}
	return n, err
}

// Write passes on the packets that are allowed. Dropped ones count as
// written: WireGuard has nothing to do about them.
func (t *Tunnel) Write(bufs [][]byte, offset int) (int, error) {
	r := t.rules.Load()
	if r == nil {
		return t.Device.Write(bufs, offset)
	}
	now := t.flows.now()
	// Runs of allowed packets go on together; the caller's list is not
	// changed, as it is WireGuard's own.
	start := 0
	for i := range bufs {
		if offset <= len(bufs[i]) && t.inbound(r, bufs[i][offset:], now) {
			continue
		}
		if i > start {
			if n, err := t.Device.Write(bufs[start:i], offset); err != nil {
				return start + n, err
			}
		}
		start = i + 1
	}
	if start < len(bufs) {
		if n, err := t.Device.Write(bufs[start:], offset); err != nil {
			return start + n, err
		}
	}
	return len(bufs), nil
}

const (
	protoICMP = 1
	protoTCP  = 6
	protoUDP  = 17

	flagFIN = 1
	flagSYN = 2
	flagRST = 4
	flagACK = 16
)

// packet is the part of an IPv4 packet the filter looks at.
type packet struct {
	src, dst     uint32
	proto        uint8
	fragment     bool // a piece of a packet, or the first of several
	later        bool // a piece without the ports
	options      bool
	sport, dport uint16 // for an ICMP echo: its identifier and 0
	flags        uint8  // TCP
	icmp         uint8  // ICMP type
	body         []byte // what follows an ICMP header
}

// parse reads an IPv4 packet. ok is false for anything that is not a whole
// one with the header its protocol needs.
func parse(b []byte) (p packet, ok bool) {
	if len(b) < 20 || b[0]>>4 != 4 {
		return p, false
	}
	head, total := int(b[0]&15)*4, int(binary.BigEndian.Uint16(b[2:4]))
	if head < 20 || total < head || total > len(b) {
		return p, false
	}
	return parseParts(b[:total], head, true)
}

// parseParts reads the headers of b, whose IP header is head bytes. whole is
// false for the start of a packet quoted in an ICMP error, of which only the
// first 8 bytes after the IP header are sure to be there.
func parseParts(b []byte, head int, whole bool) (p packet, ok bool) {
	p.src, p.dst, p.proto = binary.BigEndian.Uint32(b[12:16]), binary.BigEndian.Uint32(b[16:20]), b[9]
	p.options = head > 20
	frag := binary.BigEndian.Uint16(b[6:8])
	p.later = frag&0x1fff != 0
	p.fragment = p.later || frag&0x2000 != 0
	if p.later {
		return p, true
	}
	b = b[head:]
	if len(b) < 8 {
		return p, false
	}
	switch p.proto {
	case protoTCP:
		if whole {
			if len(b) < 20 || int(b[12]>>4)*4 < 20 || int(b[12]>>4)*4 > len(b) && !p.fragment {
				return p, false
			}
			p.flags = b[13]
		}
		p.sport, p.dport = binary.BigEndian.Uint16(b[0:2]), binary.BigEndian.Uint16(b[2:4])
	case protoUDP:
		p.sport, p.dport = binary.BigEndian.Uint16(b[0:2]), binary.BigEndian.Uint16(b[2:4])
	case protoICMP:
		p.icmp = b[0]
		p.sport = binary.BigEndian.Uint16(b[4:6])
		p.body = b[8:]
	}
	return p, true
}

const (
	echoReply    = 0
	unreachable  = 3
	echoRequest  = 8
	timeExceeded = 11
	badParameter = 12
)

// outbound remembers a flow this device starts. An answer to something
// another device started is not one: for TCP only the first packet of a
// connection counts, and nothing unasked for gets in to be answered by UDP.
func (t *Tunnel) outbound(r *rules, b []byte, now uint32) {
	p, ok := parse(b)
	if !ok || p.later || p.src != r.self || r.self == 0 {
		return
	}
	k := flowKey{remote: p.dst, local: p.sport, port: p.dport, proto: p.proto}
	switch p.proto {
	case protoTCP:
		switch {
		case p.flags&(flagSYN|flagACK|flagRST) == flagSYN:
			t.flows.open(k, stateOpening, now)
		case p.flags&(flagRST|flagFIN) != 0:
			t.flows.touch(k, stateClosing, now)
		default:
			t.flows.touch(k, stateKeep, now)
		}
	case protoUDP:
		t.flows.open(k, stateUDP, now)
	case protoICMP:
		if p.icmp == echoRequest {
			k.port = 0
			t.flows.open(k, stateEcho, now)
		}
	}
}

// inbound reports whether a packet from the mesh may reach this device.
func (t *Tunnel) inbound(r *rules, b []byte, now uint32) bool {
	p, ok := parse(b)
	if !ok {
		return t.routed(r, b)
	}
	if p.dst != r.self || r.self == 0 {
		return t.routed(r, b)
	}
	// Pieces cannot be judged without keeping them, and source routes would
	// send a packet elsewhere. Nothing Mnet carries needs either.
	if p.fragment || p.options {
		return false
	}
	switch p.proto {
	case protoTCP:
		first := p.flags&(flagSYN|flagACK) == flagSYN
		if p.dport == r.port {
			if _, may := r.viewers[p.src]; may {
				return true
			}
			if since, was := r.left[p.src]; was && now-since <= leftFor && answerable(b, p) {
				return true
			}
		}
		// The other side never opens a connection on a flow this device
		// started: it answers one.
		return !first && t.flows.known(flowKey{remote: p.src, local: p.dport, port: p.sport, proto: protoTCP}, p.flags&flagRST != 0, now)
	case protoUDP:
		return t.flows.known(flowKey{remote: p.src, local: p.dport, port: p.sport, proto: protoUDP}, false, now)
	case protoICMP:
		switch p.icmp {
		case echoReply:
			return t.flows.known(flowKey{remote: p.src, local: p.sport, proto: protoICMP}, false, now)
		case unreachable, timeExceeded, badParameter:
			return t.quotes(r, p.body, now)
		}
	}
	return false
}

// answerable cuts a packet of an open connection down to its header, which
// says only what its sender has received, and reports whether there is such a
// thing in it. Without this a device that lost its view never learns that its
// session is over: the system here cannot finish closing a connection, or say
// that there is none, when nothing at all arrives from the far end.
func answerable(b []byte, p packet) bool {
	const push = 8
	if p.flags&flagSYN != 0 || p.flags&flagACK == 0 {
		return false
	}
	total := int(binary.BigEndian.Uint16(b[2:4]))
	head := int(b[32]>>4) * 4
	if 20+head > total {
		return false
	}
	if 20+head == total {
		return true
	}
	// What follows the header is wiped and no part of the packet any more. An
	// end that came after it cannot be taken.
	clear(b[20+head:])
	binary.BigEndian.PutUint16(b[2:4], uint16(20+head))
	b[33] &^= push | flagFIN
	binary.BigEndian.PutUint16(b[10:12], 0)
	binary.BigEndian.PutUint16(b[10:12], checksum(b[:20], 0))
	binary.BigEndian.PutUint16(b[36:38], 0)
	binary.BigEndian.PutUint16(b[36:38], checksum(b[20:20+head], pseudo(b, head)))
	return true
}

// pseudo is the sum of what TCP's checksum covers besides the segment, for
// one of size bytes in the IPv4 packet b.
func pseudo(b []byte, size int) uint32 {
	sum := uint32(protoTCP) + uint32(size)
	for i := 12; i < 20; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(b[i:]))
	}
	return sum
}

// checksum is the Internet checksum of b, whose length is even, added to sum.
func checksum(b []byte, sum uint32) uint16 {
	for i := 0; i+1 < len(b); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(b[i:]))
	}
	for sum > 0xffff {
		sum = sum>>16 + sum&0xffff
	}
	return ^uint16(sum)
}

// quotes reports whether an ICMP error quotes a packet of a flow this device
// started.
func (t *Tunnel) quotes(r *rules, b []byte, now uint32) bool {
	if len(b) < 20 || b[0]>>4 != 4 {
		return false
	}
	head := int(b[0]&15) * 4
	if head < 20 || len(b) < head+8 {
		return false
	}
	p, ok := parseParts(b, head, false)
	if !ok || p.later || p.src != r.self {
		return false
	}
	k := flowKey{remote: p.dst, local: p.sport, port: p.dport, proto: p.proto}
	switch p.proto {
	case protoTCP, protoUDP:
	case protoICMP:
		if p.icmp != echoRequest {
			return false
		}
		k.port = 0
	default:
		return false
	}
	return t.flows.known(k, false, now)
}

// routed reports whether a packet that is not for this device's mesh address
// may go on to a network this device carries traffic for: from a device that
// may view this one, and never to one of this device's own addresses, which
// would be a way round the rules above.
func (t *Tunnel) routed(r *rules, b []byte) bool {
	if len(r.routes) == 0 || len(b) < 20 {
		return false
	}
	var src, dst netip.Addr
	switch b[0] >> 4 {
	case 4:
		src, dst = netip.AddrFrom4([4]byte(b[12:16])), netip.AddrFrom4([4]byte(b[16:20]))
	case 6:
		if len(b) < 40 {
			return false
		}
		src, dst = netip.AddrFrom16([16]byte(b[8:24])).Unmap(), netip.AddrFrom16([16]byte(b[24:40])).Unmap()
	default:
		return false
	}
	if n, ok := number(dst); ok && n == r.self {
		return false
	}
	if _, own := r.own[dst]; own || dst.IsMulticast() || dst.IsLoopback() || dst.IsUnspecified() {
		return false
	}
	carried := false
	for _, p := range r.routes {
		carried = carried || p.Contains(dst)
	}
	return carried && r.views(src)
}

// views reports whether src belongs to a device that may view this one: it is
// that device, or is behind it. Where a device that may not view this one
// carries the address as well, it is not known whose packet it is.
func (r *rules) views(src netip.Addr) bool {
	if n, ok := number(src); ok {
		if _, may := r.viewers[n]; may {
			return true
		}
	}
	may := false
	for _, b := range r.behind {
		if b.prefix.Contains(src) {
			if !b.views {
				return false
			}
			may = true
		}
	}
	return may
}

// flowKey names a flow by its far end and this device's port. This device's
// address is the same for all of them.
type flowKey struct {
	remote      uint32
	local, port uint16
	proto       uint8
}

type flowState uint8

const (
	stateFree flowState = iota
	stateOpening
	stateOpen
	stateClosing
	stateUDP
	stateEcho
	stateKeep // for touch: leave the state as it is
)

// idle is how many seconds a flow is remembered without this device sending
// on it. What arrives does not prolong it, so the far end cannot hold one
// open. An open TCP connection may be silent for over two hours between
// keepalives (RFC 5382).
var idle = [...]uint32{stateOpening: 120, stateOpen: 2*3600 + 600, stateClosing: 120, stateUDP: 180, stateEcho: 60}

type flow struct {
	flowKey
	state flowState
	last  uint32
}

const (
	buckets = 1024 // a power of two
	ways    = 8
	stripes = 64
)

// flowTable remembers at most buckets*ways flows in memory allocated once
// (about 128 KB). Only this device's own packets add to it.
type flowTable struct {
	start time.Time
	seed  uint64
	slots [][ways]flow
	locks [stripes]sync.Mutex
	clock func() uint32 // tests only
}

func (f *flowTable) init() {
	f.start, f.seed, f.slots = time.Now(), rand.Uint64()|1, make([][ways]flow, buckets)
}

// now is whole seconds of running time, which nobody can set back.
func (f *flowTable) now() uint32 {
	if f.clock != nil {
		return f.clock()
	}
	return uint32(time.Since(f.start) / time.Second)
}

func (f *flowTable) bucket(k flowKey) (*[ways]flow, *sync.Mutex) {
	h := (uint64(k.remote)<<32 | uint64(k.local)<<16 | uint64(k.port)) ^ uint64(k.proto)<<24 ^ f.seed
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	h *= 0xc4ceb9fe1a85ec53
	h ^= h >> 33
	i := h & (buckets - 1)
	return &f.slots[i], &f.locks[i%stripes]
}

func (e *flow) live(now uint32) bool { return e.state != stateFree && now-e.last <= idle[e.state] }

// open adds a flow, or starts it again. When its bucket is full the flow
// closest to being forgotten makes room.
func (f *flowTable) open(k flowKey, state flowState, now uint32) {
	slots, mu := f.bucket(k)
	mu.Lock()
	defer mu.Unlock()
	victim, left := 0, int64(1)<<62
	for i := range slots {
		e := &slots[i]
		if e.state != stateFree && e.flowKey == k {
			e.state, e.last = state, now
			return
		}
		rest := int64(-1)
		if e.live(now) {
			rest = int64(idle[e.state]) - int64(now-e.last)
		}
		if rest < left {
			victim, left = i, rest
		}
	}
	slots[victim] = flow{flowKey: k, state: state, last: now}
}

// touch renews a flow this device sends on, if it is remembered.
func (f *flowTable) touch(k flowKey, state flowState, now uint32) {
	slots, mu := f.bucket(k)
	mu.Lock()
	defer mu.Unlock()
	for i := range slots {
		if e := &slots[i]; e.flowKey == k && e.live(now) {
			e.last = now
			if state != stateKeep {
				e.state = state
			}
			return
		}
	}
}

// known reports whether k is a live flow of this device, and notes that the
// far end answered or, with closed, ended it.
func (f *flowTable) known(k flowKey, closed bool, now uint32) bool {
	slots, mu := f.bucket(k)
	mu.Lock()
	defer mu.Unlock()
	for i := range slots {
		e := &slots[i]
		if e.flowKey != k || !e.live(now) {
			continue
		}
		if closed {
			e.state = stateClosing
		} else if e.state == stateOpening {
			e.state = stateOpen
		}
		return true
	}
	return false
}

// forget drops the flows whose far end match selects.
func (f *flowTable) forget(match func(remote uint32) bool) {
	for i := range f.slots {
		mu := &f.locks[i%stripes]
		mu.Lock()
		for j := range f.slots[i] {
			if e := &f.slots[i][j]; e.state != stateFree && match(e.remote) {
				*e = flow{}
			}
		}
		mu.Unlock()
	}
}

var _ tun.Device = (*Tunnel)(nil)
