package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

func deviceRequest(s *Server, method, path, nodeID, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if nodeID != "" {
		r.Header.Set("X-Node-ID", nodeID)
	}
	if token != "" {
		r.Header.Set("X-Node-Token", token)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func leaveFixture(t *testing.T) (*Server, *Store, *netmap.JoinResponse, *netmap.JoinResponse) {
	t.Helper()
	s, st := pendingServer(t, PendingPolicy{})
	network := st.Network("home")
	key, err := st.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	join := func(name string, seed int) *netmap.JoinResponse {
		joined, err := st.Join(netmap.JoinRequest{Network: "home", Name: name, PubKey: pendingKey(seed), AuthKey: key.Key})
		if err != nil || !joined.Approved {
			t.Fatalf("join %s: %+v %v", name, joined, err)
		}
		return joined
	}
	return s, st, join("leaver", 1), join("stayer", 2)
}

// A device that is taken out of a network on the device itself must be able
// to say so. Without this its record stays in every peer's map, keeps its
// address and stays listed until an owner removes it by hand.
func TestDeviceCanRemoveItself(t *testing.T) {
	s, st, leaver, stayer := leaveFixture(t)
	network := st.Network("home")
	before, err := st.Map(stayer.NodeID)
	if err != nil || len(before.Peers) != 1 || before.Peers[0].Name != "leaver" {
		t.Fatalf("fixture map: %+v %v", before, err)
	}
	// A peer waiting on its map long poll must be woken by the removal.
	woken := make(chan int64, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { woken <- st.WaitForChangeContext(ctx, network.ID, before.Version, 30*time.Second) }()
	// Let the waiter register: a wait that starts after the change returns at once.
	deadline := time.Now().Add(5 * time.Second)
	for {
		st.mu.Lock()
		waiting := len(st.watchers[network.ID])
		st.mu.Unlock()
		if waiting == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("long poll never registered")
		}
		time.Sleep(time.Millisecond)
	}

	// No request body is needed, and one that is sent is not read.
	left := deviceRequest(s, "POST", "/api/leave", leaver.NodeID, leaver.NodeToken, "")
	if left.Code != http.StatusOK || !strings.HasPrefix(left.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("leave: %d %q %s", left.Code, left.Header().Get("Content-Type"), left.Body)
	}
	var answer map[string]any
	if err := json.Unmarshal(left.Body.Bytes(), &answer); err != nil || answer["ok"] != true {
		t.Fatalf("leave body: %s %v", left.Body, err)
	}
	if left.Body.Len() > 64 || left.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("leave answer is not small and uncached: %d bytes, %q", left.Body.Len(), left.Header().Get("Cache-Control"))
	}

	select {
	case version := <-woken:
		if version <= before.Version {
			t.Fatalf("long poll returned version %d, not past %d", version, before.Version)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the removal did not wake the peer's map long poll")
	}
	after, err := st.Map(stayer.NodeID)
	if err != nil || len(after.Peers) != 0 {
		t.Fatalf("peer still has the device that left: %+v %v", after, err)
	}
	for _, node := range st.Snapshot().Nodes {
		if node.ID == leaver.NodeID {
			t.Fatal("the device that left is still stored")
		}
	}
	if _, err := st.AuthorizeNode(leaver.NodeID, leaver.NodeToken); err != ErrNotFound {
		t.Fatalf("the credential of the device that left still resolves: %v", err)
	}
	if again := deviceRequest(s, "POST", "/api/leave", leaver.NodeID, leaver.NodeToken, ""); again.Code != http.StatusUnauthorized {
		t.Fatalf("second leave: %d %s", again.Code, again.Body)
	}
	// The other device is untouched.
	if _, err := st.AuthorizeNode(stayer.NodeID, stayer.NodeToken); err != nil {
		t.Fatalf("another device was removed too: %v", err)
	}

	var recorded *auditEvent
	raw := ""
	for _, event := range auditLines(t, s) {
		if event.Event == "node_leave" {
			if recorded != nil {
				t.Fatal("more than one leave was recorded")
			}
			recorded = &event
		}
		line, _ := json.Marshal(event)
		raw += string(line)
	}
	if recorded == nil || !recorded.OK || recorded.Actor != "leaver" || recorded.Detail != leaver.NodeID {
		t.Fatalf("leave audit event: %+v", recorded)
	}
	if strings.Contains(raw, leaver.NodeToken) {
		t.Fatal("the audit log holds the device token")
	}
}

// The client is written against the endpoints route's answers. Every way a
// caller can fail to be a current device must read the same on both routes.
func TestLeaveRefusesLikeEndpoints(t *testing.T) {
	s, st, leaver, stayer := leaveFixture(t)
	for name, credential := range map[string][2]string{
		"unknown device": {"node-000000000000000000000000", leaver.NodeToken},
		"wrong token":    {leaver.NodeID, stayer.NodeToken},
		"empty token":    {leaver.NodeID, ""},
		"no credential":  {"", ""},
	} {
		leave := deviceRequest(s, "POST", "/api/leave", credential[0], credential[1], "")
		endpoints := deviceRequest(s, "POST", "/api/endpoints", credential[0], credential[1], `{"endpoints":[]}`)
		if leave.Code != http.StatusUnauthorized || leave.Code != endpoints.Code || leave.Body.String() != endpoints.Body.String() {
			t.Errorf("%s: leave answered %d %s, endpoints %d %s", name, leave.Code, leave.Body, endpoints.Code, endpoints.Body)
		}
	}
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		leave := deviceRequest(s, method, "/api/leave", leaver.NodeID, leaver.NodeToken, "")
		endpoints := deviceRequest(s, method, "/api/endpoints", leaver.NodeID, leaver.NodeToken, "")
		if leave.Code != http.StatusMethodNotAllowed || leave.Body.String() != endpoints.Body.String() {
			t.Errorf("%s: leave answered %d %s, endpoints %d %s", method, leave.Code, leave.Body, endpoints.Code, endpoints.Body)
		}
	}
	if len(st.Snapshot().Nodes) != 2 {
		t.Fatal("a refused request removed a device")
	}
	// A body is not part of the contract: whatever is sent is ignored.
	if left := deviceRequest(s, "POST", "/api/leave", leaver.NodeID, leaver.NodeToken, `{"node_id":"`+stayer.NodeID+`"}`); left.Code != http.StatusOK {
		t.Fatalf("leave with a body: %d %s", left.Code, left.Body)
	}
	nodes := st.Snapshot().Nodes
	if len(nodes) != 1 || nodes[0].ID != stayer.NodeID {
		t.Fatalf("a body chose which device was removed: %+v", nodes)
	}
}

// A device that is still waiting for approval can withdraw its request,
// and an expired device is refused exactly as it is on the endpoints route.
func TestLeaveForWaitingAndExpiredDevices(t *testing.T) {
	s, st, leaver, _ := leaveFixture(t)
	waiting, err := st.Join(netmap.JoinRequest{Network: "home", Name: "waiting", PubKey: pendingKey(9)})
	if err != nil || waiting.Approved {
		t.Fatalf("pending join: %+v %v", waiting, err)
	}
	if left := deviceRequest(s, "POST", "/api/leave", waiting.NodeID, waiting.NodeToken, ""); left.Code != http.StatusOK {
		t.Fatalf("waiting device could not withdraw: %d %s", left.Code, left.Body)
	}
	if st.pendingCountLocked(st.Network("home").ID) != 0 {
		t.Fatal("the withdrawn request still holds a place in the waiting list")
	}
	if err := st.ExpireNode(leaver.NodeID); err != nil {
		t.Fatal(err)
	}
	leave := deviceRequest(s, "POST", "/api/leave", leaver.NodeID, leaver.NodeToken, "")
	endpoints := deviceRequest(s, "POST", "/api/endpoints", leaver.NodeID, leaver.NodeToken, `{"endpoints":[]}`)
	if leave.Code != endpoints.Code || leave.Body.String() != endpoints.Body.String() {
		t.Fatalf("expired device: leave %d %s, endpoints %d %s", leave.Code, leave.Body, endpoints.Code, endpoints.Body)
	}
}

// Each removal saves the whole state and wakes every peer. One address that
// joins and leaves in a loop must run out of budget, and a refused leave
// must leave the device in place.
func TestLeaveIsRateLimited(t *testing.T) {
	s, st := pendingServer(t, PendingPolicy{})
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s.leaveLim.now = func() time.Time { return clock }
	key, err := st.CreateAuthKey(st.Network("home").ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	accepted, limited := 0, 0
	var refused *netmap.JoinResponse
	for i := 0; i < 60; i++ {
		joined, err := st.Join(netmap.JoinRequest{Network: "home", Name: "churn", PubKey: pendingKey(100 + i), AuthKey: key.Key})
		if err != nil {
			t.Fatal(err)
		}
		switch left := deviceRequest(s, "POST", "/api/leave", joined.NodeID, joined.NodeToken, ""); left.Code {
		case http.StatusOK:
			accepted++
		case http.StatusTooManyRequests:
			limited++
			refused = joined
			if left.Header().Get("Retry-After") == "" || !strings.Contains(left.Body.String(), "error") {
				t.Fatalf("limited leave lacks Retry-After or a reason: %v %s", left.Header(), left.Body)
			}
		default:
			t.Fatalf("leave %d: %d %s", i, left.Code, left.Body)
		}
	}
	if accepted == 0 || limited == 0 || accepted > 30 {
		t.Fatalf("%d leaves accepted and %d limited from one address in one instant", accepted, limited)
	}
	if _, err := st.AuthorizeNode(refused.NodeID, refused.NodeToken); err != nil {
		t.Fatalf("a limited leave still removed the device: %v", err)
	}
	// A caller that is not a device gets the same answer as before, not a 429.
	if w := deviceRequest(s, "POST", "/api/leave", refused.NodeID, "mnet_wrong", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("limited address, wrong token: %d", w.Code)
	}
	clock = clock.Add(10 * time.Minute)
	if left := deviceRequest(s, "POST", "/api/leave", refused.NodeID, refused.NodeToken, ""); left.Code != http.StatusOK {
		t.Fatalf("leave after the budget refilled: %d %s", left.Code, left.Body)
	}
}
