package control

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"fintex.au/mnet/internal/compat0100"
	"fintex.au/mnet/internal/netmap"
)

// endpointsIn returns the endpoints a peer's map gives for the device.
func endpointsIn(t *testing.T, st *Store, viewer string) []string {
	t.Helper()
	m, err := st.Map(viewer)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Peers) != 1 {
		t.Fatalf("map has %d peers", len(m.Peers))
	}
	return m.Peers[0].Endpoints
}

// A phone on mobile data reports a global IPv6 endpoint beside its IPv4
// ones. The server keeps it in the form netip writes, and every peer's map
// carries it, also as the released apps read the map.
func TestIPv6EndpointsReachThePeersMaps(t *testing.T) {
	_, st, key := fileServer(t)
	phone, err := st.Join(netmap.JoinRequest{Network: "home", Name: "phone", PubKey: fixturePubKey(1), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	computer, err := st.Join(netmap.JoinRequest{Network: "home", Name: "computer", PubKey: fixturePubKey(2), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	reported := []string{
		"203.0.113.9:41641",
		"[2001:db8:5::1]:41641",        // global: kept
		"[2001:DB8:5:0:0:0:0:2]:41641", // kept, written the one way
		"[::ffff:198.51.100.4]:41641",  // IPv4 written as IPv6: kept as IPv4
		"[fe80::1]:41641",              // link-local: unusable without a zone
		"[ff02::1]:41641",              // multicast
		"[::]:41641",                   // unspecified
		"0.0.0.0:41641",                // unspecified
		"[fd12:3456:789a:1::5]:41641",  // unique local: kept for peers on that LAN
	}
	if err := st.SetEndpoints(phone.NodeID, reported); err != nil {
		t.Fatal(err)
	}
	got := endpointsIn(t, st, computer.NodeID)
	want := []string{"198.51.100.4:41641", "203.0.113.9:41641", "[2001:db8:5::1]:41641", "[2001:db8:5::2]:41641", "[fd12:3456:789a:1::5]:41641"}
	if !slices.Equal(got, want) {
		t.Fatalf("the peer's map carries %q, want %q", got, want)
	}
	m, _ := st.Map(computer.NodeID)
	raw, _ := json.Marshal(m)
	var old compat0100.Map
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(old.Peers[0].Endpoints, want) {
		t.Fatalf("a released app reads %q", old.Peers[0].Endpoints)
	}
}

// The server keeps 16 endpoints of a device. IPv6 endpoints sort after
// every IPv4 one ('[' after the digits), so a cut by sorted order alone
// would drop all of them first, and with them the path a phone on mobile
// data most often has.
func TestIPv6EndpointsKeepTheirPlaceWhenADeviceReportsTooMany(t *testing.T) {
	_, st, key := fileServer(t)
	phone, err := st.Join(netmap.JoinRequest{Network: "home", Name: "phone", PubKey: fixturePubKey(1), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	computer, err := st.Join(netmap.JoinRequest{Network: "home", Name: "computer", PubKey: fixturePubKey(2), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	var reported []string
	for i := 0; i < 20; i++ {
		reported = append(reported, fmt.Sprintf("10.0.%d.2:41641", i))
	}
	reported = append(reported, "[2001:db8::1]:41641", "[2001:db8::2]:41641")
	if err := st.SetEndpoints(phone.NodeID, reported); err != nil {
		t.Fatal(err)
	}
	got := endpointsIn(t, st, computer.NodeID)
	if len(got) != maxNodeEndpoints {
		t.Fatalf("kept %d endpoints", len(got))
	}
	six := 0
	for _, e := range got {
		if strings.HasPrefix(e, "[") {
			six++
		}
	}
	if six != 2 {
		t.Fatalf("kept %d of 2 IPv6 endpoints: %q", six, got)
	}
	if !slices.IsSorted(got) {
		t.Fatalf("kept endpoints are not in sorted order: %q", got)
	}
	// And many IPv6 addresses cannot push out every IPv4 one either.
	reported = reported[:0]
	for i := 0; i < 20; i++ {
		reported = append(reported, netip.AddrPortFrom(netip.MustParseAddr(fmt.Sprintf("2001:db8::%x", i+1)), 41641).String())
	}
	reported = append(reported, "203.0.113.9:41641")
	if err := st.SetEndpoints(phone.NodeID, reported); err != nil {
		t.Fatal(err)
	}
	if got := endpointsIn(t, st, computer.NodeID); !slices.Contains(got, "203.0.113.9:41641") || len(got) != maxNodeEndpoints {
		t.Fatalf("the one IPv4 endpoint was pushed out: %q", got)
	}
}
