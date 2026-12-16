package mobile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// Android refuses an app the interface list, so the phone app gives the node
// its addresses, one per line, before it starts. The first endpoint report
// already offers them, so a computer on the same Wi-Fi can reach the phone
// directly; the phone's own mesh address is never one of them.
func TestTheAddressesGivenBeforeStartAreInTheFirstEndpointReport(t *testing.T) {
	var mu sync.Mutex
	var reports [][]string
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
			select {
			case <-r.Context().Done():
			case <-stop:
			}
		case "/api/endpoints":
			var up netmap.EndpointsUpdate
			json.NewDecoder(r.Body).Decode(&up)
			mu.Lock()
			reports = append(reports, up.Endpoints)
			mu.Unlock()
			w.Write([]byte(`{"ok":true}`))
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
	n.SetLocalAddresses("192.0.2.44\n100.64.0.2\n127.0.0.1\nfe80::1\n")
	if err := n.StartFlow(newFakeFlow(), control.URL, "home", "phone", ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		mu.Lock()
		got := len(reports)
		mu.Unlock()
		if got > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no endpoint report")
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	first := strings.Join(reports[0], " ")
	mu.Unlock()
	if !strings.Contains(first, "192.0.2.44:") {
		t.Fatalf("the first report %q does not offer the phone's address", first)
	}
	for _, never := range []string{"100.64.0.2:", "127.0.0.1:", "fe80"} {
		if strings.Contains(first, never) {
			t.Fatalf("the first report %q offers %s", first, never)
		}
	}
}
