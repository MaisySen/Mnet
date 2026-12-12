package mobile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// The phone's network callback reaches the running node: the long poll that
// was waiting on the old network is dropped and asked again after a
// burst of callbacks. A node that is not running ignores the call.
func TestNetworkChangedRecoversARunningNodeAndIgnoresAStoppedOne(t *testing.T) {
	var polls, dropped atomic.Int32
	stop := make(chan struct{})
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/join":
			json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "node", NodeToken: "fixture", Approved: true})
		case "/api/map":
			if r.URL.Query().Get("since") == "0" {
				json.NewEncoder(w).Encode(netmap.Map{Version: 1, Network: netmap.Network{Name: "home"}, Self: netmap.Node{Approved: true, Name: "phone", IPv4: "100.64.0.2"}})
				return
			}
			polls.Add(1)
			select {
			case <-r.Context().Done():
				dropped.Add(1)
			case <-stop:
			}
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer func() {
		close(stop)
		control.CloseClientConnections()
		control.Close()
	}()
	n, err := NewNode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	n.NetworkChanged() // never started: nothing to do, nothing to break

	if err := n.StartFlow(newFakeFlow(), control.URL, "home", "phone", ""); err != nil {
		t.Fatal(err)
	}
	within := func(label string, limit time.Duration, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(limit)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("%s: not within %v (%d polls, %d dropped)", label, limit, polls.Load(), dropped.Load())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	within("the first long poll", 5*time.Second, func() bool { return polls.Load() == 1 })

	// The platform reports one move several times, from several threads.
	var callers sync.WaitGroup
	for i := 0; i < 4; i++ {
		callers.Add(1)
		go func() {
			defer callers.Done()
			for j := 0; j < 10; j++ {
				n.NetworkChanged()
			}
		}()
	}
	callers.Wait()
	within("the dropped poll and its replacement", 10*time.Second, func() bool { return dropped.Load() >= 1 && polls.Load() >= 2 })
	time.Sleep(300 * time.Millisecond)
	// The machine running this test may change its own addresses too, so
	// the count is bounded here; the daemon's tests pin it to exactly one.
	if polls.Load() > 3 {
		t.Fatalf("one burst of callbacks caused %d polls", polls.Load())
	}

	n.Stop()
	stopped := polls.Load()
	n.NetworkChanged() // stopped
	time.Sleep(100 * time.Millisecond)
	if polls.Load() != stopped {
		t.Fatalf("a stopped node polled again (%d polls, then %d)", stopped, polls.Load())
	}
}
