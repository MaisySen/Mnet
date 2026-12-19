package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// reportedEndpoints is a control plane that keeps the last endpoint list a
// device reported.
type reportedEndpoints struct {
	*httptest.Server
	mu   sync.Mutex
	last []string
	seen bool
}

func newReportedEndpoints(t *testing.T) *reportedEndpoints {
	t.Helper()
	c := &reportedEndpoints{}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/endpoints" {
			var up netmap.EndpointsUpdate
			if err := json.NewDecoder(r.Body).Decode(&up); err != nil {
				t.Errorf("endpoint report: %v", err)
			}
			c.mu.Lock()
			c.last, c.seen = up.Endpoints, true
			c.mu.Unlock()
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(c.Close)
	return c
}

func (c *reportedEndpoints) report(t *testing.T) []string {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.seen {
		t.Fatal("the device reported no endpoints")
	}
	out := slices.Clone(c.last)
	slices.Sort(out)
	return out
}

// Android 11 and later refuse an app the netlink socket that Go's
// net.Interfaces and net.InterfaceAddrs read ("netlinkrib: permission
// denied"). The phone then offered only the public address STUN found, and a
// computer on the same Wi-Fi had no address of the phone it could reach:
// with that computer's firewall refusing the phone's own first packets, the
// screen video went over the relay. The phone app now gives the daemon its
// addresses from Android's own network information.
func TestAPhoneOffersTheAddressesItsAppGivesWhenTheInterfaceListIsRefused(t *testing.T) {
	control := newReportedEndpoints(t)
	d := endpointReportDaemon(t, control.URL)
	d.interfaceAddrs = func() ([]string, error) { return nil, errors.New("route ip+net: netlinkrib: permission denied") }
	d.lastMap = &netmap.Map{Self: netmap.Node{IPv4: "100.64.0.9"}}
	port := int(d.bind.Port())

	// As on the phone before the fix: no list, no local address.
	d.discoverEndpoints(context.Background())
	if got := control.report(t); len(got) != 0 {
		t.Fatalf("with the interface list refused the device offered %v", got)
	}

	d.SetLocalAddresses([]string{
		"192.168.1.20",    // the phone's Wi-Fi address
		"10.20.30.40",     // another network of its own
		"192.168.1.20",    // the same address from a second report
		"100.64.0.9",      // Mnet's own address
		"100.101.102.103", // inside the mesh range: another mesh VPN, or carrier NAT
		"127.0.0.1", "169.254.10.10", "224.0.0.251", "0.0.0.0", "255.255.255.255",
		"fe80::1",      // IPv6 link-local: reachable only with an interface named
		"2001:db8::20", // global IPv6: kept, the bind listens on IPv6 too
		"phone.example", "192.168.1.30%wlan0", "192.168.1.40:41641", "",
	})
	d.discoverEndpoints(context.Background())
	want := []string{fmt.Sprintf("10.20.30.40:%d", port), fmt.Sprintf("192.168.1.20:%d", port), fmt.Sprintf("[2001:db8::20]:%d", port)}
	if got := control.report(t); !slices.Equal(got, want) {
		t.Fatalf("the device offered %v, want %v", got, want)
	}

	// A later list replaces the earlier one: an address the phone no longer
	// has is not offered.
	d.SetLocalAddresses([]string{"172.16.5.6"})
	d.discoverEndpoints(context.Background())
	if got := control.report(t); !slices.Equal(got, []string{fmt.Sprintf("172.16.5.6:%d", port)}) {
		t.Fatalf("after the phone moved the device offered %v", got)
	}
	// An empty list from the phone means no local address, not "read the
	// interfaces again".
	d.interfaceAddrs = func() ([]string, error) { return []string{"192.168.77.77"}, nil }
	d.SetLocalAddresses(nil)
	d.discoverEndpoints(context.Background())
	if got := control.report(t); len(got) != 0 {
		t.Fatalf("with no network the device offered %v", got)
	}
}

// A computer reads its own interface list as before, with the same rules.
func TestTheInterfaceListIsReadWhenNoAppGivesAddresses(t *testing.T) {
	control := newReportedEndpoints(t)
	d := endpointReportDaemon(t, control.URL)
	d.interfaceAddrs = func() ([]string, error) {
		return []string{"192.168.1.5", "127.0.0.1", "100.64.0.3", "fe80::5"}, nil
	}
	d.discoverEndpoints(context.Background())
	if got := control.report(t); !slices.Equal(got, []string{fmt.Sprintf("192.168.1.5:%d", d.bind.Port())}) {
		t.Fatalf("the computer offered %v", got)
	}
}

// The control plane keeps 16 endpoints for one device, the first 16 in sorted
// order. A device with many addresses must leave room for its public one.
func TestLocalAddressesLeaveRoomForThePublicEndpoint(t *testing.T) {
	d := endpointReportDaemon(t, "http://127.0.0.1:9")
	var many []string
	for i := 1; i <= 40; i++ {
		many = append(many, fmt.Sprintf("10.0.%d.1", i))
	}
	d.SetLocalAddresses(many)
	local := d.localEndpoints(41641, "")
	if len(local) != maxLocalEndpoints {
		t.Fatalf("%d local endpoints offered, want %d", len(local), maxLocalEndpoints)
	}
	if maxLocalEndpoints >= 16 {
		t.Fatalf("maxLocalEndpoints %d leaves no room for the public endpoint", maxLocalEndpoints)
	}
	// The first ones the app listed are the ones kept.
	if !strings.HasPrefix(local[0], "10.0.1.1:") {
		t.Fatalf("the first local endpoint is %s", local[0])
	}
}
