package control

import (
	"fmt"
	"net/http"
	"testing"
	"time"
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
