package control_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// The dashboard address is often typed or bookmarked with a trailing slash.
// It must reach the dashboard, not a bare "404 page not found".
func TestAdminTrailingSlashReachesTheDashboard(t *testing.T) {
	ts, _ := testEnv(t)
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(ts.URL + "/admin/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode > 399 || resp.Header.Get("Location") != "/admin" {
		t.Fatalf("/admin/: %d Location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, err = http.Get(ts.URL + "/admin/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(page), "<title>Mnet admin</title>") {
		t.Fatalf("/admin/ did not reach the dashboard: %d", resp.StatusCode)
	}
	// Only a page view is redirected: a redirected write could be replayed.
	resp, err = noFollow.Post(ts.URL+"/admin/", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("POST /admin/: %d", resp.StatusCode)
	}
}

// A mistyped or stale browser address gets a readable page with a way back.
// Programs calling an API path keep a JSON error they can parse.
func TestUnknownPathsAreReadableForBrowsersAndJSONForAPIs(t *testing.T) {
	ts, _ := testEnv(t)
	for _, path := range []string{"/nope", "/admin/nope", "/account/nope", "/join/approve/extra", "/healthz/x", "/%3Cscript%3Ealert(1)%3C/script%3E-marker"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		page := string(raw)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d", path, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("%s: content type %q", path, ct)
		}
		for _, want := range []string{`<html lang="en">`, `name="viewport"`, "<h1>Page not found</h1>", `href="/"`, `href="/admin"`, `href="/account/"`, "Fintex Australia"} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: page lacks %q", path, want)
			}
		}
		// The address is chosen by whoever made the link; do not repeat it.
		if strings.Contains(page, "marker") || strings.Contains(page, "nope") || strings.Contains(page, "404 page not found") {
			t.Errorf("%s: page repeats the requested address or is the bare default: %s", path, page)
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("X-Frame-Options") != "DENY" || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'none'") {
			t.Errorf("%s: hardening headers missing: %v", path, resp.Header)
		}
	}
	for _, path := range []string{"/api/nope", "/admin/api/nope", "/account/api/nope", "/api/", "/admin/api/"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var body netmap.APIError
		if resp.StatusCode != http.StatusNotFound || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") || json.Unmarshal(raw, &body) != nil || body.Error == "" {
			t.Errorf("%s: %d %q %s", path, resp.StatusCode, resp.Header.Get("Content-Type"), raw)
		}
		if resp.Header.Get("Content-Security-Policy") != "default-src 'none'" {
			t.Errorf("%s: API error can load content: %q", path, resp.Header.Get("Content-Security-Policy"))
		}
	}
	// Known pages are unaffected.
	for _, path := range []string{"/", "/admin", "/account/", "/healthz", "/join/approve"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
}
