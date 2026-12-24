// Package bind is the WireGuard socket for Mnet: real UDP plus a relay
// path through the control server, in one conn.Bind. Peers roam between
// direct and relayed paths the same way WireGuard roams between networks.
// STUN answers on the same socket are intercepted and handed to the
// daemon, so endpoint discovery and WireGuard share one NAT mapping.
//
// UDP is two sockets on one port: IPv4 and, where the machine has it, IPv6.
// Phones on mobile data usually have a global IPv6 address while their IPv4
// sits behind the carrier's NAT, so IPv6 is often the only direct path.
package bind

import (
	"encoding/base64"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/conn"
)

// RelaySender ships one already-encrypted WireGuard packet to a peer
// pubkey through the relay.
type RelaySender func(dstPubkey string, pkt []byte) error

// StunHandler gets every STUN response seen on the WireGuard socket.
type StunHandler func(msg []byte)

// RelayEndpoint addresses a peer through the relay by its public key.
type RelayEndpoint struct {
	Pubkey string
	raw    []byte
}

func (e *RelayEndpoint) ClearSrc()           {}
func (e *RelayEndpoint) SrcToString() string { return "relay" }
func (e *RelayEndpoint) DstToString() string { return "relay:" + e.Pubkey }
func (e *RelayEndpoint) DstToBytes() []byte  { return e.raw }
func (e *RelayEndpoint) DstIP() netip.Addr   { return netip.Addr{} }
func (e *RelayEndpoint) SrcIP() netip.Addr   { return netip.Addr{} }

// RelayPrefix marks an endpoint string as relayed: relay:<base64 pubkey>.
const RelayPrefix = "relay:"

// IsStunMessage reports whether a packet on our socket is a STUN response
// rather than a WireGuard message.
func IsStunMessage(msg []byte) bool {
	// STUN: top two bits zero, magic cookie at bytes 4..8.
	// WireGuard: first byte 1..4 with three reserved zero bytes.
	return len(msg) >= 20 && msg[0]&0xC0 == 0 &&
		msg[4] == 0x21 && msg[5] == 0x12 && msg[6] == 0xa4 && msg[7] == 0x42
}

// PacketConn is one UDP socket of the bind. *net.UDPConn is one; tests put
// a NAT or a firewall in front of it.
type PacketConn interface {
	ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error)
	WriteToUDPAddrPort(b []byte, addr netip.AddrPort) (int, error)
	SetReadDeadline(t time.Time) error
	LocalAddr() net.Addr
	Close() error
}

// ListenFunc opens one UDP socket, network "udp4" or "udp6", on port (0
// for any).
type ListenFunc func(network string, port uint16) (PacketConn, error)

// ListenUDP is the ListenFunc of a real machine.
func ListenUDP(network string, port uint16) (PacketConn, error) {
	c, err := net.ListenUDP(network, &net.UDPAddr{Port: int(port)})
	if err != nil {
		return nil, err // never a nil *UDPConn inside a non-nil PacketConn
	}
	return c, nil
}

// Bind multiplexes UDP and relay transport.
type Bind struct {
	mu     sync.Mutex
	listen ListenFunc
	udp    PacketConn // IPv4
	udp6   PacketConn // IPv6; nil on a machine without it
	send   RelaySender
	stun   StunHandler
	recv   chan relayPacket
	done   chan struct{}
	closed bool
	port   uint16
	// copies passes only the first copy of an initiation (copies.go).
	copies seenInitiations
	// Probes of direct addresses (probe.go), by peer, and the answers to them
	// that WireGuard has yet to accept, by session index.
	paths   map[string]*directPath
	answers map[uint32]*directPath
	// The newest sessions that peers opened, by their index: no answer to a
	// probe names one of these.
	theirs     [32]uint32
	nextTheirs int
	// Where initiations came from that WireGuard has yet to answer.
	questions map[uint32]question
}

type relayPacket struct {
	data []byte
	ep   *RelayEndpoint
}

var _ conn.Bind = (*Bind)(nil)

// New makes a bind. Open it before handing it to the device.
func New() *Bind {
	return &Bind{closed: true}
}

// SetListen replaces how the bind opens its sockets, for the next Open.
func (b *Bind) SetListen(f ListenFunc) {
	b.mu.Lock()
	b.listen = f
	b.mu.Unlock()
}

// HasIPv6 reports whether the bind has an IPv6 socket open.
func (b *Bind) HasIPv6() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.udp6 != nil
}

// SetRelaySender installs the relay sender.
func (b *Bind) SetRelaySender(s RelaySender) {
	b.mu.Lock()
	b.send = s
	b.mu.Unlock()
}

// SetStunHandler installs the STUN response hook.
func (b *Bind) SetStunHandler(h StunHandler) {
	b.mu.Lock()
	b.stun = h
	b.mu.Unlock()
}

// Inject delivers a packet that arrived from the relay.
func (b *Bind) Inject(srcPubkey string, pkt []byte) {
	raw, err := decodeKey(srcPubkey)
	if err != nil {
		return
	}
	cp := make([]byte, len(pkt))
	copy(cp, pkt)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.udp == nil {
		return
	}
	select {
	case b.recv <- relayPacket{data: cp, ep: &RelayEndpoint{Pubkey: srcPubkey, raw: raw}}:
	default:
		// Full queue: drop, like UDP under load. Admission and queue selection
		// share Close/Open's lock, so a packet cannot seed a later generation.
	}
}

func decodeKey(s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != 32 {
		return nil, errors.New("bad wireguard key")
	}
	return b, nil
}

// Open starts the UDP sockets and returns the receive functions: IPv4,
// relay and, when the machine has IPv6, IPv6, in that order.
// wireguard-go closes and reopens the bind on Up and on listen port
// changes, so Open must work again after Close: reset the lifecycle.
func (b *Bind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.udp != nil {
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	listen := b.listen
	if listen == nil {
		listen = ListenUDP
	}
	u, u6, err := openPair(listen, port)
	if err != nil {
		return nil, 0, err
	}
	// Every Open owns distinct sockets, cancellation and relay buffering.
	// Returned callbacks capture that generation, never mutable b.udp/b.recv.
	done := make(chan struct{})
	recv := make(chan relayPacket, 256)
	b.closed, b.done, b.recv, b.udp, b.udp6 = false, done, recv, u, u6
	b.paths, b.answers, b.questions = nil, nil, nil
	b.port = uint16(u.LocalAddr().(*net.UDPAddr).Port)
	fns := []conn.ReceiveFunc{
		func(packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
			return b.receiveUDP(u, done, packets, sizes, eps)
		},
		func(packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
			return b.receiveRelay(recv, done, packets, sizes, eps)
		},
	}
	if u6 != nil {
		fns = append(fns, func(packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
			return b.receiveUDP(u6, done, packets, sizes, eps)
		})
	}
	return fns, b.port, nil
}

// pairAttempts bounds the search for a port free in both families.
const pairAttempts = 10

// openPair opens IPv4 on port and IPv6 on the same port. IPv4 is required.
// IPv6 is left out when the machine cannot open any IPv6 socket; when only
// the chosen port is taken for IPv6, and the caller let the bind choose,
// both move to another port, so a peer can reach the device at one port in
// either family.
func openPair(listen ListenFunc, port uint16) (PacketConn, PacketConn, error) {
	for attempt := 0; ; attempt++ {
		u, err := listen("udp4", port)
		if err != nil {
			return nil, nil, err
		}
		chosen := uint16(u.LocalAddr().(*net.UDPAddr).Port)
		u6, err := listen("udp6", chosen)
		if err == nil {
			return u, u6, nil
		}
		if port != 0 || attempt+1 == pairAttempts {
			return u, nil, nil
		}
		anywhere, probe := listen("udp6", 0)
		if probe != nil {
			return u, nil, nil // no IPv6 on this machine
		}
		anywhere.Close()
		u.Close()
	}
}

// Port is the bound UDP port, for endpoint reporting and STUN.
func (b *Bind) Port() uint16 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.port
}

// WriteStun sends a STUN request from the WireGuard socket of the server's
// family. A literal address is used as it is; a name is resolved here.
func (b *Bind) WriteStun(msg []byte, server string) error {
	to, err := netip.ParseAddrPort(server)
	if err != nil {
		raddr, rerr := net.ResolveUDPAddr("udp", server)
		if rerr != nil {
			return rerr
		}
		to = raddr.AddrPort()
	}
	u, to, err := b.socketFor(to)
	if err != nil {
		return err
	}
	_, err = u.WriteToUDPAddrPort(msg, to)
	return err
}

// errNoIPv6 refuses a send to an IPv6 address on a machine without IPv6.
var errNoIPv6 = errors.New("no IPv6 socket")

// socketFor picks the socket for a destination and writes the destination
// the way that socket takes it: an IPv4-mapped address goes over IPv4.
func (b *Bind) socketFor(to netip.AddrPort) (PacketConn, netip.AddrPort, error) {
	b.mu.Lock()
	u, u6, closed := b.udp, b.udp6, b.closed
	b.mu.Unlock()
	if u == nil || closed {
		return nil, to, net.ErrClosed
	}
	if a := to.Addr().Unmap(); a.Is4() {
		return u, netip.AddrPortFrom(a, to.Port()), nil
	}
	if u6 == nil {
		return nil, to, errNoIPv6
	}
	return u6, to, nil
}

func (b *Bind) receiveUDP(u PacketConn, done <-chan struct{}, packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
	if len(packets) == 0 {
		return 0, nil
	}
	for {
		select {
		case <-done:
			return 0, net.ErrClosed
		default:
		}
		_ = u.SetReadDeadline(time.Now().Add(time.Second))
		n, src, err := u.ReadFromUDPAddrPort(packets[0])
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			select {
			case <-done:
				return 0, net.ErrClosed
			default:
				return 0, err
			}
		}
		select {
		case <-done:
			return 0, net.ErrClosed
		default:
		}
		msg := packets[0][:n]
		if IsStunMessage(msg) {
			b.mu.Lock()
			h := b.stun
			b.mu.Unlock()
			if h != nil {
				cp := make([]byte, n)
				copy(cp, msg)
				go h(cp)
			}
			continue
		}
		if !b.copies.first(msg, time.Now()) {
			continue
		}
		sizes[0] = n
		from := netip.AddrPortFrom(src.Addr().Unmap(), src.Port())
		b.noteQuestion(from, msg)
		b.noteAnswer(from, msg)
		eps[0] = &conn.StdNetEndpoint{AddrPort: from}
		return 1, nil
	}
}

func (b *Bind) receiveRelay(recv <-chan relayPacket, done <-chan struct{}, packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
	select {
	case <-done:
		return 0, net.ErrClosed
	default:
	}
	select {
	case p := <-recv:
		// Cancellation wins over a buffered old-generation packet.
		select {
		case <-done:
			return 0, net.ErrClosed
		default:
		}
		if len(packets) == 0 {
			return 0, nil
		}
		n := copy(packets[0], p.data)
		sizes[0] = n
		eps[0] = b.overRelay(p)
		return 1, nil
	case <-done:
		return 0, net.ErrClosed
	}
}

// Close shuts everything down.
func (b *Bind) Close() error {
	b.mu.Lock()
	already := b.closed
	if !already {
		b.closed = true
		close(b.done)
	}
	u, u6 := b.udp, b.udp6
	b.udp, b.udp6 = nil, nil
	b.port = 0
	b.mu.Unlock()
	if already {
		return nil
	}
	var err error
	if u6 != nil {
		err = u6.Close()
	}
	if u != nil {
		err = errors.Join(u.Close(), err)
	}
	return err
}

// SetMark is a no-op for the plain socket.
func (b *Bind) SetMark(mark uint32) error { return nil }

// Send routes by endpoint type.
func (b *Bind) Send(bufs [][]byte, ep conn.Endpoint) error {
	b.noteSent(bufs)
	ep = b.backTo(bufs, ep)
	for _, buf := range bufs {
		var err error
		switch e := ep.(type) {
		case *RelayEndpoint:
			b.mu.Lock()
			send := b.send
			closed := b.closed
			b.mu.Unlock()
			if closed {
				return net.ErrClosed
			}
			if send == nil {
				return errors.New("relay not connected")
			}
			err = send(e.Pubkey, buf)
		case *conn.StdNetEndpoint:
			u, to, serr := b.socketFor(e.AddrPort)
			if serr != nil {
				return serr
			}
			_, err = u.WriteToUDPAddrPort(buf, to)
		default:
			return conn.ErrWrongEndpointType
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ParseEndpoint accepts host:port for UDP or relay:<pubkey>.
func (b *Bind) ParseEndpoint(s string) (conn.Endpoint, error) {
	if strings.HasPrefix(s, RelayPrefix) {
		pk := strings.TrimPrefix(s, RelayPrefix)
		raw, err := decodeKey(pk)
		if err != nil {
			return nil, err
		}
		return &RelayEndpoint{Pubkey: pk, raw: raw}, nil
	}
	ua, err := net.ResolveUDPAddr("udp", s)
	if err != nil {
		return nil, err
	}
	// The resolver returns IPv4 in its 16-byte form. Keep the IPv4 identity
	// so device state and status print a.b.c.d:port, as for received packets.
	ap := ua.AddrPort()
	return &conn.StdNetEndpoint{AddrPort: netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())}, nil
}

// BatchSize is one: every receive call returns a single packet.
func (b *Bind) BatchSize() int { return 1 }
