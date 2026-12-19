package controlclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// Only a caller that acts on Map.Punch says it can punch. A plain map
// request, as the app's enrollment and the first map of a start make it,
// must not take a punch it would drop.
func TestOnlyPunchingMapRequestsSayTheyCanPunch(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.Query().Get(netmap.PunchParam))
		mu.Unlock()
		w.Write([]byte(`{"version":1}`))
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL, NodeID: "node", Token: "token"}
	ctx := context.Background()
	for _, call := range []func() (*netmap.Map, error){
		func() (*netmap.Map, error) { return c.WaitMap(ctx, 0) },
		func() (*netmap.Map, error) { return c.Map(ctx) },
		func() (*netmap.Map, error) { return c.WaitMapPunching(ctx, 0) },
		func() (*netmap.Map, error) { return c.MapPunching(ctx) },
	} {
		if _, err := call(); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"", "", "1", "1"}; len(queries) != 4 || queries[0] != want[0] || queries[1] != want[1] || queries[2] != want[2] || queries[3] != want[3] {
		t.Fatalf("punch parameter per request: %q, want %q", queries, want)
	}
}
