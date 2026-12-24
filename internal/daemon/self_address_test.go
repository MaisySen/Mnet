package daemon

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"fintex.au/mnet/internal/dns"
	"fintex.au/mnet/internal/ifacectl"
	"fintex.au/mnet/internal/netmap"
)

// A node the control plane forgot enrolls again while running and is assigned
// a new mesh address. Peers then send only to that address, but the interface
// and the DNS listener were configured once at startup and kept the old one:
// status said up while nothing crossed the mesh until a manual Down and Up.
func TestNewMeshAddressMovesInterfaceAndDNSListener(t *testing.T) {
	d := testDaemon(t)
	d.cfg.ManagedIface = true
	d.interfaceName = "mnet-test"
	d.meshAddr = "100.64.0.2"
	before, err := dns.New("100.64.0.2")
	if err != nil {
		t.Fatal(err)
	}
	d.dns = before

	var moves, listens []string
	fail := errors.New("fixture interface failure")
	var moveErr error
	oldMove, oldListen := readdressInterface, listenMeshDNS
	t.Cleanup(func() { readdressInterface, listenMeshDNS = oldMove, oldListen })
	readdressInterface = func(ifname, from, to string, mtu int) error {
		moves = append(moves, ifname+" "+from+" "+to)
		return moveErr
	}
	listenMeshDNS = func(addr string) (*dns.Server, error) {
		listens = append(listens, addr)
		return dns.New(addr)
	}

	d.applyMap(&netmap.Map{Version: 1, Network: netmap.Network{Name: "home"}, Self: netmap.Node{Approved: true, Name: "beta", IPv4: "100.64.0.2"}})
	if len(moves) != 0 || len(listens) != 0 || d.dns != before {
		t.Fatalf("unchanged address moved interface %v or DNS %v", moves, listens)
	}

	// Authorization withdrawal applies an empty map; that is not a new address.
	d.applyMap(&netmap.Map{})
	if len(moves) != 0 || len(listens) != 0 {
		t.Fatalf("empty map moved interface %v or DNS %v", moves, listens)
	}

	renewed := &netmap.Map{Version: 2, Network: netmap.Network{Name: "home"}, Self: netmap.Node{Approved: true, Name: "beta", IPv4: "100.64.0.5"}}
	moveErr = fail
	d.applyMap(renewed)
	if want := []string{"mnet-test 100.64.0.2 100.64.0.5"}; !reflect.DeepEqual(moves, want) {
		t.Fatalf("interface moves = %v, want %v", moves, want)
	}
	if len(listens) != 0 || d.dns != before {
		t.Fatal("DNS listener moved to an address the interface does not have")
	}
	if got := d.Status().LastError; !strings.Contains(got, fail.Error()) {
		t.Fatalf("failed interface move is not visible in status: %q", got)
	}

	// The next applied map retries, and success stops showing the failure.
	moveErr = nil
	d.applyMap(renewed)
	if len(moves) != 2 || moves[1] != moves[0] {
		t.Fatalf("interface move was not retried: %v", moves)
	}
	if want := []string{"100.64.0.5"}; !reflect.DeepEqual(listens, want) {
		t.Fatalf("DNS listener addresses = %v, want %v", listens, want)
	}
	if d.dns == before || d.dns == nil {
		t.Fatal("DNS listener for the old address was kept")
	}
	if got := d.Status().LastError; got != "" {
		t.Fatalf("recovered interface move still reported: %q", got)
	}

	d.applyMap(renewed)
	if len(moves) != 2 || len(listens) != 1 {
		t.Fatalf("settled address moved again: interface %v DNS %v", moves, listens)
	}
}

// Without the packet size the computer has its new address, and says what is
// missing.
func TestNewMeshAddressWithoutThePacketSize(t *testing.T) {
	d := testDaemon(t)
	d.cfg.ManagedIface = true
	d.interfaceName, d.meshAddr = "mnet-test", "100.64.0.2"
	oldMove, oldListen := readdressInterface, listenMeshDNS
	t.Cleanup(func() { readdressInterface, listenMeshDNS = oldMove, oldListen })
	moves := 0
	readdressInterface = func(ifname, from, to string, mtu int) error {
		moves++
		return &ifacectl.PacketSizeError{Ifname: ifname, MTU: mtu, Err: errors.New("fixture")}
	}
	listenMeshDNS = dns.New
	m := &netmap.Map{Version: 2, Self: netmap.Node{Approved: true, IPv4: "100.64.0.5"}}
	d.applyMap(m)
	d.applyMap(m)
	if moves != 1 || d.meshAddr != "100.64.0.5" || d.dns == nil {
		t.Errorf("moved %d times to %q, DNS %v", moves, d.meshAddr, d.dns)
	}
	d.status = "up"
	if st := d.Status(); !strings.Contains(st.Warning, "packet size (MTU 1280)") || st.LastError != "" {
		t.Errorf("status warns %q, with the error %q", st.Warning, st.LastError)
	}
	readdressInterface = func(string, string, string, int) error { return nil }
	d.applyMap(&netmap.Map{Version: 3, Self: netmap.Node{Approved: true, IPv4: "100.64.0.6"}})
	if got := d.Status().Warning; got != "" {
		t.Errorf("it still warns: %q", got)
	}
}

// Mobile VPN services own the tunnel address; the daemon must not run host
// interface commands for a tunnel it was handed.
func TestNewMeshAddressLeavesUnmanagedTunnelAlone(t *testing.T) {
	d := testDaemon(t)
	d.meshAddr = "100.64.0.2"
	oldMove := readdressInterface
	t.Cleanup(func() { readdressInterface = oldMove })
	readdressInterface = func(ifname, from, to string, mtu int) error {
		t.Errorf("unmanaged tunnel ran interface commands for %s", ifname)
		return nil
	}
	d.applyMap(&netmap.Map{Version: 2, Self: netmap.Node{Approved: true, IPv4: "100.64.0.5"}})
}
