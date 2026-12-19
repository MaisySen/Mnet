package daemon

// A router's port mapping, between two real engines. The home engine sits
// behind a router stand-in that answers PCP and forwards the port it maps;
// otherwise that router lets nothing in and sends nothing out to the peer,
// so a direct path to the home engine exists only through the mapping.

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/http/httptest"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/bind"
	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/portmap"
	"fintex.au/mnet/internal/relay"
	"fintex.au/mnet/internal/stun"
)

// homeRouter answers PCP MAP requests on the loopback with external address
// 127.0.0.1 and forwards each mapped port to the device.
type homeRouter struct {
	t      *testing.T
	pcp    *net.UDPConn
	mu     sync.Mutex
	maps   map[uint16]*forward // internal port -> its forward
	inside map[netip.AddrPort]bool
}

// forward is one mapped port: packets to ext reach the device from a
// socket of the router's own, one per sender, and the device's answers go
// back out from ext.
type forward struct {
	ext     *net.UDPConn
	to      netip.AddrPort
	senders map[netip.AddrPort]*net.UDPConn
}

func newHomeRouter(t *testing.T) *homeRouter {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	r := &homeRouter{t: t, pcp: c, maps: map[uint16]*forward{}, inside: map[netip.AddrPort]bool{}}
	t.Cleanup(func() {
		c.Close()
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, f := range r.maps {
			f.close()
		}
	})
	go r.serve()
	return r
}

func (r *homeRouter) client() *portmap.Client {
	return &portmap.Client{
		Gateways: func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("127.0.0.1")} },
		PMPPort:  uint16(r.pcp.LocalAddr().(*net.UDPAddr).Port),
		NoUPnP:   true,
	}
}

func (f *forward) close() {
	f.ext.Close()
	for _, s := range f.senders {
		s.Close()
	}
}

func (r *homeRouter) serve() {
	buf := make([]byte, 1100)
	for {
		n, from, err := r.pcp.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		if n != 60 || buf[0] != 2 || buf[1] != 1 {
			continue
		}
		reply := make([]byte, 60)
		copy(reply, buf[:60])
		reply[1] = 0x81
		internal, lifetime := binary.BigEndian.Uint16(buf[40:]), binary.BigEndian.Uint32(buf[4:])
		r.mu.Lock()
		f := r.maps[internal]
		if lifetime == 0 && f != nil {
			f.close()
			delete(r.maps, internal)
		} else if lifetime > 0 && f == nil {
			ext, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				r.mu.Unlock()
				continue
			}
			f = &forward{ext: ext, to: netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), internal), senders: map[netip.AddrPort]*net.UDPConn{}}
			r.maps[internal] = f
			go r.carry(f)
		}
		if f != nil && lifetime > 0 {
			binary.BigEndian.PutUint16(reply[42:], uint16(f.ext.LocalAddr().(*net.UDPAddr).Port))
		}
		r.mu.Unlock()
		ext := netip.MustParseAddr("127.0.0.1").As16()
		copy(reply[44:], ext[:])
		r.pcp.WriteToUDPAddrPort(reply, from)
	}
}

func (r *homeRouter) carry(f *forward) {
	buf := make([]byte, 2048)
	for {
		n, from, err := f.ext.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		r.mu.Lock()
		s := f.senders[from]
		if s == nil {
			s, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				r.mu.Unlock()
				continue
			}
			f.senders[from] = s
			r.inside[s.LocalAddr().(*net.UDPAddr).AddrPort()] = true
			go func(s *net.UDPConn, peer netip.AddrPort) {
				back := make([]byte, 2048)
				for {
					n, _, err := s.ReadFromUDPAddrPort(back)
					if err != nil {
						return
					}
					f.ext.WriteToUDPAddrPort(back[:n], peer)
				}
			}(s, from)
		}
		r.mu.Unlock()
		s.WriteToUDPAddrPort(buf[:n], f.to)
	}
}

// forwarded reports whether a packet from at came through a mapping.
func (r *homeRouter) forwarded(at netip.AddrPort) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inside[at]
}

func (r *homeRouter) mapped() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.maps)
}

// behind is the home engine's side of the router: it sends only to the
// STUN server and back through a mapping, and takes in only answers from
// the STUN server and what a mapping forwards.
type behind struct {
	bind.PacketConn
	r    *homeRouter
	stun netip.AddrPort
}

func (c behind) WriteToUDPAddrPort(b []byte, to netip.AddrPort) (int, error) {
	if to != c.stun && !c.r.forwarded(to) {
		return len(b), nil
	}
	return c.PacketConn.WriteToUDPAddrPort(b, to)
}

func (c behind) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	for {
		n, from, err := c.PacketConn.ReadFromUDPAddrPort(b)
		if err != nil || from == c.stun || c.r.forwarded(from) {
			return n, from, err
		}
	}
}

// A computer at home whose router speaks PCP offers the port its router
// forwards beside what STUN found, once the router's external address is
// the one STUN saw: then the router is the last NAT before the internet.
func TestADeviceOffersItsRoutersPortMapping(t *testing.T) {
	r := newHomeRouter(t)
	control := newReportedEndpoints(t)
	d := stunDaemon(t, control.URL)
	stun.DefaultServers = []string{stunServer(t, "udp4", "127.0.0.1:0")}
	d.interfaceAddrs = func() ([]string, error) { return nil, nil }
	d.portmap = r.client()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); d.portmapLoop(ctx) }()
	deadline := time.Now().Add(3 * time.Second)
	for d.mappedEndpoint() == "" {
		if time.Now().After(deadline) {
			t.Fatal("no port mapping was made")
		}
		time.Sleep(20 * time.Millisecond)
	}
	d.discoverEndpoints(context.Background())
	mapped := d.mappedEndpoint()
	got := control.report(t)
	if want := []string{fmt.Sprintf("127.0.0.1:%d", d.bind.Port()), mapped}; !slices.Contains(got, want[0]) || !slices.Contains(got, want[1]) {
		t.Fatalf("the device offered %q, want both %q", got, want)
	}
	// Stopping releases the mapping at the router.
	cancel()
	<-done
	if r.mapped() != 0 {
		t.Fatal("the mapping stayed at the router after the device stopped")
	}
}

// Behind a second NAT (a router behind the carrier's), the router's
// external address is not the one the internet sees, and its mapping would
// lead nowhere.
func TestAMappingBehindAnotherNATIsNotOffered(t *testing.T) {
	if got := publicMapping(netip.MustParseAddrPort("192.168.0.1:41641"), "203.0.113.9:5000"); got != "" {
		t.Fatalf("offered %q", got)
	}
	if got := publicMapping(netip.MustParseAddrPort("203.0.113.9:41641"), "203.0.113.9:5000"); got != "203.0.113.9:41641" {
		t.Fatalf("offered %q", got)
	}
	if got := publicMapping(netip.MustParseAddrPort("203.0.113.9:41641"), ""); got != "" {
		t.Fatalf("offered %q without STUN to confirm it", got)
	}
}

// Port mapping talks to real routers. No test may do that by accident: a
// daemon in a test maps only through a stand-in it was given.
func TestPortMappingIsOffInTestsUnlessAStandInIsGiven(t *testing.T) {
	d := &Daemon{}
	if d.portmapper() != nil {
		t.Fatal("a daemon in a test would ask the real router for a mapping")
	}
	d.portmap = &portmap.Client{}
	if d.portmapper() != d.portmap {
		t.Fatal("the stand-in was not used")
	}
}

func TestAPeerReachesADeviceThroughItsRoutersPortMapping(t *testing.T) {
	router := newHomeRouter(t)
	stunAddr := stunServer(t, "udp4", "127.0.0.1:0")
	previous := stun.DefaultServers
	stun.DefaultServers = []string{stunAddr}
	t.Cleanup(func() { stun.DefaultServers = previous })
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.CreateNetwork("mapping")
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	server, _, err := control.NewServer(store, relay.NewHub(), "http://fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()
	stunAP := netip.MustParseAddrPort(stunAddr)
	var home, away *Daemon
	var homeTun, awayTun *tuntest.ChannelTUN
	for _, name := range []string{"home", "away"} {
		ct := tuntest.NewChannelTUN()
		d, err := New(Config{StateDir: t.TempDir(), TUN: ct.TUN()})
		if err != nil {
			t.Fatal(err)
		}
		d.interfaceAddrs = func() ([]string, error) { return nil, nil }
		if name == "home" {
			d.portmap = router.client()
			d.listen = func(network string, port uint16) (bind.PacketConn, error) {
				c, err := bind.ListenUDP(network, port)
				if err != nil {
					return c, err
				}
				return behind{PacketConn: c, r: router, stun: stunAP}, nil
			}
			home, homeTun = d, ct
		} else {
			d.listen = behindNAT("udp4") // the phone's carrier NAT; it can still send first
			away, awayTun = d, ct
		}
		if err = d.Up(ts.URL, network.Name, name, key.Key); err != nil {
			t.Fatal(err)
		}
		defer d.Down()
	}
	// The home engine offers its mapped port; the away engine probes it.
	ready := time.Now().Add(20 * time.Second)
	var homeKey string
	for {
		m := away.currentMap()
		if m != nil && len(m.Peers) == 1 && len(m.Peers[0].Endpoints) >= 2 {
			homeKey = m.Peers[0].PubKey
			break
		}
		if time.Now().After(ready) {
			t.Fatalf("the away engine never learned the home engine's mapped port: %+v", m)
		}
		time.Sleep(100 * time.Millisecond)
	}
	self, peer := away.currentMap().Self, away.currentMap().Peers[0]
	src, dst := netip.MustParseAddr(self.IPv4), netip.MustParseAddr(peer.IPv4)
	mapped := home.mappedEndpoint()
	if mapped == "" || !slices.Contains(peer.Endpoints, mapped) {
		t.Fatalf("the home engine's map entry %q does not carry its mapping %q", peer.Endpoints, mapped)
	}
	direct := time.Now().Add(20 * time.Second)
	for {
		for i := 0; i < 10; i++ {
			awayTun.Outbound <- bigPacket(src, dst, 1200)
		}
		drain(homeTun)
		if s := away.stats()[homeKey]; s != nil && s.endpoint == mapped {
			break
		}
		if time.Now().After(direct) {
			t.Fatalf("the away engine sends to %+v, not through the mapping %s", away.stats()[homeKey], mapped)
		}
		time.Sleep(100 * time.Millisecond)
	}
	awayTun.Outbound <- bigPacket(src, dst, 1200)
	select {
	case <-homeTun.Inbound:
	case <-time.After(2 * time.Second):
		t.Fatal("nothing arrives through the mapping")
	}
	home.Down()
	if router.mapped() != 0 {
		t.Fatal("the home engine left its mapping at the router when it stopped")
	}
}
