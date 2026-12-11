package control

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The dashboard explains a rejected network name in its own words. Keep that
// sentence present and true to the rule the store actually applies.
func TestDashboardNetworkNameGuidanceMatchesStoreRule(t *testing.T) {
	const guidance = "Use 1 to 32 letters, digits or hyphens with no spaces, starting and ending with a letter or digit."
	if !strings.Contains(dashboardHTML, guidance) {
		t.Fatalf("dashboard no longer carries the network name guidance %q", guidance)
	}
	if !strings.Contains(dashboardHTML, "error.message==='"+ErrBadName.Error()+"'") {
		t.Fatalf("dashboard guidance is not tied to the store's %q rejection", ErrBadName)
	}
	for _, name := range []string{"a", "Home-2", strings.Repeat("a", 32)} {
		if _, err := cleanName(name); err != nil {
			t.Errorf("guidance allows %q but the store rejects it: %v", name, err)
		}
	}
	for _, name := range []string{"", "my home", "-home", "home-", "home_net", strings.Repeat("a", 33)} {
		if _, err := cleanName(name); err != ErrBadName {
			t.Errorf("guidance excludes %q but the store answered %v", name, err)
		}
	}
}

// The device sign-in callback is only ever opened in a browser, usually on the
// phone being enrolled. A failure there must be a readable page with a next
// step, not a raw JSON object, while keeping its status and reason.
func TestDeviceSignInFailureIsAReadablePage(t *testing.T) {
	app, _, err := NewServer(scaleStore(t, 1), nil, "http://localhost", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	provider := &OIDCProvider{authURL: "https://issuer.invalid/auth"}
	app.SetOIDC(provider)
	app.oidcStates["denied"] = oidcState{NodeID: "node-000000", Exp: time.Now().Add(time.Hour), Provider: provider}
	for _, tc := range []struct {
		name, query, reason string
		status              int
	}{
		{"unknown state", "state=never-issued&code=unused", "login state unknown or expired; try connecting again", 400},
		{"provider refusal", "state=denied&error=" + url.QueryEscape(`<img src=x onerror="alert(1)">`), "identity provider refused: &lt;img src=x onerror=&#34;alert(1)&#34;&gt;", 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://localhost/oidc/callback?"+tc.query, nil))
			page := rec.Body.String()
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
				t.Fatalf("browser callback failure served as %q: %s", got, page)
			}
			for _, want := range []string{`<html lang="en">`, `<meta name="viewport" content="width=device-width,initial-scale=1">`, "<h1>Device was not approved</h1>", "start connecting again", `href="/"`, tc.reason} {
				if !strings.Contains(page, want) {
					t.Errorf("failure page lacks %q", want)
				}
			}
			if strings.Contains(page, "<img") || strings.Contains(page, `{"error"`) {
				t.Errorf("failure page carries raw provider text or a JSON body: %s", page)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("failure page may be cached: %q", rec.Header().Get("Cache-Control"))
			}
		})
	}
}
