package control

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// Three devices of one person, each within its own limit, do not use up what
// a fourth one needs. (Security review, December 2026.)
func TestThreeDevicesLeaveRoomForAFourth(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	fake.setView(fixtureView)
	var devices []enrolled
	for i := 1; i <= 4; i++ {
		devices = append(devices, newFixtureDevice(t).enrollVia(t, s, fake, fmt.Sprintf("fixture-code-000000000%d", i), teamA))
	}
	for _, d := range devices[:3] {
		for i := 0; i < 2*sharingBurst; i++ {
			serve(s, http.MethodGet, "/api/sharing", nil, nodeHeadersFor(d.JoinResponse))
		}
	}
	if rec := serve(s, http.MethodGet, "/api/sharing", nil, nodeHeadersFor(devices[3].JoinResponse)); rec.Code != 200 {
		t.Fatalf("the first call of a fourth device: %d %s", rec.Code, rec.Body)
	}
}

// However many workspaces ask without pause, one that asks now and then is
// served, and all together stay within the whole.
func TestBusyWorkspacesCannotStarveAQuietOne(t *testing.T) {
	b := newFairBudget()
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	served, quiet, minutes := 0, 0, 10
	for step := 0; step < minutes*60*10; step++ { // ten times a second
		for w := 0; w < 6; w++ {
			for p := 0; p < 5; p++ {
				if b.allow(fmt.Sprintf("ws_%d", w), fmt.Sprintf("usr_%d", p), now) {
					served++
				}
			}
		}
		if step%150 == 149 { // every 15 seconds
			quiet++
			if !b.allow("ws_quiet", "usr_q", now) {
				t.Fatalf("the quiet workspace is turned away after %s", time.Duration(step)*100*time.Millisecond)
			}
		}
		now = now.Add(100 * time.Millisecond)
	}
	if limit := deviceCallBurst + minutes*deviceCallsPerMinute + 1; served+quiet > limit {
		t.Fatalf("%d calls in %d minutes, more than %d", served+quiet, minutes, limit)
	}
	if served < minutes*deviceCallsPerMinute*8/10 {
		t.Fatalf("only %d calls served: the budget lies idle", served)
	}
}

// One person cannot use up their own workspace either.
func TestOnePersonLeavesRoomInTheWorkspace(t *testing.T) {
	b := newFairBudget()
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	for i := 0; i < 1000; i++ {
		b.allow("ws_1", "usr_busy", now)
	}
	if !b.allow("ws_1", "usr_other", now) {
		t.Fatal("a colleague is turned away")
	}
}

// refusedOf plays minutes of calls: others ask through busy every 10 ms, and
// one workspace asks every so often. It returns how many of its calls were
// turned away, and fails when more were served than Multies is to get.
func refusedOf(t *testing.T, minutes int, every time.Duration, busy func(step int, ask func(workspace, owner string))) (refused, tried int) {
	t.Helper()
	b := newFairBudget()
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	served := 0
	ask := func(workspace, owner string) {
		if b.allow(workspace, owner, now) {
			served++
		}
	}
	gap := int(every / (10 * time.Millisecond))
	for step := 0; step < minutes*60*100; step++ {
		busy(step, ask)
		if step%gap == gap/2 {
			tried++
			before := served
			if ask("ws_team", "usr_bidur"); served == before {
				refused++
			}
		}
		now = now.Add(10 * time.Millisecond)
	}
	if limit := deviceCallBurst + minutes*deviceCallsPerMinute + 1; served > limit {
		t.Fatalf("%d calls in %d minutes, more than %d", served, minutes, limit)
	}
	return refused, tried
}

// Every workspace gets its equal part of the whole, whatever the others do.
// (Security review, December 2026, round three.)
func TestEveryWorkspaceGetsItsPart(t *testing.T) {
	for _, c := range []struct {
		name  string
		every time.Duration
		busy  func(step int, ask func(workspace, owner string))
	}{
		{"two that never pause, against 12 a minute", 5 * time.Second, func(step int, ask func(string, string)) {
			for i := 0; i < 4; i++ {
				ask(fmt.Sprintf("ws_%d", i/2), fmt.Sprintf("usr_%d", i%2))
			}
		}},
		{"sixty with 6 a minute, against 4", 15 * time.Second, func(step int, ask func(string, string)) {
			for w := 0; w < 60; w++ {
				if (step+w*17)%1000 == 0 {
					ask(fmt.Sprintf("ws_%d", w), "usr")
				}
			}
		}},
		{"sixty that never pause, against 3 a minute", 20 * time.Second, func(step int, ask func(string, string)) {
			for w := 0; w < 60; w++ {
				ask(fmt.Sprintf("ws_%d", w), "usr")
			}
		}},
		{"a hundred that never pause, against 2 a minute", 30 * time.Second, func(step int, ask func(string, string)) {
			for w := 0; w < 100; w++ {
				ask(fmt.Sprintf("ws_%d", w), "usr")
			}
		}},
		{"two that never pause and sixty quiet ones, against 3 a minute", 20 * time.Second, func(step int, ask func(string, string)) {
			ask("ws_a", "usr")
			ask("ws_b", "usr")
			for w := 0; w < 60; w++ {
				if (step+w*17)%1500 == 0 {
					ask(fmt.Sprintf("ws_%d", w), "usr")
				}
			}
		}},
	} {
		refused, tried := refusedOf(t, 10, c.every, c.busy)
		t.Logf("%s: %d of %d refused", c.name, refused, tried)
		if refused > tried/10 {
			t.Errorf("%s: %d of %d calls are turned away", c.name, refused, tried)
		}
	}
}

// An app that asks again and again costs Multies one call, and no answer
// outlives a change or a notice.
func TestAnswersAreKeptOnlyUntilSomethingChanges(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, clock := multiesServer(t, fake)
	fake.setView(fixtureView)
	phone := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	second := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
	s.sharingLim = newIPLimiters(100000, 100000)
	get := func(step string, j enrolled, asks int) {
		t.Helper()
		before := fake.count("device")
		rec := serve(s, http.MethodGet, "/api/sharing", nil, nodeHeadersFor(j.JoinResponse))
		if n := fake.count("device") - before; rec.Code != 200 || n != asks {
			t.Fatalf("%s: %d, Multies asked %d times, want %d", step, rec.Code, n, asks)
		}
	}
	get("first", phone, 1)
	get("again", phone, 0)
	get("another device has its own", second, 1)
	if rec := serve(s, http.MethodGet, "/api/sharing", nil, map[string]string{"X-Node-ID": phone.NodeID, "X-Node-Token": second.NodeToken}); rec.Code != 401 {
		t.Fatalf("a kept answer without the credential: %d", rec.Code)
	}
	if rec := serve(s, http.MethodPost, "/api/sharing", `{"op":"grant","kind":"mine","level":"view"}`, nodeHeadersFor(phone.JoinResponse)); rec.Code != 200 {
		t.Fatalf("grant: %d %s", rec.Code, rec.Body)
	}
	get("after its own change", phone, 1)
	get("after a colleague's change", second, 1)
	// A change whose answer was lost may have been made.
	fake.set("device", 500)
	serve(s, http.MethodPost, "/api/sharing", `{"op":"grant","kind":"mine","level":"none"}`, nodeHeadersFor(phone.JoinResponse))
	fake.set("device", 0)
	get("after a change that seemed to fail", phone, 1)
	get("kept", phone, 0)
	if rec := serve(s, http.MethodPost, "/api/multies/sharing", notice("enr_0001", sharingJSON(9, "Bidur's phone", ownGrant)), serviceHeaders); rec.Code != 200 {
		t.Fatalf("notice: %d %s", rec.Code, rec.Body)
	}
	get("after a notice", phone, 1)
	clock.Advance(viewTTL)
	get("after a moment", phone, 1)
}

// An answer that was on its way while something changed is not kept.
func TestAnAnswerFromBeforeAChangeIsNotKept(t *testing.T) {
	var c viewCache
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	view := &netmap.DeviceView{}
	begun := c.begin()
	c.forget("enr_1")
	c.put("enr_1", "ws", view, begun, now)
	if c.get("enr_1", now) != nil {
		t.Fatal("kept")
	}
	for i := 0; i < 1000; i++ {
		c.put(fmt.Sprintf("enr_%d", i), "ws", view, c.begin(), now.Add(time.Duration(i)*time.Second))
	}
	if len(c.held) > 10 {
		t.Fatalf("%d answers held", len(c.held))
	}
}
