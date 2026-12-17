package daemon

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

// multiesFixture is a real control server holding one approved device whose
// saved state says it was enrolled through Multies. joins counts /api/join.
type multiesFixture struct {
	store *control.Store
	hub   *relay.Hub
	ts    *httptest.Server
	dir   string
	node  string
	joins atomic.Int32
	// tokensInAddress counts join status requests that put the device's
	// token in the address.
	tokensInAddress atomic.Int32
}

func newMultiesFixture(t *testing.T) *multiesFixture {
	t.Helper()
	f := &multiesFixture{dir: t.TempDir()}
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.CreateNetwork("ws-fixture")
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAuthKey(network.ID, "fixture", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.store, f.hub = store, relay.NewHub()
	server, _, err := control.NewServer(store, f.hub, "http://fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	f.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/join" {
			f.joins.Add(1)
		}
		if r.URL.Path == "/api/join/status" {
			if strings.Contains(r.URL.RawQuery, "token=") {
				f.tokensInAddress.Add(1)
			}
			// Control reads the header form (contract Addendum 3, item 14).
			// The control server on this branch predates it and reads only the
			// address, so the fixture hands the headers over there.
			if id := r.Header.Get("X-Node-ID"); id != "" && r.URL.Query().Get("node_id") == "" {
				r.URL.RawQuery = url.Values{"node_id": {id}, "token": {r.Header.Get("X-Node-Token")}}.Encode()
			}
		}
		server.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(f.ts.Close)

	// What mobile writes after a Multies enrollment: an approved credential
	// and the marker, never an enrollment key.
	st := &State{}
	if err := st.EnsureKey(f.dir); err != nil {
		t.Fatal(err)
	}
	joined, err := store.Join(netmap.JoinRequest{Network: network.ID, Name: "phone", PubKey: st.PublicKey, AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	st.Server, st.Network, st.NodeName = f.ts.URL, network.ID, "phone"
	st.NodeID, st.NodeToken, st.Enrollment = joined.NodeID, joined.NodeToken, EnrollmentMulties
	if err := st.Save(f.dir); err != nil {
		t.Fatal(err)
	}
	f.node = joined.NodeID
	return f
}

func TestMultiesDeviceStartsWithItsCredentialAndNeverPostsAJoin(t *testing.T) {
	f := newMultiesFixture(t)
	noPublicStun(t)
	d, err := New(Config{StateDir: f.dir, TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Up("", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if st := d.Status(); st.Status != "up" || st.Removed {
		t.Fatalf("status = %s removed=%v", st.Status, st.Removed)
	}
	if n := f.joins.Load(); n != 0 {
		t.Fatalf("a Multies device posted %d join requests", n)
	}
	if n := f.tokensInAddress.Load(); n != 0 {
		t.Fatalf("a Multies device put its token in the address %d times", n)
	}
}

// The control plane answers "unknown node or token" once the device was
// removed or the server lost its state. A Multies device says so and stops
// asking: no keyless join that would file an approval request.
func TestMultiesDeviceRemovedWhileRunningIsMarkedAndDoesNotRejoin(t *testing.T) {
	f := newMultiesFixture(t)
	noPublicStun(t)
	d, err := New(Config{StateDir: f.dir, TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Up("", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := f.store.DeleteNode(f.node); err != nil {
		t.Fatal(err)
	}
	f.hub.Detach(f.node)
	waitStatus(t, d, "removed", func(st *Status) bool { return st.Removed })
	st := d.Status()
	if !strings.Contains(st.LastError, ErrRemoved.Error()) {
		t.Fatalf("last error = %q", st.LastError)
	}
	time.Sleep(300 * time.Millisecond)
	if n := f.joins.Load(); n != 0 {
		t.Fatalf("a removed Multies device posted %d join requests", n)
	}
	if got := d.State().NodeID; got != f.node {
		t.Fatalf("the saved identity changed to %q", got)
	}
}

func TestMultiesDeviceRemovedBeforeStartFailsWithErrRemoved(t *testing.T) {
	f := newMultiesFixture(t)
	if err := f.store.DeleteNode(f.node); err != nil {
		t.Fatal(err)
	}
	d, err := New(Config{StateDir: f.dir})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	_, err = d.Prepare("", "", "", "")
	if !errors.Is(err, ErrRemoved) {
		t.Fatalf("prepare err = %v; want ErrRemoved", err)
	}
	if !d.Status().Removed {
		t.Fatal("status does not say the device was removed")
	}
	if n := f.joins.Load(); n != 0 {
		t.Fatalf("a removed Multies device posted %d join requests", n)
	}
}

// An invite-joined device keeps the old behaviour: it joins again.
func TestInviteDeviceIsNeverMarkedRemoved(t *testing.T) {
	f := newMultiesFixture(t)
	st, err := LoadState(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Enrollment = ""
	if err := st.Save(f.dir); err != nil {
		t.Fatal(err)
	}
	d, err := New(Config{StateDir: f.dir})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Prepare("", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if f.joins.Load() == 0 {
		t.Fatal("an invite device did not join")
	}
	if d.Status().Removed {
		t.Fatal("an invite device was marked removed")
	}
}

func TestStatusNamesOwnersDevicesAndTheWorkspace(t *testing.T) {
	seen := time.UnixMilli(1_700_000_000_000).UTC()
	m := &netmap.Map{
		Network:       netmap.Network{Name: "ws-fixture", WorkspaceName: "From network"},
		WorkspaceName: "Fintex",
		Access:        1,
		Self:          netmap.Node{IPv4: "100.64.0.2", OwnerID: "u1", OwnerName: "Priya", DeviceName: "Priya's Galaxy", Platform: "android"},
		Peers: []netmap.Node{{
			Name: "sams-laptop", IPv4: "100.64.0.3", PubKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
			OwnerID: "u2", OwnerName: "Sam", DeviceName: "Sam's laptop", Platform: "windows", LastSeen: seen, YourAccess: "view",
		}},
	}
	d := &Daemon{state: &State{}, status: "up", lastMap: m}
	st := d.Status()
	if st.WorkspaceName != "Fintex" {
		t.Fatalf("workspace = %q", st.WorkspaceName)
	}
	if st.Self == nil || st.Self.OwnerID != "u1" || st.Self.OwnerName != "Priya" || st.Self.DeviceName != "Priya's Galaxy" || st.Self.Platform != "android" {
		t.Fatalf("self = %+v", st.Self)
	}
	if len(st.Peers) != 1 {
		t.Fatalf("peers = %+v", st.Peers)
	}
	p := st.Peers[0]
	if p.OwnerID != "u2" || p.OwnerName != "Sam" || p.DeviceName != "Sam's laptop" || p.Platform != "windows" || p.LastSeenMS != seen.UnixMilli() {
		t.Fatalf("peer = %+v", p)
	}

	// A map without a workspace name of its own uses the network's.
	m.WorkspaceName = ""
	if got := d.Status().WorkspaceName; got != "From network" {
		t.Fatalf("workspace from network = %q", got)
	}
	// An invite network names no owners.
	m.Self = netmap.Node{IPv4: "100.64.0.2"}
	if d.Status().Self != nil {
		t.Fatal("self reported for a map without owner fields")
	}
}

// A 403 on the map is a pause while Multies cannot be checked (contract L.7):
// the device keeps its credential and its place, and is never marked removed.
func TestMultiesDeviceRefusedWith403IsPausedNotRemoved(t *testing.T) {
	f := newMultiesFixture(t)
	noPublicStun(t)
	var refuse atomic.Bool
	inner := f.ts.Config.Handler
	f.ts.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuse.Load() && (r.URL.Path == "/api/map" || r.URL.Path == "/api/relay/ws") {
			http.Error(w, `{"error":"Paused while Multies cannot be checked."}`, http.StatusForbidden)
			return
		}
		inner.ServeHTTP(w, r)
	})
	d, err := New(Config{StateDir: f.dir, TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Up("", "", "", ""); err != nil {
		t.Fatal(err)
	}
	refuse.Store(true)
	d.NetworkChanged()
	waitStatus(t, d, "paused", func(st *Status) bool { return st.Paused })
	if st := d.Status(); st.Removed || st.Status == "down" {
		t.Fatalf("a paused device was marked removed or stopped: %+v", st)
	}
	refuse.Store(false)
	d.NetworkChanged()
	waitStatus(t, d, "resumed", func(st *Status) bool { return !st.Paused })
	if d.State().NodeID != f.node || f.joins.Load() != 0 {
		t.Fatal("the pause changed the identity or posted a join")
	}
}

// A sleeping control server answers 503 while it starts. A Multies device
// waits for it instead of failing or being marked removed.
func TestMultiesDeviceStartWaitsForASleepingServer(t *testing.T) {
	f := newMultiesFixture(t)
	var asleep atomic.Int32
	asleep.Store(2)
	inner := f.ts.Config.Handler
	f.ts.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/join/status" && asleep.Add(-1) >= 0 {
			w.Header().Set("Retry-After", "1")
			http.Error(w, `{"error":"Mnet is starting. Try again in a moment."}`, http.StatusServiceUnavailable)
			return
		}
		inner.ServeHTTP(w, r)
	})
	d, err := New(Config{StateDir: f.dir})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Prepare("", "", "", ""); err != nil {
		t.Fatalf("prepare against a waking server: %v", err)
	}
	if d.Status().Removed {
		t.Fatal("a waking server made the device removed")
	}
}

// A 403 on the very first map of a Multies device is a pause, not a refusal.
func TestMultiesDeviceRefusedAtStartIsPaused(t *testing.T) {
	f := newMultiesFixture(t)
	inner := f.ts.Config.Handler
	f.ts.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/map" {
			http.Error(w, `{"error":"Paused while Multies cannot be checked."}`, http.StatusForbidden)
			return
		}
		inner.ServeHTTP(w, r)
	})
	d, err := New(Config{StateDir: f.dir})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	_, err = d.Prepare("", "", "", "")
	if !errors.Is(err, ErrPaused) || errors.Is(err, ErrRemoved) {
		t.Fatalf("prepare err = %v; want ErrPaused", err)
	}
	if d.State().NodeID != f.node {
		t.Fatal("a pause changed the identity")
	}
}
