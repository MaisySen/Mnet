package bind

import (
	"errors"
	"net"
	"net/netip"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
)

// needIPv6 fails, rather than skips, on a machine without an IPv6 loopback:
// a skipped IPv6 test would pass without proving anything.
func needIPv6(t *testing.T) {
	t.Helper()
	c, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback})
	if err != nil {
		t.Fatalf("this test needs an IPv6 loopback: %v", err)
	}
	c.Close()
}

// receiveFrom reads one packet from fn within two seconds.
func receiveFrom(t *testing.T, fn conn.ReceiveFunc) ([]byte, conn.Endpoint) {
	t.Helper()
	type got struct {
		data []byte
		ep   conn.Endpoint
		err  error
	}
	ch := make(chan got, 1)
	go func() {
		bufs := [][]byte{make([]byte, 2048)}
		sizes := make([]int, 1)
		eps := make([]conn.Endpoint, 1)
		n, err := fn(bufs, sizes, eps)
		if err != nil || n != 1 {
			ch <- got{err: errors.Join(err, errors.New("no packet"))}
			return
		}
		ch <- got{data: bufs[0][:sizes[0]], ep: eps[0]}
	}()
	select {
	case g := <-ch:
		if g.err != nil {
			t.Fatal(g.err)
		}
		return g.data, g.ep
	case <-time.After(2 * time.Second):
		t.Fatal("no packet within two seconds")
	}
	return nil, nil
}

// Phones on mobile data usually have a global IPv6 address and an IPv4
// address behind the carrier's NAT. The bind listens on both families on one
// port, so an endpoint of either family reaches the same WireGuard device.
func TestBindSendsAndReceivesOverIPv6(t *testing.T) {
	needIPv6(t)
	a, b := New(), New()
	defer a.Close()
	defer b.Close()
	if _, _, err := a.Open(0); err != nil {
		t.Fatal(err)
	}
	fns, portB, err := b.Open(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(fns) != 3 {
		t.Fatalf("%d receive functions; want IPv4, relay and IPv6", len(fns))
	}
	if !a.HasIPv6() || !b.HasIPv6() {
		t.Fatal("the bind did not open an IPv6 socket on a machine that has IPv6")
	}
	ep, err := a.ParseEndpoint("[::1]:" + strconv.Itoa(int(portB)))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Send([][]byte{[]byte("over six")}, ep); err != nil {
		t.Fatal(err)
	}
	data, from := receiveFrom(t, fns[2])
	if string(data) != "over six" {
		t.Fatalf("received %q", data)
	}
	want := netip.AddrPortFrom(netip.IPv6Loopback(), a.Port())
	if from.DstToString() != want.String() {
		t.Fatalf("the packet came from %q; a's IPv6 socket is %v, on the same port as its IPv4 one", from.DstToString(), want)
	}
	// IPv4 still arrives on the IPv4 socket.
	ep4, _ := a.ParseEndpoint("127.0.0.1:" + strconv.Itoa(int(portB)))
	if err := a.Send([][]byte{[]byte("over four")}, ep4); err != nil {
		t.Fatal(err)
	}
	if data, _ := receiveFrom(t, fns[0]); string(data) != "over four" {
		t.Fatalf("received %q over IPv4", data)
	}
}

// refuseIPv6 is a listen function for a machine with no IPv6 at all.
func refuseIPv6(network string, port uint16) (PacketConn, error) {
	if network == "udp6" {
		return nil, errors.New("address family not supported by protocol")
	}
	return ListenUDP(network, port)
}

func TestBindRunsWithoutIPv6(t *testing.T) {
	b := New()
	b.SetListen(refuseIPv6)
	defer b.Close()
	fns, port, err := b.Open(0)
	if err != nil {
		t.Fatalf("no IPv6 stopped the bind: %v", err)
	}
	if port == 0 || len(fns) != 2 || b.HasIPv6() {
		t.Fatalf("port %d, %d receive functions, IPv6 %v", port, len(fns), b.HasIPv6())
	}
	ep, _ := b.ParseEndpoint("[2001:db8::1]:41641")
	if err := b.Send([][]byte{[]byte("x")}, ep); err == nil {
		t.Fatal("a send to an IPv6 endpoint without an IPv6 socket reported success")
	}
}

// A port free for IPv4 can be taken for IPv6 by another program. The bind
// then picks another port for both rather than run the two families apart.
func TestBindMovesBothFamiliesWhenTheIPv6PortIsTaken(t *testing.T) {
	needIPv6(t)
	var refused atomic.Int32
	b := New()
	b.SetListen(func(network string, port uint16) (PacketConn, error) {
		if network == "udp6" && port != 0 && refused.Add(1) <= 2 {
			return nil, errors.New("address already in use")
		}
		return ListenUDP(network, port)
	})
	defer b.Close()
	if _, _, err := b.Open(0); err != nil {
		t.Fatal(err)
	}
	if !b.HasIPv6() {
		t.Fatal("the bind gave up IPv6 because one port was taken")
	}
	b.mu.Lock()
	p4 := b.udp.LocalAddr().(*net.UDPAddr).Port
	p6 := b.udp6.LocalAddr().(*net.UDPAddr).Port
	b.mu.Unlock()
	if p4 != p6 || p4 != int(b.Port()) {
		t.Fatalf("IPv4 on %d, IPv6 on %d, reported %d", p4, p6, b.Port())
	}
}

// STUN over IPv6 is how a phone learns its global address, so the IPv6
// socket intercepts STUN answers as the IPv4 one does, and a STUN request to
// an IPv6 server leaves from the IPv6 socket.
func TestStunWorksOnTheIPv6Socket(t *testing.T) {
	needIPv6(t)
	server, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	b := New()
	defer b.Close()
	heard := make(chan []byte, 1)
	b.SetStunHandler(func(msg []byte) { heard <- msg })
	fns, port, err := b.Open(0)
	if err != nil {
		t.Fatal(err)
	}
	go receiveResult(fns[2]) // the device drives every receive function
	request := stunLike()
	if err := b.WriteStun(request, server.LocalAddr().String()); err != nil {
		t.Fatal(err)
	}
	server.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	n, from, err := server.ReadFromUDPAddrPort(buf)
	if err != nil || n != len(request) {
		t.Fatalf("the STUN server heard nothing: %v", err)
	}
	if from.Port() != port || !from.Addr().Is6() {
		t.Fatalf("the request came from %v; the bind's IPv6 socket is on port %d", from, port)
	}
	if _, err := server.WriteToUDPAddrPort(request, from); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-heard:
		if !IsStunMessage(msg) {
			t.Fatal("handler got a non-STUN message")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a STUN answer on the IPv6 socket did not reach the handler")
	}
}

func stunLike() []byte {
	msg := make([]byte, 20)
	msg[1] = 1
	copy(msg[4:], []byte{0x21, 0x12, 0xa4, 0x42})
	return msg
}
