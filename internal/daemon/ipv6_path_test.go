package daemon

// Direct paths over IPv6. Two real WireGuard devices, joined by an
// in-process relay as in relay_first_test.go, whose IPv4 sockets are made
// silent so that the IPv6 loopback is the only direct path there is.

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"

	"fintex.au/mnet/internal/bind"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/stun"
)

// needIPv6 fails, rather than skips, without an IPv6 loopback: a skipped
// test would pass without proving anything.
func needIPv6(t *testing.T) {
	t.Helper()
	c, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback})
	if err != nil {
		t.Fatalf("this test needs an IPv6 loopback: %v", err)
	}
	c.Close()
}

// silentConn is a socket on a network that carries nothing: what is sent is
// lost and nothing arrives.
type silentConn struct{ bind.PacketConn }

func (c silentConn) WriteToUDPAddrPort(b []byte, _ netip.AddrPort) (int, error) { return len(b), nil }
func (c silentConn) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	for {
		if n, from, err := c.PacketConn.ReadFromUDPAddrPort(b); err != nil {
			return n, from, err
		}
	}
}

// silenceIPv4 opens real sockets and makes the IPv4 one silent: a device
// whose only working network is IPv6, as a phone on an IPv6-only carrier.
func silenceIPv4(network string, port uint16) (bind.PacketConn, error) {
	c, err := bind.ListenUDP(network, port)
	if err != nil || network != "udp4" {
		return c, err
	}
	return silentConn{c}, nil
}

func ipv6Address(n *relayNode) string {
	return "[::1]:" + strconv.Itoa(int(n.d.bind.Port()))
}

func TestAPeerIsReachedDirectlyOverIPv6Alone(t *testing.T) {
	needIPv6(t)
	a, b := newRelayNodeWith(t, "100.64.0.1", silenceIPv4), newRelayNodeWith(t, "100.64.0.2", silenceIPv4)
	if !a.d.bind.HasIPv6() || !b.d.bind.HasIPv6() {
		t.Fatal("the devices have no IPv6 socket")
	}
	joinByRelay(a, b)
	direct := ipv6Address(b)
	meet(a, b, direct, ipv6Address(a))
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	afterTheHandshake()
	later := time.Now().Add(firstContactWait + time.Second)
	if !a.d.selectPaths(a.d.stats(), later) {
		t.Fatal("no direct probe")
	}
	a.d.refreshPaths()
	deadline := time.Now().Add(3 * time.Second)
	for endpointOf(t, a, b.pub) != direct {
		if time.Now().After(deadline) {
			t.Fatalf("the IPv6 address answered nothing; the peer stays at %q", endpointOf(t, a, b.pub))
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !delivered(a, b, 2*time.Second) || !delivered(b, a, 2*time.Second) {
		t.Fatal("no traffic on the IPv6 path")
	}
	if got := endpointOf(t, b, a.pub); got != ipv6Address(a) {
		t.Fatalf("b answers a at %q, not over IPv6", got)
	}
}

// A peer advertises its public address, its LAN addresses and, now, its
// IPv6 ones. One handshake goes to all of them, a moment apart: WireGuard
// keeps only the newest initiation, so one per address would leave only the
// last address able to answer, and one address per five-second tick took up
// to a whole window to reach the one that works.
func TestAProbeTriesEveryCandidateAtOnce(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	live := listenAddress(b)
	b.d.applyMap(&netmap.Map{Version: 1, Peers: []netmap.Node{{PubKey: a.pub, IPv4: a.ip, Endpoints: []string{deadAddress(t)}}}})
	time.Sleep(200 * time.Millisecond)
	a.d.applyMap(&netmap.Map{Version: 1, Peers: []netmap.Node{{PubKey: b.pub, IPv4: b.ip, Endpoints: []string{deadAddress(t), deadAddress(t), live}}}})
	if !delivered(a, b, 5*time.Second) {
		t.Fatal("relay setup failed")
	}
	afterTheHandshake()
	if !a.d.selectPaths(a.d.stats(), time.Now().Add(firstContactWait+time.Second)) {
		t.Fatal("no direct probe")
	}
	a.d.refreshPaths()
	deadline := time.Now().Add(3 * time.Second)
	for endpointOf(t, a, b.pub) != live {
		if time.Now().After(deadline) {
			t.Fatalf("one probe did not reach the third candidate; the peer stays at %q", endpointOf(t, a, b.pub))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// stunServer answers binding requests with the address they came from.
func stunServer(t *testing.T, network, address string) string {
	t.Helper()
	c, err := net.ListenPacket(network, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, from, err := c.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 20 {
				continue
			}
			src := from.(*net.UDPAddr).AddrPort()
			c.WriteTo(bindingAnswer(buf[8:20], src), from)
		}
	}()
	return c.LocalAddr().String()
}

// bindingAnswer is a binding response with an XOR-MAPPED-ADDRESS for src.
func bindingAnswer(txid []byte, src netip.AddrPort) []byte {
	addr := src.Addr().Unmap()
	family, raw := byte(1), addr.AsSlice()
	if addr.Is6() {
		family = 2
	}
	key := make([]byte, 16)
	binary.BigEndian.PutUint32(key, 0x2112a442)
	copy(key[4:], txid)
	attr := make([]byte, 8+len(raw))
	binary.BigEndian.PutUint16(attr[0:], 0x0020)
	binary.BigEndian.PutUint16(attr[2:], uint16(4+len(raw)))
	attr[5] = family
	binary.BigEndian.PutUint16(attr[6:], src.Port()^0x2112)
	for i := range raw {
		attr[8+i] = raw[i] ^ key[i]
	}
	msg := make([]byte, 20, 20+len(attr))
	binary.BigEndian.PutUint16(msg[0:], 0x0101)
	binary.BigEndian.PutUint16(msg[2:], uint16(len(attr)))
	binary.BigEndian.PutUint32(msg[4:], 0x2112a442)
	copy(msg[8:], txid)
	return append(msg, attr...)
}

// stunDaemon is endpointReportDaemon whose bind is read as a device reads
// it, so STUN answers reach the daemon.
func stunDaemon(t *testing.T, control string) *Daemon {
	t.Helper()
	d := endpointReportDaemon(t, control)
	d.bind.Close()
	b := bind.New()
	b.SetStunHandler(d.onStun)
	fns, _, err := b.Open(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	for _, fn := range fns {
		go func(fn conn.ReceiveFunc) {
			for {
				if _, err := fn([][]byte{make([]byte, 2048)}, make([]int, 1), make([]conn.Endpoint, 1)); err != nil {
					return
				}
			}
		}(fn)
	}
	d.bind = b
	return d
}

// A phone learns its global IPv6 address from STUN over IPv6, as it learns
// its public IPv4 address from STUN over IPv4, and reports both.
func TestDiscoveryReportsWhatStunFoundInBothFamilies(t *testing.T) {
	needIPv6(t)
	control := newReportedEndpoints(t)
	d := stunDaemon(t, control.URL)
	stun.DefaultServers = []string{stunServer(t, "udp4", "127.0.0.1:0"), stunServer(t, "udp6", "[::1]:0")}
	d.interfaceAddrs = func() ([]string, error) { return nil, nil }
	d.discoverEndpoints(context.Background())
	port := int(d.bind.Port())
	want := []string{fmt.Sprintf("127.0.0.1:%d", port), fmt.Sprintf("[::1]:%d", port)}
	if got := control.report(t); !slices.Equal(got, want) {
		t.Fatalf("the device reported %q, want %q", got, want)
	}
}

// The control plane keeps 16 endpoints of a device. The device stays within
// that by itself, and always keeps what STUN found in both families.
func TestAnEndpointReportStaysWithinTheServersLimit(t *testing.T) {
	needIPv6(t)
	control := newReportedEndpoints(t)
	d := stunDaemon(t, control.URL)
	stun.DefaultServers = []string{stunServer(t, "udp4", "127.0.0.1:0"), stunServer(t, "udp6", "[::1]:0")}
	var many []string
	for i := 1; i <= 40; i++ {
		many = append(many, fmt.Sprintf("10.0.%d.1", i), fmt.Sprintf("2001:db8:%x::1", i))
	}
	d.SetLocalAddresses(many)
	d.discoverEndpoints(context.Background())
	got := control.report(t)
	port := int(d.bind.Port())
	if len(got) > 16 {
		t.Fatalf("%d endpoints reported; the control plane keeps 16", len(got))
	}
	for _, e := range []string{fmt.Sprintf("127.0.0.1:%d", port), fmt.Sprintf("[::1]:%d", port)} {
		if !slices.Contains(got, e) {
			t.Fatalf("STUN's %s was left out of %q", e, got)
		}
	}
	six := 0
	for _, e := range got {
		if strings.HasPrefix(e, "[2001:db8:") {
			six++
		}
	}
	if six == 0 {
		t.Fatalf("no local IPv6 address offered: %q", got)
	}
}

// A unique local address (fc00::/7) reaches a device only from its own
// network, where a link-local one also needs an interface. A peer tries a
// unique local address only when it has an address in the same /64 itself,
// never a link-local one, and no IPv6 address at all without an IPv6 socket.
func TestOnlyUsableIPv6CandidatesAreTried(t *testing.T) {
	endpoints := []string{"198.51.100.1:41641", "[2001:db8::1]:41641", "[fd12:3456:789a:1::5]:41641", "[fd99::5]:41641", "[fe80::1]:41641"}
	lan := []netip.Prefix{netip.MustParsePrefix("fd12:3456:789a:1::/64")}
	if got, want := usableEndpoints(endpoints, true, lan), []string{"198.51.100.1:41641", "[2001:db8::1]:41641", "[fd12:3456:789a:1::5]:41641"}; !slices.Equal(got, want) {
		t.Fatalf("with IPv6 on that network: %q, want %q", got, want)
	}
	if got, want := usableEndpoints(endpoints, true, nil), []string{"198.51.100.1:41641", "[2001:db8::1]:41641"}; !slices.Equal(got, want) {
		t.Fatalf("on another network: %q, want %q", got, want)
	}
	if got, want := usableEndpoints(endpoints, false, lan), []string{"198.51.100.1:41641"}; !slices.Equal(got, want) {
		t.Fatalf("without IPv6: %q, want %q", got, want)
	}
}

// The prefixes a device shares a LAN on are its own unique local addresses,
// as /64s, from the same list its endpoints come from.
func TestTheDeviceKnowsItsOwnUniqueLocalNetworks(t *testing.T) {
	d := endpointReportDaemon(t, newReportedEndpoints(t).URL)
	d.SetLocalAddresses([]string{"192.168.1.5", "fd12:3456:789a:1::9", "2001:db8::9", "fe80::9"})
	d.discoverEndpoints(context.Background())
	got := d.lanPrefixes()
	if want := []netip.Prefix{netip.MustParsePrefix("fd12:3456:789a:1::/64")}; !slices.Equal(got, want) {
		t.Fatalf("LAN prefixes %v, want %v", got, want)
	}
}
