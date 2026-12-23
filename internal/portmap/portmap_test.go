package portmap

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// pmpRouter is a home router's PCP and NAT-PMP service on the loopback.
type pmpRouter struct {
	t          *testing.T
	conn       *net.UDPConn
	external   netip.Addr
	natpmpOnly bool
	mu         sync.Mutex
	mapped     map[uint16]uint16   // internal port -> external port
	nonces     map[uint16][12]byte // internal port -> the PCP nonce that holds it
	clients    []netip.Addr        // PCP client addresses the requests gave
}

func newPMPRouter(t *testing.T, external string, natpmpOnly bool) *pmpRouter {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	r := &pmpRouter{t: t, conn: c, external: netip.MustParseAddr(external), natpmpOnly: natpmpOnly, mapped: map[uint16]uint16{}, nonces: map[uint16][12]byte{}}
	t.Cleanup(func() { c.Close() })
	go r.serve()
	return r
}

func (r *pmpRouter) port() uint16 { return uint16(r.conn.LocalAddr().(*net.UDPAddr).Port) }

func (r *pmpRouter) client() *Client {
	return &Client{Gateways: func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("127.0.0.1")} }, PMPPort: r.port(), NoUPnP: true}
}

func (r *pmpRouter) serve() {
	buf := make([]byte, 1100)
	for {
		n, from, err := r.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		req := buf[:n]
		var reply []byte
		switch {
		case n >= 2 && req[0] == pcpVersion && r.natpmpOnly:
			reply = make([]byte, 8)
			reply[1] = pcpResponse | req[1]
			binary.BigEndian.PutUint16(reply[2:], pmpUnsupported)
		case n == pcpMapSize && req[0] == pcpVersion && req[1] == pcpOpMap:
			reply = r.pcp(req, from)
		case n == 2 && req[0] == pmpVersion && req[1] == pmpOpAddress:
			reply = make([]byte, 12)
			reply[1] = pcpResponse | pmpOpAddress
			copy(reply[8:], r.external.AsSlice())
		case n == 12 && req[0] == pmpVersion && req[1] == pmpOpMapUDP:
			internal, lifetime := binary.BigEndian.Uint16(req[4:]), binary.BigEndian.Uint32(req[8:])
			external := r.mapPort(internal, binary.BigEndian.Uint16(req[6:]), lifetime)
			reply = make([]byte, 16)
			reply[1] = pcpResponse | pmpOpMapUDP
			binary.BigEndian.PutUint16(reply[8:], internal)
			binary.BigEndian.PutUint16(reply[10:], external)
			binary.BigEndian.PutUint32(reply[12:], lifetime)
		default:
			continue
		}
		r.conn.WriteToUDPAddrPort(reply, from)
	}
}

func (r *pmpRouter) mapPort(internal, suggested uint16, lifetime uint32) uint16 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if lifetime == 0 {
		delete(r.mapped, internal)
		return 0
	}
	if suggested == 0 {
		suggested = internal
	}
	r.mapped[internal] = suggested
	return suggested
}

func (r *pmpRouter) pcp(req []byte, from netip.AddrPort) []byte {
	client := netip.AddrFrom16([16]byte(req[8:24])).Unmap()
	r.mu.Lock()
	r.clients = append(r.clients, client)
	r.mu.Unlock()
	reply := make([]byte, pcpMapSize)
	copy(reply, req)
	reply[1] = pcpResponse | pcpOpMap
	if client != from.Addr().Unmap() || req[36] != udpProtocol {
		reply[3] = 12 // ADDRESS_MISMATCH, or a protocol it does not map
		return reply
	}
	internal, lifetime := binary.BigEndian.Uint16(req[40:]), binary.BigEndian.Uint32(req[4:])
	nonce := [12]byte(req[24:36])
	r.mu.Lock()
	held, taken := r.nonces[internal]
	if taken && held != nonce {
		r.mu.Unlock()
		reply[3] = 2 // NOT_AUTHORIZED: another request holds this mapping (RFC 6887 11.3)
		return reply
	}
	if lifetime == 0 {
		delete(r.nonces, internal)
	} else {
		r.nonces[internal] = nonce
	}
	r.mu.Unlock()
	external := r.mapPort(internal, binary.BigEndian.Uint16(req[42:]), lifetime)
	binary.BigEndian.PutUint16(reply[42:], external)
	ext := r.external.As16()
	copy(reply[44:60], ext[:])
	return reply
}

func (r *pmpRouter) mappedPort(internal uint16) (uint16, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.mapped[internal]
	return p, ok
}

func TestPCPMapsAndReleasesAPort(t *testing.T) {
	r := newPMPRouter(t, "203.0.113.7", false)
	m, err := r.client().Map(context.Background(), 41641, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if m.Method != "pcp" || m.External != netip.MustParseAddrPort("203.0.113.7:41641") || m.Internal != 41641 || m.Lifetime != 2*time.Hour {
		t.Fatalf("mapping %+v", m)
	}
	if got, ok := r.mappedPort(41641); !ok || got != 41641 {
		t.Fatal("the router holds no mapping")
	}
	r.mu.Lock()
	clients := slices.Clone(r.clients)
	r.mu.Unlock()
	if len(clients) != 1 || clients[0] != netip.MustParseAddr("127.0.0.1") {
		t.Fatalf("the requests named clients %v, not the address they came from", clients)
	}
	if err := m.Release(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.mappedPort(41641); ok {
		t.Fatal("the release left the mapping at the router")
	}
}

// A mapping is renewed before its lifetime runs out. PCP knows a mapping by
// the nonce of the request that made it and refuses any other for it, so a
// renewal is the same request again.
func TestAMappingIsRenewedByTheRequestThatMadeIt(t *testing.T) {
	for _, natpmpOnly := range []bool{false, true} {
		r := newPMPRouter(t, "203.0.113.7", natpmpOnly)
		m, err := r.client().Map(context.Background(), 41641, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		renewed, err := m.Renew(context.Background(), time.Hour)
		if err != nil {
			t.Fatalf("%s: renewal refused: %v", m.Method, err)
		}
		if renewed.External != m.External {
			t.Fatalf("%s: the renewal moved the mapping to %v", m.Method, renewed.External)
		}
		if err := renewed.Release(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, ok := r.mappedPort(41641); ok {
			t.Fatalf("%s: the release left the mapping", m.Method)
		}
	}
}

// Many routers in homes still speak only NAT-PMP, which answers a PCP
// request with "unsupported version".
func TestNATPMPIsUsedWhenTheRouterKnowsNoPCP(t *testing.T) {
	r := newPMPRouter(t, "198.51.100.20", true)
	m, err := r.client().Map(context.Background(), 51820, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if m.Method != "nat-pmp" || m.External != netip.MustParseAddrPort("198.51.100.20:51820") || m.Lifetime != time.Hour {
		t.Fatalf("mapping %+v", m)
	}
	if err := m.Release(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.mappedPort(51820); ok {
		t.Fatal("the release left the mapping at the router")
	}
}

// On a phone's mobile data, and on most networks away from home, nothing
// answers: one port refuses, another stays silent. That must not hold the
// endpoint discovery that waits for it.
func TestNoRouterIsAnsweredQuickly(t *testing.T) {
	silent, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	c := &Client{Gateways: func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("127.0.0.1")} }, PMPPort: uint16(silent.LocalAddr().(*net.UDPAddr).Port), NoUPnP: true}
	start := time.Now()
	if _, err := c.Map(context.Background(), 41641, time.Hour); !errors.Is(err, ErrNoRouter) {
		t.Fatalf("Map: %v", err)
	}
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Fatalf("a silent gateway held the request for %v", took)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	start = time.Now()
	c.Map(ctx, 41641, time.Hour)
	if took := time.Since(start); took > 400*time.Millisecond {
		t.Fatalf("a canceled request took %v", took)
	}
}

// upnpRouter is a home router's UPnP service: an SSDP responder and the
// HTTP server with its description and control address.
type upnpRouter struct {
	ssdp     *net.UDPConn
	web      *httptest.Server
	location func(web string) string
	desc     func(web string) string
	external string
	permOnly bool
	mu       sync.Mutex
	added    map[string]string
	deleted  bool
}

func newUPnPRouter(t *testing.T, options ...func(*upnpRouter)) *upnpRouter {
	t.Helper()
	r := &upnpRouter{external: "192.0.2.44",
		location: func(web string) string { return web + "/rootDesc.xml" },
		desc: func(string) string {
			return `<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device><deviceType>urn:schemas-upnp-org:device:InternetGatewayDevice:1</deviceType>
<serviceList><service><serviceType>urn:schemas-upnp-org:service:Layer3Forwarding:1</serviceType><controlURL>/ctl/L3F</controlURL></service></serviceList>
<deviceList><device><deviceType>urn:schemas-upnp-org:device:WANDevice:1</deviceType><deviceList><device><deviceType>urn:schemas-upnp-org:device:WANConnectionDevice:1</deviceType>
<serviceList><service><serviceType>urn:schemas-upnp-org:service:WANIPConnection:1</serviceType><controlURL>/ctl/IPConn</controlURL></service></serviceList>
</device></deviceList></device></deviceList></device></root>`
		}}
	for _, o := range options {
		o(r)
	}
	r.web = httptest.NewServer(http.HandlerFunc(r.serveHTTP))
	t.Cleanup(r.web.Close)
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	r.ssdp = c
	t.Cleanup(func() { c.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := c.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			if !strings.HasPrefix(string(buf[:n]), "M-SEARCH * HTTP/1.1\r\n") || !strings.Contains(string(buf[:n]), "InternetGatewayDevice") {
				continue
			}
			c.WriteToUDPAddrPort([]byte("HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=120\r\nST: urn:schemas-upnp-org:device:InternetGatewayDevice:1\r\nLOCATION: "+r.location(r.web.URL)+"\r\n\r\n"), from)
		}
	}()
	return r
}

func (r *upnpRouter) client() *Client {
	return &Client{Gateways: func() []netip.Addr { return nil }, SSDP: r.ssdp.LocalAddr().(*net.UDPAddr).AddrPort()}
}

func (r *upnpRouter) serveHTTP(w http.ResponseWriter, req *http.Request) {
	switch {
	case req.Method == http.MethodGet && req.URL.Path == "/rootDesc.xml":
		io.WriteString(w, r.desc(r.web.URL))
	case req.Method == http.MethodPost && req.URL.Path == "/ctl/IPConn":
		action := strings.Trim(req.Header.Get("SOAPAction"), `"`)
		body, _ := io.ReadAll(req.Body)
		args := soapValues(body)
		switch {
		case action == "urn:schemas-upnp-org:service:WANIPConnection:1#GetExternalIPAddress":
			io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:GetExternalIPAddressResponse xmlns:u="urn:schemas-upnp-org:service:WANIPConnection:1"><NewExternalIPAddress>`+r.external+`</NewExternalIPAddress></u:GetExternalIPAddressResponse></s:Body></s:Envelope>`)
		case action == "urn:schemas-upnp-org:service:WANIPConnection:1#AddPortMapping":
			if r.permOnly && args["NewLeaseDuration"] != "0" {
				w.WriteHeader(http.StatusInternalServerError)
				io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>725</errorCode><errorDescription>OnlyPermanentLeasesSupported</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`)
				return
			}
			r.mu.Lock()
			r.added = args
			r.mu.Unlock()
			io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:AddPortMappingResponse xmlns:u="urn:schemas-upnp-org:service:WANIPConnection:1"/></s:Body></s:Envelope>`)
		case action == "urn:schemas-upnp-org:service:WANIPConnection:1#DeletePortMapping":
			r.mu.Lock()
			r.deleted = args["NewExternalPort"] == r.added["NewExternalPort"] && args["NewProtocol"] == "UDP"
			r.mu.Unlock()
			io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:DeletePortMappingResponse xmlns:u="urn:schemas-upnp-org:service:WANIPConnection:1"/></s:Body></s:Envelope>`)
		default:
			http.Error(w, "unknown action", http.StatusBadRequest)
		}
	default:
		http.NotFound(w, req)
	}
}

func TestUPnPMapsAndReleasesAPort(t *testing.T) {
	r := newUPnPRouter(t)
	m, err := r.client().Map(context.Background(), 41641, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if m.Method != "upnp" || m.External != netip.MustParseAddrPort("192.0.2.44:41641") {
		t.Fatalf("mapping %+v", m)
	}
	if m, err = m.Renew(context.Background(), 2*time.Hour); err != nil {
		t.Fatalf("renewal: %v", err)
	}
	r.mu.Lock()
	added := r.added
	r.mu.Unlock()
	want := map[string]string{"NewExternalPort": "41641", "NewProtocol": "UDP", "NewInternalPort": "41641", "NewInternalClient": "127.0.0.1",
		"NewEnabled": "1", "NewPortMappingDescription": "Mnet", "NewLeaseDuration": "7200"}
	for k, v := range want {
		if added[k] != v {
			t.Fatalf("AddPortMapping %s=%q, want %q (all: %v)", k, added[k], v, added)
		}
	}
	if err := m.Release(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.deleted {
		t.Fatal("the release did not delete the mapping")
	}
}

// Some routers keep only mappings without a lease. Mnet then asks for one
// and still releases it when it stops.
func TestUPnPTakesARouterThatKeepsOnlyPermanentMappings(t *testing.T) {
	r := newUPnPRouter(t, func(r *upnpRouter) { r.permOnly = true })
	m, err := r.client().Map(context.Background(), 41641, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	lease := r.added["NewLeaseDuration"]
	r.mu.Unlock()
	if lease != "0" || m.Lifetime != 2*time.Hour {
		t.Fatalf("lease %q, lifetime %v", lease, m.Lifetime)
	}
}

// Whatever a device on the LAN answers to discovery, Mnet talks only to the
// router that answered: a description or control address anywhere else is
// not followed.
func TestUPnPFollowsNoAddressAwayFromTheRouter(t *testing.T) {
	for _, tc := range []struct {
		name     string
		location func(web string) string
		desc     func(web string) string
	}{
		{"location elsewhere", func(string) string { return "http://192.0.2.1:5000/rootDesc.xml" }, nil},
		{"location by name", func(web string) string { return strings.Replace(web, "127.0.0.1", "localhost", 1) + "/rootDesc.xml" }, nil},
		{"location not http", func(web string) string { return strings.Replace(web, "http:", "file:", 1) + "/rootDesc.xml" }, nil},
		{"base elsewhere", nil, func(string) string {
			return `<root><URLBase>http://192.0.2.1/</URLBase><device><serviceList><service><serviceType>urn:schemas-upnp-org:service:WANIPConnection:1</serviceType><controlURL>/ctl/IPConn</controlURL></service></serviceList></device></root>`
		}},
		{"control elsewhere", nil, func(string) string {
			return `<root><device><serviceList><service><serviceType>urn:schemas-upnp-org:service:WANIPConnection:1</serviceType><controlURL>http://192.0.2.1/ctl/IPConn</controlURL></service></serviceList></device></root>`
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newUPnPRouter(t, func(r *upnpRouter) {
				if tc.location != nil {
					r.location = tc.location
				}
				if tc.desc != nil {
					r.desc = tc.desc
				}
			})
			if m, err := r.client().Map(context.Background(), 41641, time.Hour); err == nil {
				t.Fatalf("mapped %+v", m)
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.added != nil {
				t.Fatal("a mapping was asked for")
			}
		})
	}
}

func TestDefaultGatewaysAreReadFromTheRouteTable(t *testing.T) {
	table := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"wlan0\t00000000\t0101A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0\n" +
		"wlan0\t0001A8C0\t00000000\t0001\t0\t0\t600\t00FFFFFF\t0\t0\t0\n" +
		"eth0\t00000000\t0100000A\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"tun0\t00000000\t00000000\t0001\t0\t0\t0\t00000000\t0\t0\t0\n" +
		"bad\t00000000\tzz\t0003\n"
	got := parseProcRoute([]byte(table))
	want := []netip.Addr{netip.MustParseAddr("192.168.1.1"), netip.MustParseAddr("10.0.0.1")}
	if !slices.Equal(got, want) {
		t.Fatalf("gateways %v, want %v", got, want)
	}
}

func TestLikelyGatewaysAreTheFirstAddressOfEachPrivateNetwork(t *testing.T) {
	got := LikelyGateways([]netip.Addr{
		netip.MustParseAddr("192.168.1.23"), netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("192.168.1.40"),
		netip.MustParseAddr("203.0.113.9"), netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("192.168.5.1"),
	})
	want := []netip.Addr{netip.MustParseAddr("192.168.1.1"), netip.MustParseAddr("10.0.0.1")}
	if !slices.Equal(got, want) {
		t.Fatalf("likely gateways %v, want %v", got, want)
	}
}

func TestOnlyAPublicExternalAddressIsWorthAdvertising(t *testing.T) {
	for addr, want := range map[string]bool{
		"203.0.113.7": true, "8.8.8.8": true,
		"192.168.1.1": false, "10.1.2.3": false, "172.16.0.1": false, // behind another NAT
		"100.64.1.2": false, "127.0.0.1": false, "169.254.1.1": false, "0.0.0.0": false, "2001:db8::1": false,
	} {
		if got := PublicIPv4(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: %v", addr, got)
		}
	}
}

// Router answers are untrusted datagrams and documents from the LAN.
func FuzzParseSSDP(f *testing.F) {
	f.Add([]byte("HTTP/1.1 200 OK\r\nLOCATION: http://192.168.1.1:5000/rootDesc.xml\r\n\r\n"))
	f.Add([]byte("HTTP/1.1 200 OK\r\nLOCATION: http://[::1]/x\r\n\r\n"))
	f.Fuzz(func(t *testing.T, msg []byte) {
		router := netip.MustParseAddr("192.168.1.1")
		if loc, ok := parseSSDP(msg, router); ok {
			if loc.url.Scheme != "http" || loc.url.Hostname() != "192.168.1.1" {
				t.Fatalf("accepted %v", loc.url)
			}
		}
	})
}

func FuzzParseDescription(f *testing.F) {
	f.Add([]byte(`<root><device><serviceList><service><serviceType>urn:schemas-upnp-org:service:WANIPConnection:1</serviceType><controlURL>/ctl</controlURL></service></serviceList></device></root>`))
	f.Add([]byte(`<root><URLBase>http://192.168.1.1:80/</URLBase><device><deviceList><device><deviceList><device><serviceList><service><serviceType>urn:schemas-upnp-org:service:WANPPPConnection:1</serviceType><controlURL>ctl</controlURL></service></serviceList></device></deviceList></device></deviceList></device></root>`))
	f.Fuzz(func(t *testing.T, body []byte) {
		router := netip.MustParseAddr("192.168.1.1")
		loc, _ := parseSSDP([]byte("HTTP/1.1 200 OK\r\nLOCATION: http://192.168.1.1:5000/d.xml\r\n\r\n"), router)
		if svc, err := parseDescription(body, loc); err == nil {
			if !strings.HasPrefix(svc.control, "http://192.168.1.1") {
				t.Fatalf("control address %q is not on the router", svc.control)
			}
		}
	})
}

func FuzzParsePCPAndNATPMP(f *testing.F) {
	var nonce [12]byte
	f.Add(pcpMapRequest(netip.MustParseAddr("192.168.1.5"), nonce, 41641, 41641, time.Hour, netip.Addr{}))
	f.Add([]byte{0, 0x81, 0, 1, 0, 0, 0, 0})
	f.Add([]byte{0, 128, 0, 0, 0, 0, 0, 1, 203, 0, 113, 7})
	f.Fuzz(func(t *testing.T, b []byte) {
		parsePCPMap(b, nonce, 41641)
		parseNATPMPMap(b, 41641)
		parseNATPMPAddress(b)
		soapValues(b)
	})
}
