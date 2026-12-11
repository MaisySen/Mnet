package control

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// The pending-login tables are small and shared by every browser. Starting
// a login costs nothing (the account route needs no credential, the device
// route only a still-unapproved device's own token), so one client must not
// be able to fill a table and lock every other sign-in out for its lifetime.
func TestOneClientCannotExhaustPendingLoginStates(t *testing.T) {
	app, _, _, _ := accountFixture(t)
	accountStart := func(remote string) int {
		req := httptest.NewRequest("POST", "https://control.example/account/api/login", strings.NewReader(`{"network_id":"unknown"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	for i := 0; i < maxPendingOIDCStates; i++ {
		accountStart("203.0.113.5:4000")
	}
	if code := accountStart("198.51.100.9:4000"); code != 200 {
		t.Errorf("another browser's account sign-in refused after one client's flood: %d", code)
	}

	st := scaleStore(t, 1)
	st.data.Nodes["node-000000"].Approved = false
	device, _, err := NewServer(st, nil, "http://localhost", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	device.SetOIDC(&OIDCProvider{authURL: "https://issuer.invalid/auth"})
	deviceStart := func(remote string) int {
		req := httptest.NewRequest("POST", "http://localhost/oidc/start?node_id=node-000000&token=synthetic-benchmark-token", nil)
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		device.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	for i := 0; i < maxPendingOIDCStates; i++ {
		deviceStart("203.0.113.5:4000")
	}
	if code := deviceStart("198.51.100.9:4000"); code != 303 {
		t.Fatalf("another device's sign-in refused after one client's flood: %d", code)
	}
}
