package control

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

func joinRequest(network, name string, key int, authKey string) netmap.JoinRequest {
	return netmap.JoinRequest{Network: network, Name: name, PubKey: fixturePubKey(key), AuthKey: authKey}
}

func leftFor(fake *fakeMultiesService, enrollment string) bool {
	for _, batch := range fake.leftCalls() {
		if slices.Contains(batch, enrollment) {
			return true
		}
	}
	return false
}

func presenceIDs(t *testing.T, s *Server, workspace string) []string {
	t.Helper()
	rec := serve(s, http.MethodGet, "/api/multies/presence?workspace_id="+workspace, nil, map[string]string{"Authorization": "Bearer " + fixtureServiceSecret})
	var answer struct {
		Devices []struct {
			EnrollmentID string `json:"enrollment_id"`
		} `json:"devices"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &answer) != nil {
		t.Fatalf("presence: %d %s", rec.Code, rec.Body)
	}
	var ids []string
	for _, d := range answer.Devices {
		ids = append(ids, d.EnrollmentID)
	}
	return ids
}

// gone checks that a device that left is refused everything at once.
func assertGone(t *testing.T, f *remoteFixture, d fixtureDevice, j enrolled, peer enrolled, enrollment, when string) {
	t.Helper()
	rec := serve(f.s, http.MethodGet, "/api/map", nil, nodeHeadersFor(j.JoinResponse))
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "unknown node or token") {
		t.Fatalf("%s: map of the device that left: %d %s", when, rec.Code, rec.Body)
	}
	if peerIDs(t, f.s, peer)[j.NodeID] {
		t.Fatalf("%s: the device that left is still in its peer's map", when)
	}
	if f.st.RelayAllowed(peer.NodeID, d.pubKey) {
		t.Fatalf("%s: the relay still admits the device that left", when)
	}
	if slices.Contains(presenceIDs(t, f.s, teamA.workspaceID), enrollment) {
		t.Fatalf("%s: presence still lists the device that left", when)
	}
}

// A device enrolled through Multies leaves while Multies is down (its
// state store and its left route). The leave answers 200 and takes effect
// at once; a check that still allows the enrollment does not bring it
// back; the stored removal and the left notice are retried every round,
// past the first minute, until both succeed.
func TestMultiesDeviceLeavingDuringAnOutageIsGoneAtOnceAndRemovedLater(t *testing.T) {
	fake := newFakeMulties(t)
	f := newRemote(t, fake, newStateKeyText(t))
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	leaver := newFixtureDevice(t)
	gone := leaver.enrollVia(t, f.s, fake, "fixture-code-0000000001", teamA)
	stays := newFixtureDevice(t).enrollVia(t, f.s, fake, "fixture-code-0000000002", teamA)
	id := enrollmentIDs(f.st)[gone.NodeID]

	fake.state.set(func(s *fakeStateStore) { s.putStatus = http.StatusServiceUnavailable })
	fake.set("left", http.StatusServiceUnavailable)
	if rec := serve(f.s, http.MethodPost, "/api/leave", nil, nodeHeadersFor(gone.JoinResponse)); rec.Code != http.StatusOK {
		t.Fatalf("leave while Multies is down: %d %s", rec.Code, rec.Body)
	}
	waitLeft(f.s)
	assertGone(t, f, leaver, gone, stays, id, "after leaving")

	// Multies still lists the device (it has not heard that it left), so
	// its checks allow it: it stays gone, through several rounds.
	tries := fake.count("left")
	for round := 0; round < 5; round++ {
		f.clock.Advance(MultiesCheckInterval)
		f.s.multiesRecheck(context.Background())
		assertGone(t, f, leaver, gone, stays, id, "after a check round")
	}
	if fake.count("left") < tries+5 {
		t.Fatalf("the left notice was not tried every round: %d tries before, %d after", tries, fake.count("left"))
	}

	// Multies comes back: one round stores the removal and tells Multies.
	fake.state.set(func(s *fakeStateStore) { s.putStatus = 0 })
	fake.set("left", 0)
	f.clock.Advance(MultiesCheckInterval)
	f.s.multiesRecheck(context.Background())
	if data, _ := f.stored(t); data.Nodes[gone.NodeID] != nil {
		t.Fatal("the removal was not stored once Multies was back")
	}
	if !leftFor(fake, id) {
		t.Fatal("Multies was not told that the device left")
	}
	f.st.mu.Lock()
	departed := len(f.st.departed)
	f.st.mu.Unlock()
	if departed != 0 {
		t.Fatalf("%d departures kept after both succeeded", departed)
	}
	calls := fake.count("left")
	f.clock.Advance(MultiesCheckInterval)
	f.s.multiesRecheck(context.Background())
	if fake.count("left") != calls {
		t.Fatal("Multies is told again after it accepted the notice")
	}
	if code, _ := mapFor(t, f.s, stays.JoinResponse); code != http.StatusOK {
		t.Fatalf("the device that stayed: %d", code)
	}
}

// An operator removing a device enrolled through Multies while Multies is
// down is answered 200 and takes effect at once, then is stored and told
// later. An invite-joined device keeps today's answer: not saved, kept.
func TestMultiesOperatorRemovalDuringAnOutageIsGoneAtOnce(t *testing.T) {
	fake := newFakeMulties(t)
	f := newRemote(t, fake, newStateKeyText(t))
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	cookie := adminSession(t, f.s)
	phone := newFixtureDevice(t)
	gone := phone.enrollVia(t, f.s, fake, "fixture-code-0000000001", teamA)
	stays := newFixtureDevice(t).enrollVia(t, f.s, fake, "fixture-code-0000000002", teamA)
	id := enrollmentIDs(f.st)[gone.NodeID]
	key, err := f.st.CreateAuthKey(f.st.Network("home").ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	member, err := f.st.Join(joinRequest("home", "member", 9, key.Key))
	if err != nil {
		t.Fatal(err)
	}

	fake.state.set(func(s *fakeStateStore) { s.putStatus = http.StatusServiceUnavailable })
	fake.set("left", http.StatusServiceUnavailable)
	if rec := adminCall(f.s, cookie, "/admin/api/nodes/delete", `{"node_id":"`+gone.NodeID+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("operator removal while Multies is down: %d %s", rec.Code, rec.Body)
	}
	waitLeft(f.s)
	assertGone(t, f, phone, gone, stays, id, "after the operator removed it")
	for _, n := range f.st.Snapshot().Nodes {
		if n.ID == gone.NodeID {
			t.Fatal("the dashboard still lists the device the operator removed")
		}
	}
	if rec := adminCall(f.s, cookie, "/admin/api/nodes/delete", `{"node_id":"`+member.NodeID+`"}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("invite-joined device removal while saves fail: %d", rec.Code)
	}
	if _, err := f.st.AuthorizeNode(member.NodeID, member.NodeToken); err != nil {
		t.Fatal("an invite-joined device whose removal failed is gone")
	}

	fake.state.set(func(s *fakeStateStore) { s.putStatus = 0 })
	fake.set("left", 0)
	f.clock.Advance(MultiesCheckInterval)
	f.s.multiesRecheck(context.Background())
	if data, _ := f.stored(t); data.Nodes[gone.NodeID] != nil || !leftFor(fake, id) {
		t.Fatal("the operator's removal was not stored and told once Multies was back")
	}
}

// A device that left can join again with the same key: the new enrollment
// is served, and the pending removal of the old one does not touch it.
func TestMultiesDeviceThatLeftCanEnrollAgainWithItsKey(t *testing.T) {
	fake := newFakeMulties(t)
	f := newRemote(t, fake, newStateKeyText(t))
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	phone := newFixtureDevice(t)
	first := phone.enrollVia(t, f.s, fake, "fixture-code-0000000001", teamA)
	oldID := enrollmentIDs(f.st)[first.NodeID]
	fake.state.set(func(s *fakeStateStore) { s.putStatus = http.StatusServiceUnavailable })
	fake.set("left", http.StatusServiceUnavailable)
	if rec := serve(f.s, http.MethodPost, "/api/leave", nil, nodeHeadersFor(first.JoinResponse)); rec.Code != http.StatusOK {
		t.Fatalf("leave: %d", rec.Code)
	}
	waitLeft(f.s)
	fake.state.set(func(s *fakeStateStore) { s.putStatus = 0 })
	f.clock.Advance(stateFailFast + time.Second)
	again := phone.enrollVia(t, f.s, fake, "fixture-code-0000000002", teamA)
	if code, _ := mapFor(t, f.s, again.JoinResponse); code != http.StatusOK {
		t.Fatalf("enrolled again with the same key: %d", code)
	}
	fake.set("left", 0)
	f.clock.Advance(MultiesCheckInterval)
	f.s.multiesRecheck(context.Background())
	if code, _ := mapFor(t, f.s, again.JoinResponse); code != http.StatusOK {
		t.Fatalf("after the old enrollment's notice was sent: %d", code)
	}
	if !leftFor(fake, oldID) {
		t.Fatal("Multies was not told that the old enrollment left")
	}
	if data, _ := f.stored(t); data.Nodes[again.NodeID] == nil {
		t.Fatal("the device enrolled again was removed")
	}
}

// After a restart before the removal was stored, the device comes back
// from the stored state, and Multies still allows it. It is never used
// again (the app discarded its credential), so its key is not renewed and
// runs out: then it is removed and Multies is told. A device in use is
// renewed as before.
func TestMultiesUnusedDeviceIsNotRenewedAndRunsOut(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	used := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	ghost := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	ghostID := enrollmentIDs(st)[ghost.NodeID]
	soon := time.Now().UTC().Add(30 * 24 * time.Hour)
	setKeyExpiry(st, used.NodeID, soon)
	setKeyExpiry(st, ghost.NodeID, soon)
	st.mu.Lock()
	st.data.Nodes[ghost.NodeID].LastSeen = time.Now().UTC().Add(-MultiesRenewWithin - time.Hour)
	st.mu.Unlock()
	s.multiesRecheck(context.Background())
	if keyExpiry(t, st, used.NodeID).Equal(soon) {
		t.Fatal("a device in use was not renewed")
	}
	if !keyExpiry(t, st, ghost.NodeID).Equal(soon) {
		t.Fatal("a device unused for the renewal window was renewed")
	}
	// Its key runs out: the next round removes it and tells Multies.
	setKeyExpiry(st, ghost.NodeID, time.Now().UTC().Add(-time.Minute))
	s.multiesRecheck(context.Background())
	waitLeft(s)
	if _, err := st.AuthorizeNode(ghost.NodeID, ghost.NodeToken); err != ErrNotFound || !leftFor(fake, ghostID) {
		t.Fatalf("unused device after its key ran out: %v, told %v", err, leftFor(fake, ghostID))
	}
}

// Every device route says the same thing to a device Multies denied:
// "unknown node or token", the words for a removed device.
func TestDeniedDeviceIsToldUnknownNodeOrToken(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	st.DenyMulties([]string{enrollmentIDs(st)[phone.NodeID]})
	if _, err := st.Map(phone.NodeID); err != ErrNotFound {
		t.Fatalf("Map for a denied device: %v", err)
	}
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/map"}, {"GET", "/api/map?wait=1&since=0"}, {"GET", "/api/join/status"}, {"POST", "/api/endpoints"}, {"POST", "/api/leave"}, {"GET", "/api/relay/ws"},
	} {
		rec := serve(s, r.method, r.path, `{"endpoints":[]}`, nodeHeadersFor(phone.JoinResponse))
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"unknown node or token"`) {
			t.Errorf("%s %s for a denied device: %d %s", r.method, r.path, rec.Code, rec.Body)
		}
	}
}

// A refused add code has its own sentence; a refused sign-in keeps its.
func TestRefusedAddCodeHasItsOwnSentence(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	tablet := newFixtureDevice(t)
	nonce, proof := tablet.begin(t, s)
	rec := serve(s, http.MethodPost, "/api/multies/enroll", tablet.addCodeBody(nonce, proof, "fixture-unknown-code-0123"), nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "This code no longer works. Make a new one in Multies.") {
		t.Fatalf("refused add code: %d %s", rec.Code, rec.Body)
	}
	phone := newFixtureDevice(t)
	nonce, proof = phone.begin(t, s)
	rec = serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-unknown-code-0456", teamA.workspaceID), nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), enrollNotApproved) {
		t.Fatalf("refused sign-in: %d %s", rec.Code, rec.Body)
	}
}

// A workspace that does not have Mnet turned on in Multies is named as such,
// for an add code and for a sign-in, instead of a code that "no longer works".
func TestWorkspaceWithoutMnetIsSaidPlainly(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	const off = `{"error":{"code":"mnet_workspace_off","message":"Mnet is not turned on for this workspace."}}`
	fake.setAnswer("redeem", http.StatusForbidden, off)
	fake.setAnswer("exchange", http.StatusForbidden, off)
	tablet := newFixtureDevice(t)
	nonce, proof := tablet.begin(t, s)
	rec := serve(s, http.MethodPost, "/api/multies/enroll", tablet.addCodeBody(nonce, proof, "fixture-code-off-0000001"), nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), enrollWorkspaceOff) {
		t.Fatalf("add code in a workspace without Mnet: %d %s", rec.Code, rec.Body)
	}
	phone := newFixtureDevice(t)
	nonce, proof = phone.begin(t, s)
	rec = serve(s, http.MethodPost, "/api/multies/enroll", phone.handoffBody(nonce, proof, "fixture-code-off-0000002", teamA.workspaceID), nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), enrollWorkspaceOff) {
		t.Fatalf("sign-in in a workspace without Mnet: %d %s", rec.Code, rec.Body)
	}
	if len(enrollmentIDs(st)) != 0 {
		t.Fatalf("a refused join enrolled a device")
	}
}
