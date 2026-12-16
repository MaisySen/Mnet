package control

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"testing"
	"time"
)

// countSaves returns a function that reports whether the state file changed
// since the previous call. Every save in these tests changes the content;
// file identity is not used because Windows can reuse it across a rename.
func countSaves(t *testing.T, st *Store) func() int {
	t.Helper()
	last, err := os.ReadFile(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	return func() int {
		t.Helper()
		now, err := os.ReadFile(st.Path())
		if err != nil {
			t.Fatal(err)
		}
		changed := 0
		if !bytes.Equal(last, now) {
			changed = 1
		}
		last = now
		return changed
	}
}

func keyExpiry(t *testing.T, st *Store, nodeID string) time.Time {
	t.Helper()
	st.mu.Lock()
	defer st.mu.Unlock()
	n := st.data.Nodes[nodeID]
	if n == nil || n.KeyExpiry == nil {
		t.Fatalf("device %s has no key expiry", nodeID)
	}
	return *n.KeyExpiry
}

func setKeyExpiry(st *Store, nodeID string, at time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.data.Nodes[nodeID].KeyExpiry = &at
}

// A device that joined through Multies is not made to join again every six
// months. A successful check renews the key of every device it allowed, but
// only once less than half of the lifetime is left, so a check every minute
// does not rewrite the state every minute.
func TestMultiesCheckRenewsTheKeysOfAllowedDevices(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	aged := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	moved := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	denied := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000003", teamA)
	fresh := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000004", teamA)
	ids := enrollmentIDs(st)
	soon := time.Now().UTC().Add(30 * 24 * time.Hour)
	for _, id := range []string{aged.NodeID, moved.NodeID, denied.NodeID} {
		setKeyExpiry(st, id, soon)
	}
	freshExpiry := keyExpiry(t, st, fresh.NodeID)
	fake.mu.Lock()
	fake.denied[ids[denied.NodeID]] = true
	fake.ownerSwap[ids[moved.NodeID]] = "user_fixture_9"
	fake.mu.Unlock()
	saves := countSaves(t, st)

	// A batch with an answer that disagrees with the enrollment counts as
	// unanswered: nothing in it is renewed. The explicit denial still removes.
	s.multiesRecheck(context.Background())
	if got := saves(); got != 1 {
		t.Fatalf("first round saved %d times, want the removal only", got)
	}
	if code, _ := mapFor(t, s, denied.JoinResponse); code != http.StatusUnauthorized {
		t.Fatalf("denied device: %d", code)
	}
	for _, id := range []string{aged.NodeID, moved.NodeID} {
		if !keyExpiry(t, st, id).Equal(soon) {
			t.Fatalf("a device was renewed by a batch that counts as unanswered")
		}
	}

	fake.mu.Lock()
	delete(fake.ownerSwap, ids[moved.NodeID])
	fake.mu.Unlock()
	s.multiesRecheck(context.Background())
	if got := saves(); got != 1 {
		t.Fatalf("renewing round saved %d times, want one save for every renewal", got)
	}
	floor := time.Now().UTC().Add(DefaultKeyExpiry - time.Minute)
	for _, id := range []string{aged.NodeID, moved.NodeID} {
		if got := keyExpiry(t, st, id); got.Before(floor) {
			t.Fatalf("allowed device with 30 days left not renewed: expiry %v", got)
		}
	}
	if got := keyExpiry(t, st, fresh.NodeID); !got.Equal(freshExpiry) {
		t.Fatalf("a device with more than half its key lifetime left was renewed: %v -> %v", freshExpiry, got)
	}

	// Every key now has more than half its lifetime left: a round writes nothing.
	s.multiesRecheck(context.Background())
	if got := saves(); got != 0 {
		t.Fatalf("a check with nothing to renew saved the state")
	}

	// Multies unreachable renews nothing.
	setKeyExpiry(st, aged.NodeID, soon)
	fake.set("check", http.StatusServiceUnavailable)
	s.multiesRecheck(context.Background())
	fake.set("check", 0)
	if !keyExpiry(t, st, aged.NodeID).Equal(soon) || saves() != 0 {
		t.Fatal("a failed check renewed a key")
	}
}

// An operator's Expire key is not undone by a check that was already under
// way: an expired key is never renewed, and the device is removed at once.
func TestMultiesRenewalNeverRevivesAnExpiredKey(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	targets := st.MultiesTargets()
	if err := st.ExpireNode(phone.NodeID); err != nil {
		t.Fatal(err)
	}
	// The renewal a round started before the expiry would ask for.
	if renewed, err := st.RenewMultiesExpiry(targets); err != nil || renewed != 0 {
		t.Fatalf("expired key renewed: %d %v", renewed, err)
	}
	if !keyExpiry(t, st, phone.NodeID).Before(time.Now()) {
		t.Fatal("the expired key is current again")
	}
	// A device enrolled again since the round began has a new enrollment;
	// the round's answer is about the old one and renews nothing.
	other := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	setKeyExpiry(st, other.NodeID, time.Now().UTC().Add(time.Hour))
	stale := st.MultiesTargets()
	for i := range stale {
		stale[i].EnrollmentID = "enr_previous"
	}
	if renewed, err := st.RenewMultiesExpiry(stale); err != nil || renewed != 0 {
		t.Fatalf("renewed by an answer about an earlier enrollment: %d %v", renewed, err)
	}
	// The operator's route still removes the expired device at once.
	rec := adminCall(s, adminSession(t, s), "/admin/api/nodes/expire", `{"node_id":"`+other.NodeID+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expire: %d %s", rec.Code, rec.Body)
	}
	if code, _ := mapFor(t, s, other.JoinResponse); code != http.StatusUnauthorized {
		t.Fatalf("expired Multies device still has a map: %d", code)
	}
	waitLeft(s)
}
