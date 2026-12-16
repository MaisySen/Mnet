package control

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A phone waits for its next map in a long poll. When it is removed while
// it waits (in Multies, by its owner, by a check), the poll's answer is the
// one the contract gives a removed device: 401 "unknown node or token". The
// app then shows "This phone was removed" at once; any other answer makes it
// wait and ask again first. Found by running Multies, control and the app
// together: every removal reached the app about two seconds late.
func TestARemovedDeviceWaitingForItsMapIsToldItIsUnknown(t *testing.T) {
	for _, how := range []string{"revoked by Multies", "deleted on the dashboard"} {
		t.Run(how, func(t *testing.T) {
			fake := newFakeMulties(t)
			s, st, _ := multiesServer(t, fake)
			phone, tablet := newFixtureDevice(t), newFixtureDevice(t)
			a := phone.enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
			b := tablet.enrollVia(t, s, fake, "fixture-code-0000000002", teamA)
			_, current := mapFor(t, s, b.JoinResponse)
			var revoked string
			for _, n := range st.Snapshot().Nodes {
				if n.ID == b.NodeID {
					revoked = n.EnrollmentID
				}
			}
			answered := make(chan [2]string, 1)
			go func() {
				rec := serve(s, http.MethodGet, fmt.Sprintf("/api/map?since=%d&wait=1", current.Version), nil, nodeHeadersFor(b.JoinResponse))
				answered <- [2]string{fmt.Sprint(rec.Code), strings.TrimSpace(rec.Body.String())}
			}()
			time.Sleep(50 * time.Millisecond)
			if how == "revoked by Multies" {
				rec := serve(s, http.MethodPost, "/api/multies/revoked", map[string][]string{"enrollment_ids": {revoked}}, map[string]string{"Authorization": "Bearer " + fixtureServiceSecret})
				if rec.Code != http.StatusOK {
					t.Fatalf("revoked: %d %s", rec.Code, rec.Body)
				}
			} else if err := st.DeleteNode(b.NodeID); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-answered:
				if got[0] != "401" {
					t.Fatalf("the removed device's waiting poll answered %s %s; want 401", got[0], got[1])
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the removed device's poll was not answered")
			}
			// The other device keeps its map.
			if code, m := mapFor(t, s, a.JoinResponse); code != http.StatusOK || len(m.Peers) != 0 {
				t.Fatalf("peer after the removal: %d", code)
			}
		})
	}
}
