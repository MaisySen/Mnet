package daemon

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

// leaveControl is a real control plane with one network and a reusable key.
// It answers the device's leave request the way the control plane contract
// says: same credential headers as an endpoint report, no body, 200.
type leaveControl struct {
	*httptest.Server
	store   *control.Store
	network string
	key     string

	mu     sync.Mutex
	leaves []string // node id of each accepted leave request
	hang   bool     // hold leave requests until the caller gives up
}

func newLeaveControl(t *testing.T, network string) *leaveControl {
	t.Helper()
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.CreateNetwork(network)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAuthKey(created.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	server, _, err := control.NewServer(store, relay.NewHub(), "http://fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	c := &leaveControl{store: store, network: network, key: key.Key}
	real := server.Handler()
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/leave" {
			real.ServeHTTP(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		hang := c.hang
		c.mu.Unlock()
		if hang {
			<-r.Context().Done()
			return
		}
		id, token := r.Header.Get("X-Node-ID"), r.Header.Get("X-Node-Token")
		if r.Method != http.MethodPost || len(body) != 0 || id == "" || token == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if _, err := store.AuthorizeNode(id, token); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		c.mu.Lock()
		c.leaves = append(c.leaves, id)
		c.mu.Unlock()
		w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(c.Close)
	return c
}

func (c *leaveControl) left() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.leaves...)
}

func leaveDaemon(t *testing.T) (*Daemon, string) {
	t.Helper()
	noPublicStun(t)
	dir := t.TempDir()
	d, err := New(Config{StateDir: dir, LocalDNS: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d, dir
}

func joinNetwork(t *testing.T, d *Daemon, c *leaveControl) {
	t.Helper()
	if err := d.SetTUN(tuntest.NewChannelTUN().TUN()); err != nil {
		t.Fatal(err)
	}
	if err := d.Up(c.URL, c.network, "roamer", c.key); err != nil {
		t.Fatalf("join %s: %v", c.network, err)
	}
	waitStatus(t, d, "joined "+c.network, func(st *Status) bool { return st.Status == "up" && st.Network == c.network })
}

func noSavedState(t *testing.T, dir, label string) {
	t.Helper()
	if _, err := os.Lstat(statePath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s: the saved identity is still on disk (%v)", label, err)
	}
}

// The whole point: a device that joined one network can leave it and join
// another, on another server, with the same state directory.
func TestLeaveThenJoinAnotherNetworkWithTheSameStateDirectory(t *testing.T) {
	home, office := newLeaveControl(t, "home"), newLeaveControl(t, "office")
	d, dir := leaveDaemon(t)
	joinNetwork(t, d, home)
	first := d.State()

	// Without leaving, the saved identity pins the device to its network.
	d.Down()
	if err := d.Up(office.URL, office.network, "roamer", office.key); err == nil || !strings.Contains(err.Error(), "already enrolled") {
		t.Fatalf("joining another network without leaving: %v", err)
	}
	joinNetwork(t, d, home)

	result, err := d.Leave()
	if err != nil {
		t.Fatal(err)
	}
	if !result.Left || result.Network != "home" || !result.ServerTold {
		t.Fatalf("leave result %+v", result)
	}
	if left := home.left(); len(left) != 1 || left[0] != first.NodeID {
		t.Fatalf("the server was told about %v, want the device %q once", left, first.NodeID)
	}
	noSavedState(t, dir, "after leave")
	st := d.Status()
	if st.Status != "down" || st.Server != "" || st.Network != "" || st.NodeName != "" || st.IPv4 != "" || st.PublicKey != "" || st.LastError != "" || len(st.Peers) != 0 {
		t.Fatalf("status after leave still describes the old network: %+v", st)
	}
	if left := d.State(); left.NodeID != "" || left.NodeToken != "" || left.AuthKey != "" || left.PrivateKey != "" {
		t.Fatal("the daemon still holds the old identity in memory")
	}

	joinNetwork(t, d, office)
	second := d.State()
	if second.PublicKey == "" || second.PublicKey == first.PublicKey {
		t.Fatal("the second network was given the first network's device key")
	}
	if second.NodeID == first.NodeID || second.Server != office.URL || second.Network != "office" {
		t.Fatalf("joined %q on %q as %q", second.Network, second.Server, second.NodeID)
	}
	if st := d.Status(); st.Network != "office" || st.IPv4 == "" {
		t.Fatalf("status in the second network: %+v", st)
	}
	if len(office.left()) != 0 || len(home.left()) != 1 {
		t.Fatal("joining the second network sent a leave request")
	}
	// A restart finds the second network, and only that.
	d.Close()
	saved, err := LoadState(dir)
	if err != nil || saved.Network != "office" || saved.NodeID != second.NodeID {
		t.Fatalf("saved state after the second join: %+v, %v", saved, err)
	}
}

// Leaving must not depend on the server: a device whose server is gone, or
// that is offline, still leaves, and says the server was not told.
func TestLeaveWithoutTheServerStillLeavesThisDevice(t *testing.T) {
	previous := leaveNotifyTimeout
	leaveNotifyTimeout = 200 * time.Millisecond
	defer func() { leaveNotifyTimeout = previous }()
	for _, outage := range []string{"gone", "silent", "forgotten"} {
		t.Run(outage, func(t *testing.T) {
			home := newLeaveControl(t, "home")
			d, dir := leaveDaemon(t)
			joinNetwork(t, d, home)
			switch outage {
			case "gone":
				home.CloseClientConnections()
				home.Close()
			case "silent":
				home.mu.Lock()
				home.hang = true
				home.mu.Unlock()
			case "forgotten":
				if err := home.store.DeleteNode(d.State().NodeID); err != nil {
					t.Fatal(err)
				}
			}
			started := time.Now()
			result, err := d.Leave()
			if err != nil {
				t.Fatal(err)
			}
			if time.Since(started) > 5*time.Second {
				t.Fatalf("leave waited %v for a server that does not answer", time.Since(started))
			}
			if !result.Left || result.Network != "home" || result.ServerTold {
				t.Fatalf("leave result %+v", result)
			}
			noSavedState(t, dir, "after leave")
			if st := d.Status(); st.Status != "down" || st.Network != "" {
				t.Fatalf("status after leave: %+v", st)
			}
		})
	}
}

func TestLeaveOnADeviceThatIsNotOnANetwork(t *testing.T) {
	d, dir := leaveDaemon(t)
	if result, err := d.Leave(); err != nil || result != (LeaveResult{}) {
		t.Fatalf("fresh device: %+v, %v", result, err)
	}
	// A key pair alone is not a network. It is left as it is.
	if err := d.Up("", "", "", ""); err == nil {
		t.Fatal("up without a target succeeded")
	}
	before, err := os.ReadFile(statePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if result, err := d.Leave(); err != nil || result != (LeaveResult{}) {
		t.Fatalf("device with only a key: %+v, %v", result, err)
	}
	if after, err := os.ReadFile(statePath(dir)); err != nil || string(after) != string(before) {
		t.Fatalf("leave changed the state of a device that is on no network: %v", err)
	}
}

// A running daemon saves its state whenever the control plane makes it join
// again. Leave must end that work first, or the identity it removed comes
// back a moment later.
func TestLeaveIsNotUndoneByTheRunningDaemonSavingItsState(t *testing.T) {
	var joins, leaves atomic.Int32
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/join":
			joins.Add(1)
			json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "node", NodeToken: "fixture", Approved: true})
		case "/api/map":
			if r.URL.Query().Get("since") != "0" {
				// The control plane forgot this device: every poll makes
				// the daemon join again and save what it was given.
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			json.NewEncoder(w).Encode(netmap.Map{Version: 1, Network: netmap.Network{Name: "fixture"}, Self: netmap.Node{Approved: true, Name: "node", IPv4: "100.64.0.9"}})
		case "/api/leave":
			leaves.Add(1)
			w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer control.Close()
	for round := 0; round < 5; round++ {
		noPublicStun(t)
		dir := t.TempDir()
		d, err := New(Config{StateDir: dir, TUN: tuntest.NewChannelTUN().TUN()})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Up(control.URL, "fixture", "node", "fixture-key"); err != nil {
			t.Fatal(err)
		}
		before := joins.Load()
		deadline := time.Now().Add(10 * time.Second)
		for joins.Load() < before+3 {
			if time.Now().After(deadline) {
				t.Fatal("the running daemon never joined again")
			}
			time.Sleep(time.Millisecond)
		}
		result, err := d.Leave()
		if err != nil || !result.Left || !result.ServerTold {
			t.Fatalf("leave: %+v, %v", result, err)
		}
		after := joins.Load()
		noSavedState(t, dir, "right after leave")
		time.Sleep(100 * time.Millisecond)
		noSavedState(t, dir, "a moment after leave")
		if joins.Load() != after {
			t.Fatal("the daemon kept joining after it left")
		}
		d.Close()
		noSavedState(t, dir, "after close")
	}
	if leaves.Load() != 5 {
		t.Fatalf("%d leave requests for 5 leaves", leaves.Load())
	}
}

// A start that is still being retried has saved where it wants to go. Leave
// ends the retrying and forgets the target; there is no device on the
// server to remove.
func TestLeaveEndsAPendingStartRetryAndForgetsItsTarget(t *testing.T) {
	control := newOutageControl(t)
	d := retryDaemon(t, time.Hour)
	done := serviceStart(d, control.URL)
	waitStatus(t, d, "pending retry", pendingRetry(2))
	result, err := d.Leave()
	if err != nil || !result.Left || result.Network != "fixture" || !result.ServerTold {
		t.Fatalf("leave: %+v, %v", result, err)
	}
	ended(t, done, "after leave")
	if st := d.Status(); st.Status != "down" || st.StartRetry != nil || st.LastError != "" || st.Server != "" {
		t.Fatalf("status after leave: %+v", st)
	}
	control.reachable.Store(true)
	time.Sleep(100 * time.Millisecond)
	if control.joins.Load() != 1 {
		t.Fatal("a start was attempted after leave")
	}
}

func TestLeaveStillWorksOnAClosedNodeAndTwice(t *testing.T) {
	home := newLeaveControl(t, "home")
	d, dir := leaveDaemon(t)
	joinNetwork(t, d, home)
	d.Close()
	if result, err := d.Leave(); err != nil || !result.Left || !result.ServerTold {
		t.Fatalf("leave on a closed node: %+v, %v", result, err)
	}
	noSavedState(t, dir, "after leave")
	if result, err := d.Leave(); err != nil || result.Left {
		t.Fatalf("second leave: %+v, %v", result, err)
	}
	if len(home.left()) != 1 {
		t.Fatal("the second leave asked the server again")
	}
}

func TestLocalAPILeaveRoute(t *testing.T) {
	home := newLeaveControl(t, "home")
	d, dir := leaveDaemon(t)
	joinNetwork(t, d, home)
	handler := d.localAPIHandler("fixture-capability")
	call := func(method, token string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "http://mnetd/localapi/leave", nil)
		if token != "" {
			request.Header.Set(localapi.TokenHeader, token)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	if got := call(http.MethodPost, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("leave without the local capability: HTTP %d", got.Code)
	}
	if got := call(http.MethodGet, "fixture-capability"); got.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET leave: HTTP %d", got.Code)
	}
	if d.Status().Status != "up" {
		t.Fatal("a refused leave request stopped the device")
	}
	got := call(http.MethodPost, "fixture-capability")
	if got.Code != http.StatusOK || strings.TrimSpace(got.Body.String()) != `{"left":true,"network":"home","server_told":true}` {
		t.Fatalf("leave: HTTP %d %s", got.Code, got.Body.String())
	}
	noSavedState(t, dir, "after leave")
	got = call(http.MethodPost, "fixture-capability")
	if got.Code != http.StatusOK || strings.TrimSpace(got.Body.String()) != `{"left":false,"server_told":false}` {
		t.Fatalf("leave when on no network: HTTP %d %s", got.Code, got.Body.String())
	}
}

// When the saved identity cannot be removed the device has not left: it
// stays enrolled here and says so, whatever the server was told.
func TestLeaveReportsAnIdentityThatCouldNotBeRemoved(t *testing.T) {
	home := newLeaveControl(t, "home")
	d, dir := leaveDaemon(t)
	joinNetwork(t, d, home)
	d.Down()
	// A state path that cannot be removed: a directory that is not empty.
	if err := os.Remove(statePath(dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(statePath(dir)+"/held", 0o700); err != nil {
		t.Fatal(err)
	}
	result, err := d.Leave()
	if err == nil || result.Left {
		t.Fatalf("leave: %+v, %v", result, err)
	}
	if st := d.State(); st.NodeID == "" || st.Network != "home" {
		t.Fatal("the daemon forgot an identity that is still saved")
	}
	request := httptest.NewRequest(http.MethodPost, "http://mnetd/localapi/leave", nil)
	request.Header.Set(localapi.TokenHeader, "fixture-capability")
	recorder := httptest.NewRecorder()
	d.localAPIHandler("fixture-capability").ServeHTTP(recorder, request)
	body := recorder.Body.String()
	if recorder.Code != http.StatusInternalServerError || !strings.Contains(body, "could not be removed") || strings.Contains(body, dir) {
		t.Fatalf("local API leave: HTTP %d %q", recorder.Code, body)
	}
}
