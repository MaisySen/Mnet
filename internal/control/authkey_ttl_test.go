package control

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// ttl_hours 0 is the documented "never expires". A negative lifetime, or one
// too large for time.Duration, must not silently mint a permanent key.
func TestAuthKeyLifetimeCannotSilentlyBecomePermanent(t *testing.T) {
	st, err := Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := st.CreateNetwork("home")
	if err != nil {
		t.Fatal(err)
	}
	app, _, err := NewServer(st, nil, "https://control.invalid", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	app.sessions["valid"] = time.Now().Add(time.Hour)
	create := func(ttl int64) (*httptest.ResponseRecorder, netmap.AuthKey) {
		req := httptest.NewRequest("POST", "/admin/api/authkeys", strings.NewReader(fmt.Sprintf(`{"network_id":%q,"ttl_hours":%d}`, network.ID, ttl)))
		req.AddCookie(&http.Cookie{Name: "mnet_admin", Value: "valid"})
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		var key netmap.AuthKey
		json.Unmarshal(rec.Body.Bytes(), &key)
		return rec, key
	}
	for _, ttl := range []int64{-1, -24, 2562048, 1 << 40} {
		if rec, key := create(ttl); rec.Code != 400 || key.Key != "" {
			t.Errorf("ttl_hours %d: %d, expires %v", ttl, rec.Code, key.ExpiresAt)
		}
	}
	if len(st.Snapshot().AuthKeys) != 0 {
		t.Fatalf("refused lifetime still stored %d keys", len(st.Snapshot().AuthKeys))
	}
	if rec, key := create(0); rec.Code != 200 || key.ExpiresAt != nil {
		t.Fatalf("explicit no-expiry key: %d %v", rec.Code, key.ExpiresAt)
	}
	if rec, key := create(24); rec.Code != 200 || key.ExpiresAt == nil || time.Until(*key.ExpiresAt) > 24*time.Hour || time.Until(*key.ExpiresAt) < 23*time.Hour {
		t.Fatalf("bounded key: %d %v", rec.Code, key.ExpiresAt)
	}
}
