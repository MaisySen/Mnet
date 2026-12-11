package control

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

func pendingKey(n int) string {
	raw := make([]byte, 32)
	raw[0], raw[1], raw[2] = byte(n), byte(n>>8), 0x5a
	return base64.StdEncoding.EncodeToString(raw)
}

func pendingStore(t *testing.T, policy PendingPolicy) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetPendingPolicy(policy); err != nil {
		t.Fatal(err)
	}
	if _, err = st.CreateNetwork("home"); err != nil {
		t.Fatal(err)
	}
	return st
}

// Anyone who knows a network name can ask to join it. Requests nobody has
// approved must not grow the state file and consume mesh addresses without
// limit, and a full queue must not stop joins that need no approval.
func TestPendingCapRefusesFurtherKeylessJoins(t *testing.T) {
	st := pendingStore(t, PendingPolicy{MaxPerNetwork: 3})
	other, err := st.CreateNetwork("other")
	if err != nil {
		t.Fatal(err)
	}
	var waiting []*netmap.JoinResponse
	for i := 0; i < 3; i++ {
		resp, err := st.Join(netmap.JoinRequest{Network: "home", Name: "wait", PubKey: pendingKey(i)})
		if err != nil || resp.Approved {
			t.Fatalf("request %d under the limit: %+v %v", i, resp, err)
		}
		waiting = append(waiting, resp)
	}
	before, err := os.ReadFile(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	cursor := st.data.NextIP[st.Network("home").ID]
	if _, err = st.Join(netmap.JoinRequest{Network: "home", Name: "flood", PubKey: pendingKey(100)}); !errors.Is(err, ErrPendingFull) {
		t.Fatalf("request over the limit: %v", err)
	}
	after, err := os.ReadFile(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) || len(st.Snapshot().Nodes) != 3 || st.data.NextIP[st.Network("home").ID] != cursor {
		t.Fatal("a refused request changed the store, the state file or the address cursor")
	}

	// A request already waiting keeps its place and can still be refreshed.
	if resp, err := st.Join(netmap.JoinRequest{Network: "home", Name: "wait", PubKey: pendingKey(0), NodeID: waiting[0].NodeID, NodeToken: waiting[0].NodeToken}); err != nil || resp.NodeID != waiting[0].NodeID {
		t.Fatalf("waiting device could not refresh its own request: %v", err)
	}
	// The limit is per network.
	if _, err = st.Join(netmap.JoinRequest{Network: "other", Name: "elsewhere", PubKey: pendingKey(101)}); err != nil {
		t.Fatalf("another network was blocked: %v", err)
	}
	// An auth-key join is approved at once and never waits.
	key, err := st.CreateAuthKey(st.Network("home").ID, "", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := st.Join(netmap.JoinRequest{Network: "home", Name: "keyed", PubKey: pendingKey(102), AuthKey: key.Key}); err != nil || !resp.Approved {
		t.Fatalf("auth-key join blocked by the pending limit: %+v %v", resp, err)
	}
	if _, err = st.Join(netmap.JoinRequest{Network: "home", Name: "flood", PubKey: pendingKey(100)}); !errors.Is(err, ErrPendingFull) {
		t.Fatalf("an approved join freed a pending slot: %v", err)
	}
	// Approving or denying a waiting request frees its slot.
	if err = st.ApproveNode(waiting[1].NodeID); err != nil {
		t.Fatal(err)
	}
	if _, err = st.Join(netmap.JoinRequest{Network: "home", Name: "next", PubKey: pendingKey(103)}); err != nil {
		t.Fatalf("approval did not free a slot: %v", err)
	}
	if err = st.DeleteNode(waiting[2].NodeID); err != nil {
		t.Fatal(err)
	}
	if _, err = st.Join(netmap.JoinRequest{Network: "home", Name: "later", PubKey: pendingKey(104)}); err != nil {
		t.Fatalf("denial did not free a slot: %v", err)
	}
	if _, err = st.Join(netmap.JoinRequest{Network: "home", Name: "flood", PubKey: pendingKey(100)}); !errors.Is(err, ErrPendingFull) {
		t.Fatalf("limit not restored after the freed slots were used: %v", err)
	}
	// The count survives a restart.
	reopened, err := Open(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	if err = reopened.SetPendingPolicy(PendingPolicy{MaxPerNetwork: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.Join(netmap.JoinRequest{Network: "home", Name: "flood", PubKey: pendingKey(100)}); !errors.Is(err, ErrPendingFull) {
		t.Fatalf("limit forgotten after restart: %v", err)
	}
	if _, err = reopened.Join(netmap.JoinRequest{Network: other.ID, Name: "elsewhere-2", PubKey: pendingKey(105)}); err != nil {
		t.Fatalf("other network blocked after restart: %v", err)
	}
}

// A device whose approval lapsed and that asked again is a known device
// waiting for renewal. It is neither counted as a new request nor expired.
func TestPendingLimitsLeavePreviouslyApprovedDevicesAlone(t *testing.T) {
	st := pendingStore(t, PendingPolicy{MaxPerNetwork: 1, MaxAge: time.Hour})
	first, err := st.Join(netmap.JoinRequest{Network: "home", Name: "known", PubKey: pendingKey(0)})
	if err != nil {
		t.Fatal(err)
	}
	if err = st.ApproveNode(first.NodeID); err != nil {
		t.Fatal(err)
	}
	if err = st.ExpireNode(first.NodeID); err != nil {
		t.Fatal(err)
	}
	renewed, err := st.Join(netmap.JoinRequest{Network: "home", Name: "known", PubKey: pendingKey(0), NodeID: first.NodeID, NodeToken: first.NodeToken})
	if err != nil || renewed.Approved {
		t.Fatalf("expired device re-request: %+v %v", renewed, err)
	}
	if _, err = st.Join(netmap.JoinRequest{Network: "home", Name: "new", PubKey: pendingKey(1)}); err != nil {
		t.Fatalf("a device awaiting renewal used the new-request slot: %v", err)
	}
	expired, err := st.ExpirePending(time.Now().Add(48 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(expired) != 1 || expired[0].Name != "new" {
		t.Fatalf("expired %+v, want only the never-approved request", expired)
	}
	if _, err = st.AuthorizeNode(first.NodeID, first.NodeToken); err != nil {
		t.Fatalf("previously approved device was expired as a pending request: %v", err)
	}
}

// A request nobody approves ends after a bounded age. Its address returns
// to the pool and its credential stops working, which is what a waiting
// device reads as "denied or removed, start again".
func TestPendingRequestsExpireAndReleaseTheirAddress(t *testing.T) {
	st := pendingStore(t, PendingPolicy{MaxPerNetwork: 2, MaxAge: time.Hour})
	old, err := st.Join(netmap.JoinRequest{Network: "home", Name: "old", PubKey: pendingKey(0)})
	if err != nil {
		t.Fatal(err)
	}
	oldIP := st.data.Nodes[old.NodeID].IPv4
	kept, err := st.Join(netmap.JoinRequest{Network: "home", Name: "approved", PubKey: pendingKey(1)})
	if err != nil {
		t.Fatal(err)
	}
	if err = st.ApproveNode(kept.NodeID); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if expired, err := st.ExpirePending(now.Add(59 * time.Minute)); err != nil || len(expired) != 0 {
		t.Fatalf("request expired before its age: %+v %v", expired, err)
	}
	fresh, err := st.Join(netmap.JoinRequest{Network: "home", Name: "fresh", PubKey: pendingKey(2)})
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.data.PendingSince[fresh.NodeID] = now.Add(30 * time.Minute)
	st.mu.Unlock()
	expired, err := st.ExpirePending(now.Add(61 * time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(expired) != 1 || expired[0].NodeID != old.NodeID || expired[0].Name != "old" || expired[0].NetworkName != "home" {
		t.Fatalf("expired %+v, want only the old request", expired)
	}
	if _, err = st.AuthorizeNode(old.NodeID, old.NodeToken); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired request still authorizes: %v", err)
	}
	if _, err = st.AuthorizeNode(fresh.NodeID, fresh.NodeToken); err != nil {
		t.Fatalf("younger request expired: %v", err)
	}
	if n, err := st.AuthorizeNode(kept.NodeID, kept.NodeToken); err != nil || !n.Approved {
		t.Fatalf("approved device expired: %v", err)
	}
	for _, n := range st.Snapshot().Nodes {
		if n.IPv4 == oldIP {
			t.Fatal("expired request still holds its mesh address")
		}
	}
	// Expiry is persisted, and frees the slot it used.
	reopened, err := Open(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	if err = reopened.SetPendingPolicy(PendingPolicy{MaxPerNetwork: 2, MaxAge: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if len(reopened.Snapshot().Nodes) != 2 {
		t.Fatalf("expiry not persisted: %d nodes", len(reopened.Snapshot().Nodes))
	}
	if _, err = reopened.Join(netmap.JoinRequest{Network: "home", Name: "replacement", PubKey: pendingKey(3)}); err != nil {
		t.Fatalf("expiry did not free a slot: %v", err)
	}
	// A failed save keeps every request: expiry is all or nothing.
	reopened.path = filepath.Join(reopened.path, "not-a-directory", "state.json")
	if expired, err := reopened.ExpirePending(now.Add(72 * time.Hour)); err == nil || len(expired) != 0 {
		t.Fatalf("failed save reported expiry: %+v %v", expired, err)
	}
	if len(reopened.Snapshot().Nodes) != 3 {
		t.Fatal("failed expiry save removed requests from the live store")
	}
}

func TestPendingPolicyRejectsNegativeBounds(t *testing.T) {
	st := pendingStore(t, PendingPolicy{})
	if st.SetPendingPolicy(PendingPolicy{MaxPerNetwork: -1}) == nil || st.SetPendingPolicy(PendingPolicy{MaxAge: -time.Second}) == nil {
		t.Fatal("negative pending bound accepted")
	}
	// Zero turns a bound off.
	for i := 0; i < DefaultMaxPendingPerNetwork+5; i++ {
		if _, err := st.Join(netmap.JoinRequest{Network: "home", Name: "open", PubKey: pendingKey(i)}); err != nil {
			t.Fatalf("request %d with the limit off: %v", i, err)
		}
	}
	if expired, err := st.ExpirePending(time.Now().Add(100 * 365 * 24 * time.Hour)); err != nil || len(expired) != 0 {
		t.Fatalf("expiry ran with the age bound off: %d %v", len(expired), err)
	}
}

// A store opens with the documented limits unless the operator changes them.
func TestStoreOpensWithDefaultPendingLimit(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.CreateNetwork("home"); err != nil {
		t.Fatal(err)
	}
	if got := st.PendingPolicy(); got.MaxPerNetwork != DefaultMaxPendingPerNetwork || got.MaxAge != DefaultPendingMaxAge {
		t.Fatalf("default pending policy %+v", got)
	}
	for i := 0; i < DefaultMaxPendingPerNetwork; i++ {
		if _, err := st.Join(netmap.JoinRequest{Network: "home", Name: "open", PubKey: pendingKey(i)}); err != nil {
			t.Fatalf("request %d under the default limit: %v", i, err)
		}
	}
	if _, err = st.Join(netmap.JoinRequest{Network: "home", Name: "open", PubKey: pendingKey(DefaultMaxPendingPerNetwork)}); !errors.Is(err, ErrPendingFull) {
		t.Fatalf("default limit not applied: %v", err)
	}
}

// State written before requests were tracked has no request times. Requests
// that were provably never approved are adopted at their creation time so
// an existing backlog is bounded too; a device that was approved before and
// is waiting for renewal is left for the operator.
func TestLegacyPendingRequestsAreAdoptedOnOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	created := time.Now().UTC().Add(-30 * 24 * time.Hour)
	neverExpiry := created.Add(DefaultKeyExpiry)
	renewedExpiry := time.Now().UTC().Add(DefaultKeyExpiry)
	legacy := map[string]any{
		"networks": map[string]any{"net-1": netmap.Network{ID: "net-1", Name: "home", CreatedAt: created}},
		"nodes": map[string]any{
			"node-never":    netmap.Node{ID: "node-never", NetworkID: "net-1", Name: "never", PubKey: pendingKey(0), IPv4: "100.64.0.1", CreatedAt: created, KeyExpiry: &neverExpiry},
			"node-renewing": netmap.Node{ID: "node-renewing", NetworkID: "net-1", Name: "renewing", PubKey: pendingKey(1), IPv4: "100.64.0.2", CreatedAt: created, KeyExpiry: &renewedExpiry},
			"node-sso":      netmap.Node{ID: "node-sso", NetworkID: "net-1", Name: "sso", User: "person@example.test", PubKey: pendingKey(2), IPv4: "100.64.0.3", CreatedAt: created, KeyExpiry: &neverExpiry},
			"node-ok":       netmap.Node{ID: "node-ok", NetworkID: "net-1", Name: "ok", PubKey: pendingKey(3), IPv4: "100.64.0.4", Approved: true, CreatedAt: created, KeyExpiry: &neverExpiry},
		},
		"auth_keys":   map[string]any{},
		"node_tokens": map[string]string{"node-never": "t0", "node-renewing": "t1", "node-sso": "t2", "node-ok": "t3"},
		"next_ip":     map[string]int{"net-1": 4},
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetPendingPolicy(PendingPolicy{MaxPerNetwork: 1, MaxAge: 7 * 24 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	if _, err = st.Join(netmap.JoinRequest{Network: "home", Name: "flood", PubKey: pendingKey(9)}); !errors.Is(err, ErrPendingFull) {
		t.Fatalf("legacy never-approved request not counted: %v", err)
	}
	expired, err := st.ExpirePending(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(expired) != 1 || expired[0].NodeID != "node-never" {
		t.Fatalf("expired %+v, want only the legacy never-approved request", expired)
	}
	if len(st.Snapshot().Nodes) != 3 {
		t.Fatal("legacy device with approval history was removed")
	}
	// Adoption happens once: a reopened store does not adopt the renewing
	// device later just because it is still unapproved.
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if expired, err = reopened.ExpirePending(time.Now().Add(365 * 24 * time.Hour)); err != nil || len(expired) != 0 {
		t.Fatalf("second open adopted more requests: %+v %v", expired, err)
	}
}

func pendingServer(t *testing.T, policy PendingPolicy) (*Server, *Store) {
	t.Helper()
	st := pendingStore(t, policy)
	s, _, err := NewServer(st, relay.NewHub(), "https://control.example.test", "pw")
	if err != nil {
		t.Fatal(err)
	}
	return s, st
}

func postJoin(s *Server, name string, key int) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/join", strings.NewReader(`{"network":"home","name":"`+name+`","pubkey":"`+pendingKey(key)+`"}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func auditLines(t *testing.T, s *Server) []auditEvent {
	t.Helper()
	raw, err := os.ReadFile(s.auditPath)
	if err != nil {
		t.Fatal(err)
	}
	var out []auditEvent
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var ev auditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("audit line %q: %v", line, err)
		}
		out = append(out, ev)
	}
	return out
}

// The device gets a retryable refusal, not a server fault or "not found",
// and the operator can read why in the audit log and the metrics.
func TestJoinRefusedWhilePendingQueueIsFull(t *testing.T) {
	s, _ := pendingServer(t, PendingPolicy{MaxPerNetwork: 1})
	if w := postJoin(s, "first", 0); w.Code != http.StatusOK {
		t.Fatalf("first request: %d %s", w.Code, w.Body)
	}
	w := postJoin(s, "second", 1)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("refusal: %d Retry-After %q %s", w.Code, w.Header().Get("Retry-After"), w.Body)
	}
	var body netmap.APIError
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || !strings.Contains(body.Error, "waiting for approval") {
		t.Fatalf("refusal body does not say why: %s", w.Body)
	}
	events := auditLines(t, s)
	last := events[len(events)-1]
	if last.Event != "join" || last.OK || last.Actor != "second" || !strings.Contains(last.Detail, "home") || !strings.Contains(last.Detail, "waiting for approval") {
		t.Fatalf("refusal not explained in the audit log: %+v", last)
	}
	s.sessions["fixture"] = time.Now().Add(time.Minute)
	for path, want := range map[string]string{
		"/admin/api/metrics": `"joins_refused_pending_full":1`,
		"/admin/api/state":   `"pending":{"max_per_network":1,"max_age_seconds":0,"full_networks":["`,
	} {
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: "mnet_admin", Value: "fixture"})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, r)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s does not report the full queue (%s): %d %s", path, want, rec.Code, rec.Body)
		}
	}
}

// Expiry runs from the server so it is audited, and a join that arrives
// while the queue is full of expired requests is admitted at once.
func TestServerExpiresPendingRequestsWithAnAuditTrail(t *testing.T) {
	s, st := pendingServer(t, PendingPolicy{MaxPerNetwork: 1, MaxAge: time.Hour})
	w := postJoin(s, "stale", 0)
	var first netmap.JoinResponse
	if err := json.Unmarshal(w.Body.Bytes(), &first); err != nil || w.Code != 200 {
		t.Fatalf("first request: %d %s", w.Code, w.Body)
	}
	st.mu.Lock()
	st.data.PendingSince[first.NodeID] = time.Now().Add(-2 * time.Hour)
	st.mu.Unlock()
	if w = postJoin(s, "arrival", 1); w.Code != http.StatusOK {
		t.Fatalf("join while the queue held only an expired request: %d %s", w.Code, w.Body)
	}
	var expiry *auditEvent
	for _, ev := range auditLines(t, s) {
		if ev.Event == "pending_expire" {
			ev := ev
			expiry = &ev
		}
	}
	if expiry == nil || !expiry.OK || expiry.Actor != "stale" || !strings.Contains(expiry.Detail, "home") || !strings.Contains(expiry.Detail, first.NodeID) {
		t.Fatalf("expiry not audited with the device and network: %+v", expiry)
	}
	// The waiting device polls this route. 401 is what it treats as
	// "denied or removed on the control plane; start again".
	status := httptest.NewRecorder()
	s.Handler().ServeHTTP(status, httptest.NewRequest("GET", "/api/join/status?node_id="+first.NodeID+"&token="+first.NodeToken, nil))
	if status.Code != http.StatusUnauthorized {
		t.Fatalf("expired request status poll: %d", status.Code)
	}
	if n := s.ExpirePending(); n != 0 {
		t.Fatalf("second sweep expired %d more", n)
	}
	r := httptest.NewRequest("GET", "/admin/api/metrics", nil)
	s.sessions["fixture"] = time.Now().Add(time.Minute)
	r.AddCookie(&http.Cookie{Name: "mnet_admin", Value: "fixture"})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	if !strings.Contains(rec.Body.String(), `"pending_expired":1`) {
		t.Fatalf("metrics do not count the expiry: %s", rec.Body)
	}
}
