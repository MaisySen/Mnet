package control

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// adminSession signs in to the dashboard API and returns the cookie.
func adminSession(t *testing.T, s *Server) *http.Cookie {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "https://control.test/admin/api/login", strings.NewReader(`{"password":"fixture-admin"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://control.test")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	for _, c := range rec.Result().Cookies() {
		if c.Name == "mnet_admin" {
			return c
		}
	}
	t.Fatalf("admin login: %d %s", rec.Code, rec.Body)
	return nil
}

func adminCall(s *Server, cookie *http.Cookie, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "https://control.test"+path, bytes.NewReader([]byte(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://control.test")
	r.AddCookie(cookie)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	return rec
}

func onlyLeft(t *testing.T, fake *fakeMultiesService, want string) {
	t.Helper()
	calls := fake.leftCalls()
	if len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != want {
		t.Fatalf("left notices %v, want one for %s", calls, want)
	}
}

func TestMultiesIsToldWhenADeviceLeaves(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	got := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	id := enrollmentIDs(st)[got.NodeID]
	rec := serve(s, http.MethodPost, "/api/leave", nil, nodeHeadersFor(got.JoinResponse))
	if rec.Code != 200 {
		t.Fatalf("leave: %d %s", rec.Code, rec.Body)
	}
	waitLeft(s)
	onlyLeft(t, fake, id)
}

func TestMultiesIsToldWhenAnOperatorRemovesADevice(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	got := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	id := enrollmentIDs(st)[got.NodeID]
	rec := adminCall(s, adminSession(t, s), "/admin/api/nodes/delete", `{"node_id":"`+got.NodeID+`"}`)
	if rec.Code != 200 {
		t.Fatalf("admin delete: %d %s", rec.Code, rec.Body)
	}
	waitLeft(s)
	onlyLeft(t, fake, id)
}

func TestMultiesIsToldWhenADeviceKeyExpires(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	got := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	id := enrollmentIDs(st)[got.NodeID]
	rec := adminCall(s, adminSession(t, s), "/admin/api/nodes/expire", `{"node_id":"`+got.NodeID+`"}`)
	if rec.Code != 200 {
		t.Fatalf("admin expire: %d %s", rec.Code, rec.Body)
	}
	if _, err := st.AuthorizeNode(got.NodeID, got.NodeToken); err != ErrNotFound {
		t.Fatalf("an expired Multies device was kept: %v", err)
	}
	waitLeft(s)
	onlyLeft(t, fake, id)

	// A key that runs out by age is found by the next check.
	later := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	laterID := enrollmentIDs(st)[later.NodeID]
	if err := st.ExpireNode(later.NodeID); err != nil {
		t.Fatal(err)
	}
	s.multiesRecheck(context.Background())
	waitLeft(s)
	calls := fake.leftCalls()
	if len(calls) != 2 || calls[1][0] != laterID {
		t.Fatalf("left notices %v", calls)
	}
}

func TestMultiesLeftNoticeIsRetriedThenGivenUp(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	got := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	_ = enrollmentIDs(st)
	fake.set("left", 503)
	serve(s, http.MethodPost, "/api/leave", nil, nodeHeadersFor(got.JoinResponse))
	waitLeft(s)
	if n := fake.count("left"); n != 3 {
		t.Fatalf("left tried %d times, want 3", n)
	}
	if s.metrics.MultiesLeftFailed != 1 {
		t.Fatal("failed notice not counted")
	}
	// A refusal is not retried.
	fake.set("left", 400)
	again := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	serve(s, http.MethodPost, "/api/leave", nil, nodeHeadersFor(again.JoinResponse))
	waitLeft(s)
	if n := fake.count("left"); n != 4 {
		t.Fatalf("refused notice tried %d more times", n-3)
	}
}

func TestOtherDevicesLeavingDoNotCallMulties(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	if _, err := st.CreateNetwork("home"); err != nil {
		t.Fatal(err)
	}
	key, _ := st.CreateAuthKey(st.Network("home").ID, "", true, 0)
	invited, err := st.Join(netmap.JoinRequest{Network: "home", Name: "laptop", PubKey: newFixtureDevice(t).pubKey, AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	serve(s, http.MethodPost, "/api/leave", nil, nodeHeadersFor(*invited))
	waitLeft(s)
	if fake.count("left") != 0 {
		t.Fatal("an invited device's leaving was sent to Multies")
	}
}

func TestOperatorCanRemoveOnlyAnEmptyNetwork(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	cookie := adminSession(t, s)
	empty, _ := st.CreateNetwork("empty")
	busy, _ := st.CreateNetwork("busy")
	if _, err := st.CreateAuthKey(empty.ID, "spare", true, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.SetNetworkSignInRule(empty.ID, SignInRule{AllowedEmailDomains: []string{"example.com"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Join(netmap.JoinRequest{Network: "busy", Name: "waiting", PubKey: newFixtureDevice(t).pubKey}); err != nil {
		t.Fatal(err)
	}
	rec := adminCall(s, cookie, "/admin/api/networks/delete", `{"network_id":"`+busy.ID+`"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Remove its devices first") || st.Network(busy.ID) == nil {
		t.Fatalf("busy network: %d %s", rec.Code, rec.Body)
	}
	rec = adminCall(s, cookie, "/admin/api/networks/delete", `{"network_id":"`+empty.ID+`"}`)
	if rec.Code != 200 || st.Network(empty.ID) != nil {
		t.Fatalf("empty network: %d %s", rec.Code, rec.Body)
	}
	for _, k := range st.Snapshot().AuthKeys {
		if k.NetworkID == empty.ID {
			t.Fatal("the removed network's auth key was kept")
		}
	}
	if _, err := st.NetworkSignInRule(empty.ID); err != ErrNotFound {
		t.Fatal("the removed network's sign-in rule was kept")
	}
	if rec := adminCall(s, cookie, "/admin/api/networks/delete", `{"network_id":"`+empty.ID+`"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("again: %d", rec.Code)
	}
	reopened, err := Open(st.Path())
	if err != nil || reopened.Network(empty.ID) != nil || reopened.Network(busy.ID) == nil {
		t.Fatalf("after restart: %v", err)
	}
	// The name can be used again.
	if _, err := st.CreateNetwork("empty"); err != nil {
		t.Fatal(err)
	}
	// Without a session nothing happens.
	r := httptest.NewRequest(http.MethodPost, "https://control.test/admin/api/networks/delete", strings.NewReader(`{"network_id":"`+busy.ID+`"}`))
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("without session: %d", rec.Code)
	}
}

func TestWorkspaceNetworkNames(t *testing.T) {
	for id, want := range map[string]string{
		"ws_fixture_a":                         "ws-ws-fixture-a",
		"0f8e2b6c-1a2b-4c3d-9e8f-001122334455": "ws-0f8e2b6c-1a2b-4c3d-9e8f-00112",
		"ABC":                                  "ws-abc",
		"a_______________________________b":    "ws-a",
	} {
		if got := workspaceNetworkBase(id); got != want || !nameRE.MatchString(got) {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
	st, err := Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateNetwork("ws-abc"); err != nil {
		t.Fatal(err)
	}
	// An operator's network with the same name is not adopted.
	got, err := st.EnrollMulties(MultiesEnrollment{WorkspaceID: "ABC", EnrollmentID: "enr_1", OwnerID: "user_1", Name: "phone", PubKey: newFixtureDevice(t).pubKey})
	if err != nil || got.Network.Name != "ws-abc-2" || got.Network.WorkspaceID != "ABC" {
		t.Fatalf("collision: %+v / %v", got, err)
	}
	// Two workspaces whose IDs share their first characters get two networks.
	long := strings.Repeat("x", 40)
	one, _ := st.EnrollMulties(MultiesEnrollment{WorkspaceID: long + "1", EnrollmentID: "enr_2", OwnerID: "user_1", PubKey: newFixtureDevice(t).pubKey})
	two, _ := st.EnrollMulties(MultiesEnrollment{WorkspaceID: long + "2", EnrollmentID: "enr_3", OwnerID: "user_1", PubKey: newFixtureDevice(t).pubKey})
	if one.Network.ID == two.Network.ID || one.Network.Name == two.Network.Name || len(two.Network.Name) > 32 {
		t.Fatalf("prefix workspaces: %q %q", one.Network.Name, two.Network.Name)
	}
}

func TestNodeNamesFromTheApp(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"fixture-phone", ""}:           "fixture-phone",
		{"Fixture Phone", ""}:           "fixture-phone",
		{"", "Fixture's Galaxy S23"}:    "fixture-s-galaxy-s23",
		{"", ""}:                        "device",
		{"!!!", "???"}:                  "device",
		{strings.Repeat("ab ", 30), ""}: "ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab",
	} {
		if got := nodeNameFor(in[0], in[1]); got != want || !nameRE.MatchString(got) {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestStoreRefusesTwoNetworksForOneWorkspace(t *testing.T) {
	st, err := Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := st.CreateNetwork("one")
	b, _ := st.CreateNetwork("two")
	st.mu.Lock()
	st.data.Networks[a.ID].WorkspaceID = "ws_same"
	st.data.Networks[b.ID].WorkspaceID = "ws_same"
	err = st.saveLocked()
	st.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(st.Path()); err == nil {
		t.Fatal("a state with two networks for one workspace was loaded")
	}
}

var _ = time.Second

// An expired Multies device cannot renew itself through /api/join, which
// would hide it from the removal of expired devices and from Multies.
func TestExpiredMultiesDeviceCannotRefreshThroughJoin(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	got := phone.enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	id := enrollmentIDs(st)[got.NodeID]
	if err := st.ExpireNode(got.NodeID); err != nil {
		t.Fatal(err)
	}
	network := st.Networks()[0]
	if _, err := st.Join(netmap.JoinRequest{Network: network.Name, Name: "fixture-phone", PubKey: phone.pubKey, NodeID: got.NodeID, NodeToken: got.NodeToken}); err != ErrNotFound {
		t.Fatalf("expired device refreshed itself: %v", err)
	}
	rec := serve(s, http.MethodPost, "/api/join", map[string]string{"network": network.Name, "name": "fixture-phone", "pubkey": phone.pubKey}, nodeHeadersFor(got.JoinResponse))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("join route: %d %s", rec.Code, rec.Body)
	}
	s.multiesRecheck(context.Background())
	if _, err := st.AuthorizeNode(got.NodeID, got.NodeToken); err != ErrNotFound {
		t.Fatalf("expired device kept: %v", err)
	}
	waitLeft(s)
	onlyLeft(t, fake, id)
}
