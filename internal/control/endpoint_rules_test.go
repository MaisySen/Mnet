package control

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

func fileServer(t *testing.T) (*Server, *Store, *netmap.AuthKey) {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	network, err := st.CreateNetwork("home")
	if err != nil {
		t.Fatal(err)
	}
	key, err := st.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := NewServer(st, relay.NewHub(), "https://control.test", "fixture-admin")
	if err != nil {
		t.Fatal(err)
	}
	s.auditPath = ""
	return s, st, key
}

// A device that is only waiting for approval (anyone can make one on an
// invite network) may not report endpoints: they would be copied into the
// registry with no one having admitted the device.
func TestEndpointsAreRefusedForDevicesWaitingForApproval(t *testing.T) {
	s, st, key := fileServer(t)
	waiting, err := st.Join(netmap.JoinRequest{Network: "home", Name: "waiting", PubKey: fixturePubKey(1)})
	if err != nil || waiting.Approved {
		t.Fatalf("waiting join: %+v %v", waiting, err)
	}
	rec := serve(s, "POST", "/api/endpoints", `{"endpoints":["192.0.2.1:41641"]}`, nodeHeadersFor(*waiting))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("endpoints from a waiting device: %d %s", rec.Code, rec.Body)
	}
	for _, n := range st.Snapshot().Nodes {
		if n.ID == waiting.NodeID && len(n.Endpoints) != 0 {
			t.Fatal("a waiting device's endpoints were kept")
		}
	}
	member, err := st.Join(netmap.JoinRequest{Network: "home", Name: "member", PubKey: fixturePubKey(2), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	if rec := serve(s, "POST", "/api/endpoints", `{"endpoints":["192.0.2.1:41641"]}`, nodeHeadersFor(*member)); rec.Code != http.StatusOK {
		t.Fatalf("endpoints from an approved device: %d %s", rec.Code, rec.Body)
	}
}

// An endpoint is a literal address and port, nothing else, and a device
// keeps at most 16.
func TestEndpointsAreLiteralAddressesAndAtMostSixteen(t *testing.T) {
	_, st, key := fileServer(t)
	member, err := st.Join(netmap.JoinRequest{Network: "home", Name: "member", PubKey: fixturePubKey(1), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	reported := []string{
		"host.example:41641",            // a name, not an address
		"[fe80::1%eth0]:41641",          // an interface zone
		"192.0.2.1:0",                   // no port
		"192.0.2.1",                     // no port at all
		"192.0.2.1:41641:1",             // not an address and port
		"[2001:db8::1]:41641",           // kept
		strings.Repeat("1", 200) + ":1", // garbage
		"192.0.2.2:41641",               // kept
	}
	for i := 0; i < 30; i++ {
		reported = append(reported, fmt.Sprintf("198.51.100.%d:%d", i+1, 40000+i))
	}
	if err := st.SetEndpoints(member.NodeID, reported); err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, n := range st.Snapshot().Nodes {
		if n.ID == member.NodeID {
			kept = n.Endpoints
		}
	}
	if len(kept) != maxNodeEndpoints || maxNodeEndpoints != 16 {
		t.Fatalf("kept %d endpoints (limit %d): %v", len(kept), maxNodeEndpoints, kept)
	}
	for _, e := range kept {
		if strings.Contains(e, "host") || strings.Contains(e, "%") || strings.HasSuffix(e, ":0") || strings.Count(e, "1") > 40 {
			t.Fatalf("kept %q", e)
		}
	}
}

// A device's endpoints include its addresses on its own network, such as a
// phone's Wi-Fi address. They go to the devices of its own network, in their
// maps, and to no device of another network.
func TestEndpointsReachOnlyTheDevicesOfTheSameNetwork(t *testing.T) {
	_, st, key := fileServer(t)
	phone, err := st.Join(netmap.JoinRequest{Network: "home", Name: "phone", PubKey: fixturePubKey(1), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	computer, err := st.Join(netmap.JoinRequest{Network: "home", Name: "computer", PubKey: fixturePubKey(2), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateNetwork("other")
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := st.CreateAuthKey(other.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	outsider, err := st.Join(netmap.JoinRequest{Network: "other", Name: "outsider", PubKey: fixturePubKey(3), AuthKey: otherKey.Key})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetEndpoints(phone.NodeID, []string{"192.168.1.20:41641", "203.0.113.9:41641"}); err != nil {
		t.Fatal(err)
	}
	m, err := st.Map(computer.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Peers) != 1 || strings.Join(m.Peers[0].Endpoints, ",") != "192.168.1.20:41641,203.0.113.9:41641" {
		t.Fatalf("the computer on the same network was given %+v", m.Peers)
	}
	m, err = st.Map(outsider.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprint(m), "192.168.1.20") || len(m.Peers) != 0 {
		t.Fatalf("a device of another network was given %+v", m)
	}
}

func randomRoute() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[0] = 0x20
	return fmt.Sprintf("%x:%x:%x:%x:%x:%x:%x:%x/128", b[0:2], b[2:4], b[4:6], b[6:8], b[8:10], b[10:12], b[12:14], b[14:16])
}

// A device waiting for approval keeps at most 8 of the routes it offers; an
// approved one keeps up to 256 as before.
func TestWaitingDevicesKeepAtMostEightRoutes(t *testing.T) {
	_, st, key := fileServer(t)
	var routes []string
	for i := 0; i < 40; i++ {
		routes = append(routes, randomRoute())
	}
	waiting, err := st.Join(netmap.JoinRequest{Network: "home", Name: "waiting", PubKey: fixturePubKey(1), Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	member, err := st.Join(netmap.JoinRequest{Network: "home", Name: "member", PubKey: fixturePubKey(2), AuthKey: key.Key, Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range st.Snapshot().Nodes {
		switch n.ID {
		case waiting.NodeID:
			if len(n.Routes) != maxPendingRoutes || maxPendingRoutes != 8 {
				t.Fatalf("waiting device kept %d routes", len(n.Routes))
			}
		case member.NodeID:
			if len(n.Routes) != 40 {
				t.Fatalf("approved device kept %d routes", len(n.Routes))
			}
		}
	}
}

// With the state in Multies, endpoints are not stored: they are reported
// again within a minute of a restart and only made the blob larger.
func TestRemoteEndpointsAreNotStored(t *testing.T) {
	f := readyRemote(t)
	key, err := f.st.CreateAuthKey(f.st.Network("home").ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	member, err := f.st.Join(netmap.JoinRequest{Network: "home", Name: "member", PubKey: fixturePubKey(1), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	if rec := serve(f.s, "POST", "/api/endpoints", `{"endpoints":["192.0.2.1:41641","198.51.100.2:41641"]}`, nodeHeadersFor(*member)); rec.Code != 200 {
		t.Fatalf("endpoints: %d", rec.Code)
	}
	if err := f.st.FlushState(false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.CreateNetwork("second"); err != nil {
		t.Fatal(err)
	}
	data, _ := f.stored(t)
	if n := data.Nodes[member.NodeID]; n == nil || len(n.Endpoints) != 0 || n.LastSeen.IsZero() {
		t.Fatalf("stored device: %+v", n)
	}
	if !strings.Contains(fmt.Sprint(f.st.Snapshot().Nodes[0].Endpoints, f.st.Snapshot().Nodes), "192.0.2.1:41641") {
		t.Fatal("the endpoints are gone from the live registry")
	}
}

// A registry over the size limit never blocks a change that makes it
// smaller: a removal is still sent, while a change that adds to it is not.
func TestRemoteRegistryOverTheLimitStillTakesRemovals(t *testing.T) {
	f := readyRemote(t)
	key, err := f.st.CreateAuthKey(f.st.Network("home").ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	var routes []string
	for i := 0; i < 100; i++ {
		routes = append(routes, randomRoute())
	}
	a, err := f.st.Join(netmap.JoinRequest{Network: "home", Name: "a", PubKey: fixturePubKey(1), AuthKey: key.Key, Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Join(netmap.JoinRequest{Network: "home", Name: "b", PubKey: fixturePubKey(2), AuthKey: key.Key, Routes: routes}); err != nil {
		t.Fatal(err)
	}
	// The limit is now below the stored registry.
	stored := f.st.remote.status().BlobChars
	f.st.remote.maxChars = stored - 1000
	puts := f.fake.state.putCount()
	if _, err := f.st.Join(netmap.JoinRequest{Network: "home", Name: "c", PubKey: fixturePubKey(3), AuthKey: key.Key, Routes: routes}); err == nil {
		t.Fatal("a change that grows a registry over the limit was saved")
	}
	if f.fake.state.putCount() != puts {
		t.Fatal("a registry over the limit was sent to grow")
	}
	if err := f.st.DeleteNode(a.NodeID); err != nil {
		t.Fatalf("removal from a registry over the limit: %v", err)
	}
	if f.fake.state.putCount() != puts+1 {
		t.Fatal("the removal was not sent")
	}
	if data, _ := f.stored(t); data.Nodes[a.NodeID] != nil {
		t.Fatal("the removal was not stored")
	}
}

// The review's case: outsiders only, each with a device waiting on the
// invite network that offers 256 routes and reports 64 long endpoints.
// The registry stays far under the limit and a denial is still stored.
func TestRemoteOutsidersCannotGrowTheRegistryPastTheLimit(t *testing.T) {
	fake := newFakeMulties(t)
	f := newRemote(t, fake, newStateKeyText(t))
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	victim := newFixtureDevice(t).enrollVia(t, f.s, fake, "fixture-code-0000000001", teamA)
	ids := enrollmentIDs(f.st)
	long := func() string {
		b := make([]byte, 90)
		rand.Read(b)
		return base64.RawURLEncoding.EncodeToString(b)[:120]
	}
	for i := 0; i < DefaultMaxPendingPerNetwork; i++ {
		var routes []string
		for j := 0; j < maxNodeRoutes; j++ {
			routes = append(routes, randomRoute())
		}
		resp, err := f.st.Join(netmap.JoinRequest{Network: "home", Name: fmt.Sprintf("p%d", i), PubKey: fixturePubKey(1000 + i), Routes: routes})
		if err != nil {
			t.Fatalf("waiting join %d: %v", i, err)
		}
		var eps []string
		for j := 0; j < 64; j++ {
			eps = append(eps, long()+":1")
		}
		if rec := serve(f.s, "POST", "/api/endpoints", map[string]any{"endpoints": eps}, nodeHeadersFor(*resp)); rec.Code != http.StatusForbidden {
			t.Fatalf("endpoints from waiting device %d: %d", i, rec.Code)
		}
	}
	if chars := f.st.remote.status().BlobChars; chars > 200_000 {
		t.Fatalf("100 waiting devices made the stored registry %d characters", chars)
	}
	fake.mu.Lock()
	fake.denied[ids[victim.NodeID]] = true
	fake.mu.Unlock()
	f.s.multiesRecheck(t.Context())
	if code, _ := mapFor(t, f.s, victim.JoinResponse); code != http.StatusUnauthorized {
		t.Fatalf("denied device: %d", code)
	}
	if data, _ := f.stored(t); data.Nodes[victim.NodeID] != nil {
		t.Fatal("the denial was not stored")
	}
}

// The review's second case: approved devices (one member's own, enrolled
// through Multies) each report the most endpoints a device may keep. The
// endpoints are not stored, so the stored registry does not grow with them
// and a denial is still stored.
func TestRemoteApprovedDevicesEndpointsDoNotBlockRemovals(t *testing.T) {
	fake := newFakeMulties(t)
	f := newRemote(t, fake, newStateKeyText(t))
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	// 31 enrollments from one test address: pacing per address is not what
	// this checks.
	f.s.multiesLim = newIPLimiters(6000, 6000)
	f.s.multies.addrCalls = newIPLimiters(6000, 6000)
	victim := newFixtureDevice(t).enrollVia(t, f.s, fake, "fixture-code-0000000001", teamA)
	ids := enrollmentIDs(f.st)
	var devices []netmap.JoinResponse
	for i := 0; i < 30; i++ {
		d := newFixtureDevice(t).enrollVia(t, f.s, fake, fmt.Sprintf("fixture-code-2%015d", i), teamA)
		devices = append(devices, d.JoinResponse)
	}
	before := f.st.remote.status().BlobChars
	for i, d := range devices {
		var eps []string
		for j := 0; j < 64; j++ {
			eps = append(eps, fmt.Sprintf("[2001:db8:%x:%x::%x]:%d", i, j, i*64+j, 40000+j))
		}
		if rec := serve(f.s, "POST", "/api/endpoints", map[string]any{"endpoints": eps}, nodeHeadersFor(d)); rec.Code != http.StatusOK {
			t.Fatalf("endpoints: %d", rec.Code)
		}
	}
	if err := f.st.FlushState(false); err != nil {
		t.Fatal(err)
	}
	if after := f.st.remote.status().BlobChars; after > before+before/10 {
		t.Fatalf("endpoints grew the stored registry from %d to %d characters", before, after)
	}
	fake.mu.Lock()
	fake.denied[ids[victim.NodeID]] = true
	fake.mu.Unlock()
	f.s.multiesRecheck(t.Context())
	if data, _ := f.stored(t); data.Nodes[victim.NodeID] != nil {
		t.Fatal("the denial was not stored")
	}
}
