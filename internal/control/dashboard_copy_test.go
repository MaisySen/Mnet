package control

import (
	"crypto/sha256"
	"fmt"
	"net/http"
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
	// The callback is accepted only from the browser that confirmed the
	// approval, so the refusal case carries that browser's cookie.
	app.oidcStates["denied"] = oidcState{NodeID: "node-000000", Exp: time.Now().Add(time.Hour), Provider: provider, BrowserHash: sha256.Sum256([]byte("confirming-browser"))}
	for _, tc := range []struct {
		name, query, reason string
		status              int
	}{
		{"unknown state", "/oidc/callback?state=never-issued&code=unused", "login state unknown, expired or started in another browser; open the approval link again in this browser", 400},
		{"provider refusal", "/oidc/callback?state=denied&error=" + url.QueryEscape(`<img src=x onerror="alert(1)">`), "identity provider refused: &lt;img src=x onerror=&#34;alert(1)&#34;&gt;", 403},
		// The approval link itself is opened in a browser and goes stale when
		// the device is denied, removed or joins again.
		{"stale approval link", "/oidc/start?node_id=node-000000&token=not-the-token", "unknown node or token", 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("GET", "http://localhost"+tc.query, nil)
			req.AddCookie(&http.Cookie{Name: "mnet_oidc_login", Value: "confirming-browser"})
			app.Handler().ServeHTTP(rec, req)
			page := rec.Body.String()
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
				t.Fatalf("browser-facing failure served as %q: %s", got, page)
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
	for i := len(app.oidcStates); i < maxPendingOIDCStates; i++ {
		app.oidcStates[fmt.Sprint("full-", i)] = oidcState{NodeID: "node-000000", Exp: time.Now().Add(time.Hour), Provider: provider}
	}
	// Opening the link only asks for confirmation; the login state is
	// reserved by that page's same-origin POST.
	rec := httptest.NewRecorder()
	busy := httptest.NewRequest("POST", "http://localhost/oidc/start?node_id=node-000000&token=synthetic-benchmark-token", nil)
	busy.Header.Set("Origin", "http://localhost")
	app.Handler().ServeHTTP(rec, busy)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") || !strings.Contains(rec.Body.String(), "too many pending logins; try again later") {
		t.Errorf("busy approval link is not a readable retry page: %d %q %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

// The Add a device card states how long an invite works. Keep that sentence
// true to the server, and keep the QR code drawn from DOM calls: the matrix
// comes from a response and must never be parsed as markup.
func TestDashboardInviteCardMatchesTheServer(t *testing.T) {
	if !strings.Contains(dashboardHTML, "Works once, for 24 hours.") || inviteLifetime != 24*time.Hour {
		t.Fatalf("dashboard sentence and the %s invite lifetime disagree", inviteLifetime)
	}
	if !strings.Contains(dashboardHTML, "api('/admin/api/invites',") {
		t.Fatal("Add a device does not use the invite endpoint through the dashboard's JSON helper")
	}
	start := strings.Index(dashboardHTML, "function drawQR(")
	if start < 0 {
		t.Fatal("dashboard has no drawQR function")
	}
	end := strings.Index(dashboardHTML[start:], "\nfunction ")
	if end < 0 {
		t.Fatal("drawQR is not followed by another function")
	}
	draw := dashboardHTML[start : start+end]
	if !strings.Contains(draw, "createElementNS('http://www.w3.org/2000/svg'") {
		t.Error("the QR code is not built with createElementNS")
	}
	for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "DOMParser"} {
		if strings.Contains(draw, banned) {
			t.Errorf("drawQR uses %s", banned)
		}
	}
}

// The landing page tells a newcomer how a device joins. That is now one invite
// link from the operator, not server and network details typed by hand, and
// the lifetime it states has to be the one the server gives an invite.
func TestLandingExplainsJoiningByInvite(t *testing.T) {
	if inviteLifetime != 24*time.Hour {
		t.Fatalf("landing page says 24 hours but an invite lasts %s", inviteLifetime)
	}
	for _, want := range []string{
		"<h2>Adding a device</h2>",
		"Ask the person who runs this network for an invite link.",
		"An invite link works once, for 24 hours.",
		"choose Add a device",
		"Signing into this website does not connect a device.",
		// The member card's limits stay as they were.
		"Signing in does not enroll a device or grant membership; device approval is not live connectivity.",
	} {
		if !strings.Contains(landingHTML, want) {
			t.Errorf("landing page is missing %q", want)
		}
	}
	for _, gone := range []string{
		"still needs the control-server and network details",
		"Connecting the Mnet app",
		"--server",
	} {
		if strings.Contains(landingHTML, gone) {
			t.Errorf("landing page still says %q", gone)
		}
	}
}
