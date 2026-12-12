package control_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// Whoever requests a device enrollment also receives its approval link and
// can hand it to someone else. A signed-in browser that is merely navigated
// to that link (a cross-site link, redirect or pop-up) must not approve the
// device: approval needs a deliberate confirmation made on the control
// origin, by the same browser that then returns from the identity provider.
func TestOIDCApprovalNeedsConfirmationFromTheSameBrowser(t *testing.T) {
	fake := newFakeOIDC(t, false)
	ts, pw, store := testEnvOIDCStore(t, fake)
	admin := adminLogin(t, ts.URL, pw)
	post(t, ts.URL+"/admin/api/networks", map[string]string{"name": "sso"}, map[string]string{"Cookie": admin.String()})
	_, body := post(t, ts.URL+"/api/join", netmap.JoinRequest{Network: "sso", Name: "requested", PubKey: fakePubKey(0x51)}, nil)
	var jr netmap.JoinResponse
	if err := json.Unmarshal(body, &jr); err != nil || jr.Approved || jr.ApprovalURL == "" {
		t.Fatalf("join: %v %+v", err, jr)
	}
	approved := func() bool {
		t.Helper()
		for _, node := range store.Snapshot().Nodes {
			if node.ID == jr.NodeID {
				return node.Approved
			}
		}
		t.Fatal("node gone")
		return false
	}
	do := func(c *http.Client, method, u, origin string) (int, string, string) {
		t.Helper()
		req, err := http.NewRequest(method, u, nil)
		if err != nil {
			t.Fatal(err)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		page, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Location"), string(page)
	}

	// Navigation alone: follow every redirect the link produces.
	victim := accountBrowser(t)
	u := jr.ApprovalURL
	for hops := 0; hops < 6 && u != ""; hops++ {
		_, u, _ = do(victim, "GET", u, "")
	}
	if approved() {
		t.Fatal("opening the approval link approved the device without confirmation")
	}
	code, location, page := do(victim, "GET", jr.ApprovalURL, "")
	if code != 200 || location != "" || !strings.Contains(page, "requested") || !strings.Contains(page, "sso") || !strings.Contains(page, `method="post"`) {
		t.Fatalf("approval link is not a confirmation page: %d %q", code, location)
	}

	// A form on another site cannot confirm on the visitor's behalf.
	if code, location, _ := do(victim, "POST", jr.ApprovalURL, "https://attacker.invalid"); code != 403 || location != "" {
		t.Fatalf("cross-site confirmation: %d %q", code, location)
	}

	// The requester confirms with its own client, then sends the resulting
	// provider link to a signed-in person. Their browser never confirmed.
	requester := accountBrowser(t)
	code, authorization, _ := do(requester, "POST", jr.ApprovalURL, "")
	if code != 303 || !strings.HasPrefix(authorization, fake.srv.URL+"/auth?") {
		t.Fatalf("confirmed start: %d %q", code, authorization)
	}
	_, callback, _ := do(victim, "GET", authorization, "")
	if code, _, _ := do(victim, "GET", callback, ""); code != 400 || approved() {
		t.Fatalf("callback in a browser that never confirmed: %d approved=%v", code, approved())
	}

	// Confirming in the browser that signs in still completes the approval.
	code, authorization, _ = do(victim, "POST", jr.ApprovalURL, ts.URL)
	if code != 303 {
		t.Fatalf("same-origin confirmation: %d", code)
	}
	_, callback, _ = do(victim, "GET", authorization, "")
	if code, _, page := do(victim, "GET", callback, ""); code != 200 || !strings.Contains(page, "Device approved") || !approved() {
		t.Fatalf("confirmed approval: %d approved=%v", code, approved())
	}
}

// Every response carries Referrer-Policy: no-referrer, and under that policy
// a browser serializes the Origin of a form submission as "null". The
// confirmation form would then be refused as cross-origin by the very check
// that protects it. The confirmation page alone relaxes the policy to
// same-origin, which keeps the real Origin on its own POST and still sends
// no referrer to the identity provider.
func TestOIDCConfirmationFormKeepsItsOriginInABrowser(t *testing.T) {
	fake := newFakeOIDC(t, false)
	ts, pw, _ := testEnvOIDCStore(t, fake)
	admin := adminLogin(t, ts.URL, pw)
	post(t, ts.URL+"/admin/api/networks", map[string]string{"name": "sso"}, map[string]string{"Cookie": admin.String()})
	_, body := post(t, ts.URL+"/api/join", netmap.JoinRequest{Network: "sso", Name: "requested", PubKey: fakePubKey(0x52)}, nil)
	var jr netmap.JoinResponse
	if err := json.Unmarshal(body, &jr); err != nil || jr.ApprovalURL == "" {
		t.Fatalf("join: %v %+v", err, jr)
	}
	resp, err := http.Get(jr.ApprovalURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Referrer-Policy"); resp.StatusCode != 200 || got != "same-origin" {
		t.Fatalf("confirmation page status %d, Referrer-Policy %q; a browser would submit its form with Origin: null", resp.StatusCode, got)
	}
	// A submission that did arrive with the opaque origin stays refused.
	req, err := http.NewRequest("POST", jr.ApprovalURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "null")
	refused, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	refused.Body.Close()
	if refused.StatusCode != http.StatusForbidden {
		t.Fatalf("opaque-origin submission returned %d, want 403", refused.StatusCode)
	}
	// Other pages keep the stricter default.
	other, err := http.Get(ts.URL + "/admin")
	if err != nil {
		t.Fatal(err)
	}
	other.Body.Close()
	if got := other.Header.Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("admin page Referrer-Policy %q, want no-referrer", got)
	}
}
