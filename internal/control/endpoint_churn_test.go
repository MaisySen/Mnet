package control

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

func postEndpoints(s *Server, node *netmap.JoinResponse, endpoints ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/endpoints", strings.NewReader(`{"endpoints":["`+strings.Join(endpoints, `","`)+`"]}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Node-ID", node.NodeID)
	r.Header.Set("X-Node-Token", node.NodeToken)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

// Every endpoint change rewrites and syncs the whole state file under the
// store lock and wakes every peer of the device. Any approved device could
// therefore stall the control plane by posting a different endpoint list
// as fast as it can. (A device waiting for approval may not report
// endpoints at all; see endpoint_rules_test.go.)
func TestEndpointChangesFromOneDeviceAreRateLimited(t *testing.T) {
	s, st := pendingServer(t, PendingPolicy{})
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s.endpointLim.now = func() time.Time { return clock }
	noisy, err := st.Join(netmap.JoinRequest{Network: "home", Name: "noisy", PubKey: pendingKey(1)})
	if err != nil || noisy.Approved {
		t.Fatalf("pending join: %+v %v", noisy, err)
	}
	if err := st.ApproveNode(noisy.NodeID); err != nil {
		t.Fatal(err)
	}
	quiet, err := st.Join(netmap.JoinRequest{Network: "home", Name: "quiet", PubKey: pendingKey(2)})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApproveNode(quiet.NodeID); err != nil {
		t.Fatal(err)
	}

	// Count state-file replacements: every save renames a new file into place.
	// The file's identity is read from an open handle. On Windows, os.Stat
	// reads it only when os.SameFile first asks, which may be after the
	// next save has replaced the file.
	saves, last := 0, os.FileInfo(nil)
	saved := func() {
		t.Helper()
		file, err := os.Open(st.Path())
		if err != nil {
			t.Fatal(err)
		}
		info, err := file.Stat()
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		if last != nil && !os.SameFile(last, info) {
			saves++
		}
		last = info
	}
	saved()
	accepted, limited := 0, 0
	for i := 0; i < 200; i++ {
		w := postEndpoints(s, noisy, fmt.Sprintf("192.0.2.1:%d", 40000+i))
		switch w.Code {
		case http.StatusOK:
			accepted++
		case http.StatusTooManyRequests:
			limited++
			if w.Header().Get("Retry-After") == "" {
				t.Fatal("a refused endpoint change does not say when to retry")
			}
		default:
			t.Fatalf("endpoint report %d: %d %s", i, w.Code, w.Body)
		}
		saved()
	}
	if accepted < 2 {
		t.Fatalf("only %d of 200 endpoint changes were accepted; a roaming device needs a burst", accepted)
	}
	if accepted != saves {
		t.Fatalf("%d changes were accepted but the state was saved %d times", accepted, saves)
	}
	if saves > 20 || limited == 0 {
		t.Fatalf("one device made the control plane rewrite its state %d times in one instant (%d changes accepted, %d refused)", saves, accepted, limited)
	}

	// A refused change leaves the stored endpoints alone, and reporting the
	// stored endpoints again is not a change: the 45 second report of a
	// device that is over its budget keeps succeeding.
	node, err := st.AuthorizeNode(noisy.NodeID, noisy.NodeToken)
	if err != nil {
		t.Fatal(err)
	}
	stored := node.Endpoints
	if len(stored) != 1 {
		t.Fatalf("stored endpoints after the burst: %v", stored)
	}
	before := saves
	for i := 0; i < 50; i++ {
		if w := postEndpoints(s, noisy, stored[0]); w.Code != http.StatusOK {
			t.Fatalf("unchanged report %d from a limited device: %d %s", i, w.Code, w.Body)
		}
		saved()
	}
	if saves != before {
		t.Fatalf("unchanged reports rewrote the state %d times", saves-before)
	}

	// One device's churn does not use up another device's budget.
	if w := postEndpoints(s, quiet, "192.0.2.2:41000"); w.Code != http.StatusOK {
		t.Fatalf("another device's first endpoint report: %d %s", w.Code, w.Body)
	}

	// The budget refills: a device that roams again later is accepted.
	clock = clock.Add(2 * time.Minute)
	if w := postEndpoints(s, noisy, "192.0.2.1:45000"); w.Code != http.StatusOK {
		t.Fatalf("endpoint change two minutes after the burst: %d %s", w.Code, w.Body)
	}
}
