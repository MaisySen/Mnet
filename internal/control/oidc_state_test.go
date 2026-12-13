package control

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOIDCStateBoundsExpiryAndProviderScope(t *testing.T) {
	st := scaleStore(t, 1)
	app, _, err := NewServer(st, nil, "http://localhost", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	provider := &OIDCProvider{authURL: "https://issuer.invalid/auth"}
	app.SetOIDC(provider)
	startURL := "http://localhost/oidc/start?node_id=node-000000&token=synthetic-benchmark-token"
	for i := 0; i < maxPendingOIDCStates; i++ {
		app.oidcStates[fmt.Sprint(i)] = oidcState{NodeID: "node-000000", Exp: time.Now().Add(time.Hour), Provider: provider}
	}
	// The callback carries the proof cookie of the browser that confirmed.
	browser := sha256.Sum256([]byte("browser"))
	request := func(method, u string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, u, nil)
		req.AddCookie(&http.Cookie{Name: "mnet_oidc_login", Value: "browser"})
		app.Handler().ServeHTTP(rec, req)
		return rec
	}
	for _, method := range []string{"PUT", "HEAD", "DELETE"} {
		if rec := request(method, startURL); rec.Code != 405 {
			t.Fatalf("start method: %d", rec.Code)
		}
	}
	for _, method := range []string{"POST", "HEAD", "DELETE"} {
		if rec := request(method, "http://localhost/oidc/callback?state=0"); rec.Code != 405 {
			t.Fatalf("callback method: %d", rec.Code)
		}
	}
	// Opening the approval page allocates nothing, even at the bound.
	if rec := request("GET", startURL); rec.Code != 200 || rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Location") != "" {
		t.Fatalf("approval page: %d", rec.Code)
	}
	if len(app.oidcStates) != maxPendingOIDCStates {
		t.Fatal("wrong method or page view consumed or allocated state")
	}
	rec := request("POST", startURL)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || rec.Header().Get("Set-Cookie") != "" || len(app.oidcStates) != maxPendingOIDCStates {
		t.Fatal("state table did not fail closed at bound")
	}
	// Expired entries are reclaimed before capacity is checked.
	app.oidcStates["0"] = oidcState{Exp: time.Now(), Provider: provider}
	rec = request("POST", startURL)
	if rec.Code != 303 || len(app.oidcStates) != maxPendingOIDCStates {
		t.Fatalf("expired slot not reclaimed: %d", rec.Code)
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 1 || cookies[0].Name != "mnet_oidc_login" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Path != "/oidc/" || cookies[0].Value == "" {
		t.Fatal("confirmed start did not bind the browser with an isolated cookie")
	}
	if _, exists := app.oidcStates["0"]; exists {
		t.Fatal("expired state survived")
	}
	// The newly admitted state binds the exact provider instance.
	fresh := 0
	for key, state := range app.oidcStates {
		if len(key) < 8 {
			continue
		}
		fresh++
		if state.Provider != provider || state.BrowserHash != sha256.Sum256([]byte(rec.Result().Cookies()[0].Value)) {
			t.Fatal("state lost provider or browser binding")
		}
	}
	if fresh != 1 {
		t.Fatalf("expected one fresh state: %d", fresh)
	}
	for _, tc := range []struct {
		name  string
		state oidcState
	}{
		{"expired", oidcState{NodeID: "node-000000", Exp: time.Now(), Provider: provider, BrowserHash: browser}},
		{"provider replaced", oidcState{NodeID: "node-000000", Exp: time.Now().Add(time.Hour), Provider: &OIDCProvider{}, BrowserHash: browser}},
		{"legacy unbound", oidcState{NodeID: "node-000000", Exp: time.Now().Add(time.Hour), BrowserHash: browser}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app.oidcStates["rejected"] = tc.state
			// Another browser can neither complete nor burn this login.
			for _, other := range []*http.Cookie{nil, {Name: "mnet_oidc_login", Value: "other-browser"}} {
				rec := httptest.NewRecorder()
				req := httptest.NewRequest("GET", "http://localhost/oidc/callback?state=rejected&code=unused", nil)
				if other != nil {
					req.AddCookie(other)
				}
				app.Handler().ServeHTTP(rec, req)
				if _, exists := app.oidcStates["rejected"]; rec.Code != 400 || !exists {
					t.Fatalf("unbound callback: %d consumed=%v", rec.Code, !exists)
				}
			}
			if rec := request("GET", "http://localhost/oidc/callback?state=rejected&code=unused"); rec.Code != 400 {
				t.Fatalf("callback: %d", rec.Code)
			}
			if _, exists := app.oidcStates["rejected"]; exists {
				t.Fatal("rejected state reusable")
			}
		})
	}
	// Provider error also consumes an otherwise valid state once.
	app.oidcStates["denied"] = oidcState{NodeID: "node-000000", Exp: time.Now().Add(time.Hour), Provider: provider, BrowserHash: browser}
	if rec := request("GET", "http://localhost/oidc/callback?state=denied&error=access_denied"); rec.Code != 403 {
		t.Fatalf("provider denial: %d", rec.Code)
	}
	if rec := request("GET", "http://localhost/oidc/callback?state=denied&error=access_denied"); rec.Code != 400 {
		t.Fatal("state replay accepted")
	}
}
