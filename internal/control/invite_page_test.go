package control

import (
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"fintex.au/mnet/internal/relay"
)

func invitePageServer(t *testing.T) *Server {
	t.Helper()
	st, err := Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	app, _, err := NewServer(st, relay.NewHub(), "https://control.invalid", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	return app
}

// The invite page is opened by someone who is not signed in to anything,
// from a link whose secret half the server never receives. It must be the
// same static page for everyone, load nothing from anywhere and be kept out
// of caches and frames.
func TestInvitePageIsStaticAndSealed(t *testing.T) {
	app := invitePageServer(t)
	get := func(method, target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, httptest.NewRequest(method, "https://control.invalid"+target, nil))
		return rec
	}
	page := get("GET", "/invite")
	if page.Code != 200 || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("GET /invite: %d %q", page.Code, page.Header().Get("Content-Type"))
	}
	for header, want := range map[string]string{
		"Content-Security-Policy": "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'",
		"Cache-Control":           "no-store",
		"Referrer-Policy":         "no-referrer",
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
	} {
		if got := page.Header().Get(header); got != want {
			t.Errorf("%s is %q, want %q", header, got, want)
		}
	}
	head := get("HEAD", "/invite")
	if head.Code != 200 || head.Header().Get("Cache-Control") != "no-store" || head.Header().Get("Content-Security-Policy") != page.Header().Get("Content-Security-Policy") {
		t.Errorf("HEAD /invite: %d %v", head.Code, head.Header())
	}
	for _, method := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		if rec := get(method, "/invite"); rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s /invite: %d Allow %q", method, rec.Code, rec.Header().Get("Allow"))
		}
	}
	for _, target := range []string{"/invite/", "/invite/home", "/invites"} {
		if rec := get("GET", target); rec.Code != 404 {
			t.Errorf("GET %s: %d, want 404", target, rec.Code)
		}
	}
	// Nothing a request carries changes the page: it cannot reflect input.
	if echoed := get("GET", "/invite?n=reflected-network&k=mnet_reflectedreflectedreflected"); echoed.Body.String() != page.Body.String() {
		t.Error("the page changed with the request's query")
	}

	body := page.Body.String()
	for _, want := range []string{
		`<html lang="en">`,
		`<meta name="viewport" content="width=device-width,initial-scale=1">`,
		"You have been invited to a private network",
		"Install Mnet",
		"Open in Mnet",
		"On a computer",
		`mnet up "`,
		"Copy invite link",
		"This invite link is incomplete",
		"<noscript>",
		"Copy this page's address and paste it into Mnet under Join with an invite.",
		`role="status"`,
		"forced-colors:active",
		":focus-visible",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("invite page lacks %q", want)
		}
	}
	// The page reads the part of its address after '#'. It must have no way
	// to send that anywhere: no requests, no forms, nothing loaded.
	sealed := strings.ReplaceAll(body, `xmlns="http://www.w3.org/2000/svg"`, "")
	for _, banned := range []string{"fetch(", "XMLHttpRequest", "sendBeacon", "WebSocket", "EventSource", "<form", "<img", "<link", "<iframe", "<object", "<embed", " src=", "url(", "@import", "http://", "https://", "document.cookie", "localStorage", "sessionStorage", "window.open", "location.assign", "location.replace", "location.href="} {
		if strings.Contains(sealed, banned) {
			t.Errorf("invite page contains %q", banned)
		}
	}
	// Plain words only: the person invited never needs these terms.
	for _, jargon := range []string{"auth key", "Auth key", "node", "ACL", "WireGuard", "control server", "enroll"} {
		if strings.Contains(body, jargon) {
			t.Errorf("invite page uses the term %q", jargon)
		}
	}
}

// The page decides in the browser whether the link is usable. It must apply
// the same two shapes the Go parser applies, character for character.
func TestInvitePageUsesTheInviteShapes(t *testing.T) {
	source, err := os.ReadFile("../invite/invite.go")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile("(networkForm|keyForm) += regexp\\.MustCompile\\(`([^`]+)`\\)").FindAllStringSubmatch(string(source), -1)
	if len(found) != 2 {
		t.Fatalf("expected the network and key shapes in invite.go, found %d", len(found))
	}
	for _, shape := range found {
		if strings.Contains(shape[2], "/") {
			t.Fatalf("%s cannot be written as a script pattern unchanged: %s", shape[1], shape[2])
		}
		if !strings.Contains(invitePage, shape[1]+"=/"+shape[2]+"/") {
			t.Errorf("invite page does not check %s with %s", shape[1], shape[2])
		}
	}
	if !strings.Contains(invitePage, "length>512") {
		t.Error("invite page does not bound the link length the way the parser does")
	}
}
