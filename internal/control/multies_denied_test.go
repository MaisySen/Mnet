package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"fintex.au/mnet/internal/multies"
	"fintex.au/mnet/internal/netmap"
)

// peerIDs lists the device IDs in a map's peers.
func peerIDs(t *testing.T, s *Server, j enrolled) map[string]bool {
	t.Helper()
	code, m := mapFor(t, s, j.JoinResponse)
	if code != http.StatusOK {
		t.Fatalf("peer's map: %d", code)
	}
	out := map[string]bool{}
	for _, p := range m.Peers {
		out[p.ID] = true
	}
	return out
}

// Denied means denied at once. Multies says a device is no longer allowed,
// by a revocation notice and by the checks, while no write to Multies
// succeeds: the device still gets 401 on its map, no relay, and is in no
// peer's map. The removal is tried again every round and is stored once
// writes work; only then is the denial forgotten.
func TestRemoteDeniedDeviceLosesAccessEvenWhenItsRemovalIsNotStored(t *testing.T) {
	fake := newFakeMulties(t)
	f := newRemote(t, fake, newStateKeyText(t))
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	victim := newFixtureDevice(t)
	gone := victim.enrollVia(t, f.s, fake, "fixture-code-0000000001", teamA)
	peer := newFixtureDevice(t)
	stays := peer.enrollVia(t, f.s, fake, "fixture-code-0000000002", teamA)
	ids := enrollmentIDs(f.st)
	network := f.st.Network("ws-ws-fixture-a")
	if network == nil {
		t.Fatalf("workspace network missing: %v", networkNames(f.st.data))
	}
	if !peerIDs(t, f.s, stays)[gone.NodeID] {
		t.Fatal("fixture: the devices do not see each other")
	}

	fake.mu.Lock()
	fake.denied[ids[gone.NodeID]] = true
	fake.mu.Unlock()
	fake.state.set(func(s *fakeStateStore) { s.putStatus = http.StatusServiceUnavailable })

	rec := serve(f.s, http.MethodPost, "/api/multies/revoked", map[string]any{"enrollment_ids": []string{ids[gone.NodeID]}}, map[string]string{"Authorization": "Bearer " + fixtureServiceSecret})
	var answer struct {
		Removed int `json:"removed"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &answer) != nil || answer.Removed != 1 {
		t.Fatalf("revoked while writes fail: %d %s", rec.Code, rec.Body)
	}
	denied := func(when string) {
		t.Helper()
		if code, _ := mapFor(t, f.s, gone.JoinResponse); code != http.StatusUnauthorized {
			t.Fatalf("%s: denied device's map: %d", when, code)
		}
		if peerIDs(t, f.s, stays)[gone.NodeID] {
			t.Fatalf("%s: the denied device is still in its peer's map", when)
		}
		if f.st.RelayAdmitted(gone.NodeID, network.ID, victim.pubKey) || f.st.RelayAllowed(stays.NodeID, victim.pubKey) || f.st.RelayAllowed(gone.NodeID, peer.pubKey) {
			t.Fatalf("%s: the relay still admits the denied device", when)
		}
		for _, path := range []string{"/api/join/status?node_id=" + gone.NodeID + "&token=" + gone.NodeToken} {
			if rec := serve(f.s, http.MethodGet, path, nil, nil); rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s: %s %d", when, path, rec.Code)
			}
		}
	}
	denied("after the notice")

	puts := fake.state.putCount()
	for round := 0; round < 3; round++ {
		f.clock.Advance(MultiesCheckInterval)
		f.s.multiesRecheck(context.Background())
		denied("after a check round")
	}
	if fake.state.putCount() == puts {
		t.Fatal("the failed removal was not tried again in the check rounds")
	}

	// Writes work again: the next round stores the removal and the denial
	// is forgotten with the device.
	fake.state.set(func(s *fakeStateStore) { s.putStatus = 0 })
	f.clock.Advance(MultiesCheckInterval)
	f.s.multiesRecheck(context.Background())
	if data, _ := f.stored(t); data.Nodes[gone.NodeID] != nil {
		t.Fatal("the removal was not stored once writes worked")
	}
	f.st.mu.Lock()
	left := len(f.st.denied)
	f.st.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d denials kept after the removal was stored", left)
	}
	if code, _ := mapFor(t, f.s, stays.JoinResponse); code != http.StatusOK {
		t.Fatalf("the allowed device: %d", code)
	}
}

// A device Multies denies in the check that runs at start, while writes to
// Multies fail, never receives a map: not while writes fail, not after
// they recover and before the next round, and not after it.
func TestRemoteDeviceDeniedAtStartNeverGetsAMapWhileItsRemovalWaits(t *testing.T) {
	fake := newFakeMulties(t)
	key := newStateKeyText(t)
	a := newRemote(t, fake, key)
	if !a.boot(t) {
		t.Fatal("not ready")
	}
	later := newFixtureDevice(t).enrollVia(t, a.s, fake, "fixture-code-0000000002", teamA)
	other := newFixtureDevice(t).enrollVia(t, a.s, fake, "fixture-code-0000000003", teamA)
	ids := enrollmentIDs(a.st)
	fake.mu.Lock()
	fake.denied[ids[later.NodeID]] = true
	fake.mu.Unlock()

	fake.state.set(func(s *fakeStateStore) { s.putStatus = http.StatusServiceUnavailable })
	c := newRemote(t, fake, key)
	if !c.boot(t) {
		t.Fatal("a failed removal kept the server from starting")
	}
	check := func(when string) {
		t.Helper()
		if code, _ := mapFor(t, c.s, later.JoinResponse); code == http.StatusOK || code == http.StatusForbidden || code == http.StatusNotFound {
			t.Fatalf("%s: the device denied at start: %d", when, code)
		}
	}
	check("while writes fail")
	fake.state.set(func(s *fakeStateStore) { s.putStatus = 0 })
	c.clock.Advance(stateFailFast + time.Second)
	check("after writes recover")
	if code, _ := mapFor(t, c.s, later.JoinResponse); code != http.StatusUnauthorized {
		t.Fatalf("once serving, the denied device: %d", code)
	}
	if code, _ := mapFor(t, c.s, other.JoinResponse); code != http.StatusOK {
		t.Fatalf("the allowed device: %d", code)
	}
	c.clock.Advance(MultiesCheckInterval)
	c.s.multiesRecheck(context.Background())
	check("after the next round")
	if data, _ := c.stored(t); data.Nodes[later.NodeID] != nil {
		t.Fatal("the removal was not stored")
	}
}

// A denial is forgotten when a later check allows that enrollment again,
// for example after a revocation notice for an enrollment Multies still
// allows.
func TestMultiesDenialEndsWhenACheckAllowsTheEnrollment(t *testing.T) {
	fake := newFakeMulties(t)
	f := newRemote(t, fake, newStateKeyText(t))
	if !f.boot(t) {
		t.Fatal("not ready")
	}
	phone := newFixtureDevice(t).enrollVia(t, f.s, fake, "fixture-code-0000000001", teamA)
	ids := enrollmentIDs(f.st)
	fake.state.set(func(s *fakeStateStore) { s.putStatus = http.StatusServiceUnavailable })
	rec := serve(f.s, http.MethodPost, "/api/multies/revoked", map[string]any{"enrollment_ids": []string{ids[phone.NodeID]}}, map[string]string{"Authorization": "Bearer " + fixtureServiceSecret})
	if rec.Code != http.StatusOK {
		t.Fatalf("revoked: %d", rec.Code)
	}
	if code, _ := mapFor(t, f.s, phone.JoinResponse); code != http.StatusUnauthorized {
		t.Fatalf("revoked device: %d", code)
	}
	f.clock.Advance(MultiesCheckInterval)
	f.s.multiesRecheck(context.Background())
	if code, _ := mapFor(t, f.s, phone.JoinResponse); code != http.StatusOK {
		t.Fatalf("device a later check allowed: %d", code)
	}
}

// A check round confirms exactly the restored devices it checked and that
// Multies allowed: a batch that disagrees confirms none of its devices,
// the other batches confirm theirs, and a device the round did not ask
// about stays waiting.
func TestMultiesConfirmationCoversOnlyCheckedDevices(t *testing.T) {
	fake := newFakeMulties(t)
	key := newStateKeyText(t)
	a := newRemote(t, fake, key)
	if !a.boot(t) {
		t.Fatal("not ready")
	}
	const devices = multies.MaxCheckBatch + 1
	tokens := map[string]netmap.JoinResponse{}
	for i := 0; i < devices; i++ {
		enr := multies.Enrollment{EnrollmentID: fmt.Sprintf("enr_%05d", i), UserID: teamA.userID, UserName: teamA.userName, WorkspaceID: teamA.workspaceID, WorkspaceName: teamA.workspaceName, Role: "member"}
		done, err := a.st.EnrollMulties(MultiesEnrollment{WorkspaceID: enr.WorkspaceID, WorkspaceName: enr.WorkspaceName, EnrollmentID: enr.EnrollmentID, OwnerID: enr.UserID, OwnerName: enr.UserName, DeviceName: "Fixture", Platform: "android", Name: fmt.Sprintf("d%d", i), PubKey: fixturePubKey(i + 1)})
		if err != nil {
			t.Fatal(err)
		}
		fake.mu.Lock()
		fake.enrollments[enr.EnrollmentID] = enr
		fake.mu.Unlock()
		tokens[done.Node.ID] = done.Response
	}
	targets := a.st.MultiesTargets()
	first, last := targets[0], targets[devices-1]
	fake.mu.Lock()
	fake.ownerSwap[last.EnrollmentID] = "user_fixture_9" // the second batch disagrees
	fake.mu.Unlock()

	b := newRemote(t, fake, key)
	if !b.boot(t) {
		t.Fatal("not ready")
	}
	if code, _ := mapFor(t, b.s, tokens[first.NodeID]); code != http.StatusOK {
		t.Fatalf("device in the batch Multies answered: %d", code)
	}
	if code, _ := mapFor(t, b.s, tokens[last.NodeID]); code != http.StatusServiceUnavailable {
		t.Fatalf("device in the batch that disagreed: %d", code)
	}

	// Store level: only the targets named are confirmed.
	b.st.mu.Lock()
	b.st.unconfirmed[first.NodeID] = true
	b.st.unconfirmed[last.NodeID] = true
	b.st.mu.Unlock()
	b.st.ConfirmMulties([]MultiesTarget{first, {NodeID: last.NodeID, EnrollmentID: "enr_previous"}})
	if b.st.MultiesUnconfirmed(first.NodeID) || !b.st.MultiesUnconfirmed(last.NodeID) {
		t.Fatal("confirmed a device the round did not allow under its current enrollment")
	}
}
