package mobile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// leaveServer is a control server for one network. It hands out one device
// credential and counts the leave requests that present it.
type leaveServer struct {
	*httptest.Server
	leaves atomic.Int32
	joins  atomic.Int32
}

func newLeaveServer(t *testing.T, network, address string) *leaveServer {
	t.Helper()
	s := &leaveServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/join":
			s.joins.Add(1)
			json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: network + "-node", NodeToken: network + "-token", Approved: true})
		case "/api/map":
			json.NewEncoder(w).Encode(netmap.Map{Version: 1, Network: netmap.Network{Name: network}, Self: netmap.Node{Approved: true, Name: "phone", IPv4: address}})
		case "/api/leave":
			if r.Method != http.MethodPost || r.Header.Get("X-Node-ID") != network+"-node" || r.Header.Get("X-Node-Token") != network+"-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			s.leaves.Add(1)
			w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func stateFile(dir string) string { return filepath.Join(dir, "state.json") }

// The Android app leaves after its VPN service has stopped: the node that
// ran the mesh is closed, and a node made only to leave has never started.
func TestLeaveOnANodeThatWasNeverStartedInThisProcess(t *testing.T) {
	home, office := newLeaveServer(t, "home", "100.64.0.2"), newLeaveServer(t, "office", "100.64.9.2")
	dir := t.TempDir()
	service, err := NewNode(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Prepare(home.URL, "home", "phone", ""); err != nil {
		t.Fatal(err)
	}
	service.Close()

	fresh, err := NewNode(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if _, err := fresh.Prepare(office.URL, "office", "phone", ""); err == nil || !strings.Contains(err.Error(), "already enrolled") {
		t.Fatalf("joining another network without leaving: %v", err)
	}
	if err := fresh.Leave(); err != nil {
		t.Fatal(err)
	}
	if home.leaves.Load() != 1 {
		t.Fatalf("the server got %d leave requests", home.leaves.Load())
	}
	if _, err := os.Lstat(stateFile(dir)); !os.IsNotExist(err) {
		t.Fatalf("the saved identity is still on disk (%v)", err)
	}
	if fresh.LastFailureCode() != FailureNone || fresh.MeshIPv4() != "" {
		t.Fatalf("after leave: failure %q address %q", fresh.LastFailureCode(), fresh.MeshIPv4())
	}
	// Leaving again changes nothing and is not an error.
	if err := fresh.Leave(); err != nil || home.leaves.Load() != 1 {
		t.Fatalf("second leave: %v, %d requests", err, home.leaves.Load())
	}
	ip, err := fresh.Prepare(office.URL, "office", "phone", "")
	if err != nil || ip != "100.64.9.2" {
		t.Fatalf("join the second network: %q, %v", ip, err)
	}
}

func TestLeaveOnARunningNodeStopsItAndFreesTheStateDirectory(t *testing.T) {
	home, office := newLeaveServer(t, "home", "100.64.0.2"), newLeaveServer(t, "office", "100.64.9.2")
	dir := t.TempDir()
	n, err := NewNode(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	flow := newFakeFlow()
	if err := n.StartFlow(flow, home.URL, "home", "phone", ""); err != nil {
		t.Fatal(err)
	}
	if n.MeshIPv4() != "100.64.0.2" {
		t.Fatalf("running node address %q", n.MeshIPv4())
	}
	if err := n.Leave(); err != nil {
		t.Fatal(err)
	}
	if flow.cancels.Load() == 0 {
		t.Fatal("leave did not close the tunnel of the running node")
	}
	var st struct {
		Status  string `json:"status"`
		Network string `json:"network"`
		IPv4    string `json:"ipv4"`
	}
	if err := json.Unmarshal([]byte(n.Status()), &st); err != nil || st.Status != "down" || st.Network != "" || st.IPv4 != "" {
		t.Fatalf("status after leave: %s (%v)", n.Status(), err)
	}
	if home.leaves.Load() != 1 {
		t.Fatalf("the server got %d leave requests", home.leaves.Load())
	}
	if err := n.StartFlow(newFakeFlow(), office.URL, "office", "phone", ""); err != nil {
		t.Fatalf("join the second network on the same node: %v", err)
	}
	if n.MeshIPv4() != "100.64.9.2" {
		t.Fatalf("second network address %q", n.MeshIPv4())
	}
}

// An unreachable server is not an error for the app: the device left. Only
// an identity that is still on disk is.
func TestLeaveReturnsAnErrorOnlyWhenTheIdentityCouldNotBeRemoved(t *testing.T) {
	home := newLeaveServer(t, "home", "100.64.0.2")
	dir := t.TempDir()
	n, err := NewNode(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if _, err := n.Prepare(home.URL, "home", "phone", ""); err != nil {
		t.Fatal(err)
	}
	// A state path that cannot be removed: a directory that is not empty.
	saved, err := os.ReadFile(stateFile(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(stateFile(dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stateFile(dir), "held"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := n.Leave(); err == nil {
		t.Fatal("leave reported success with the identity still in place")
	}
	if err := os.RemoveAll(stateFile(dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile(dir), saved, 0o600); err != nil {
		t.Fatal(err)
	}
	home.CloseClientConnections()
	home.Close()
	if err := n.Leave(); err != nil {
		t.Fatalf("leave with the server gone: %v", err)
	}
	if _, err := os.Lstat(stateFile(dir)); !os.IsNotExist(err) {
		t.Fatalf("the saved identity is still on disk (%v)", err)
	}
}
