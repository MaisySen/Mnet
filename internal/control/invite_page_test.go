package control

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"fintex.au/mnet/internal/relay"
)

func invitePageServer(t *testing.T) *Server { return invitePageServerWithApp(t, "") }

// invitePageServerWithApp is a server whose operator named where the app is
// installed from; an empty address is a server without one.
func invitePageServerWithApp(t *testing.T, appURL string) *Server {
	t.Helper()
	st, err := Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	app, _, err := NewServerWithOptions(st, relay.NewHub(), "https://control.invalid", "fixture", ServerOptions{AppURL: appURL})
	if err != nil {
		t.Fatal(err)
	}
	return app
}

// The one address a page may name: where the operator said the app is. It
// carries characters that would end an attribute if they were not escaped.
const fixtureAppURL = `https://get.example.test/mnet?from=invite&note="quoted"<b>`

// The invite page is opened by someone who is not signed in to anything,
// from a link whose secret half the server never receives. It must be the
// same static page for everyone, load nothing from anywhere and be kept out
// of caches and frames. An operator may name where the app is installed
// from; the page then links to exactly that address and is otherwise the
// same sealed page.
func TestInvitePageIsStaticAndSealed(t *testing.T) {
	t.Run("no app address", func(t *testing.T) { invitePageIsStaticAndSealed(t, "") })
	t.Run("app address set", func(t *testing.T) { invitePageIsStaticAndSealed(t, fixtureAppURL) })
}

func invitePageIsStaticAndSealed(t *testing.T, appURL string) {
	app := invitePageServerWithApp(t, appURL)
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
	if again := get("GET", "/invite"); again.Body.String() != page.Body.String() {
		t.Error("the page is not the same on every request")
	}

	body := page.Body.String()
	const install = `<h2>1. Install Mnet</h2><p>Put the Mnet app on this device. The person who invited you can tell you where to get it. If you already have it, go to step 2.</p>`
	if appURL == "" {
		// Without an app address the page is the one static page, unchanged.
		if body != invitePage {
			t.Error("without an app address the page is not the static invite page")
		}
		if !strings.Contains(body, install) || strings.Contains(body, "Get the app") || strings.Contains(body, "getApp") {
			t.Error("without an app address the page offers one, or lost its install step")
		}
	} else {
		// The address appears once, escaped, in one link that keeps this
		// page open and tells the other site nothing about it.
		link := `<a class="button secondary" id="getApp" href="` + html.EscapeString(appURL) + `" target="_blank" rel="noopener noreferrer">Get the app</a>`
		if strings.Count(body, link) != 1 || strings.Count(body, html.EscapeString(appURL)) != 1 || strings.Contains(body, `note="quoted"`) || strings.Contains(body, "<b>") {
			t.Fatalf("the page does not link once, escaped, to the app address: %s", body)
		}
		if strings.Contains(body, "can tell you where to get it") {
			t.Error("the page still sends the reader to ask where the app is")
		}
		// Everything else is the static page: only the install step differs.
		before, after, found := strings.Cut(invitePage, install)
		if !found || !strings.HasPrefix(body, before+`<h2>1. Install Mnet</h2>`) || !strings.HasSuffix(body, after) {
			t.Error("the app address changed more than the install step")
		}
		if strings.Index(body, `id="getApp"`) > strings.Index(body, `id="open"`) {
			t.Error("Get the app comes after Open in Mnet; it belongs to step 1")
		}
		// That one address aside, the page is held to the same seal.
		body = strings.Replace(body, html.EscapeString(appURL), "", 1)
	}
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

// The app address is shown to people the operator invites, as a link they
// are told to follow. Anything that is not a plain https address with a
// host is refused when the server is built, in words an operator can act on.
func TestAppURLMustBeAnHTTPSAddress(t *testing.T) {
	st, err := Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	build := func(appURL string) (*Server, error) {
		app, _, err := NewServerWithOptions(st, relay.NewHub(), "https://control.invalid", "fixture", ServerOptions{AppURL: appURL})
		return app, err
	}
	for _, refused := range []string{
		"http://get.example.test/mnet", "get.example.test/mnet", "//get.example.test/mnet", "/mnet", "https://", "https:///mnet", "https:get.example.test",
		"https://user@get.example.test/mnet", "https://user:secret@get.example.test/mnet", "https://:secret@get.example.test/",
		"javascript:alert(1)", "data:text/html,hello", "ftp://get.example.test/mnet", "mailto:someone@example.test", "mnet://invite",
		" https://get.example.test/mnet", "https://get.example.test/mnet\n", "https://get example.test/", "https://get.example.test/" + strings.Repeat("a", 2048),
	} {
		_, err := build(refused)
		if err == nil {
			t.Errorf("app address %q was accepted", refused)
			continue
		}
		if !strings.Contains(err.Error(), "-app-url") || !strings.Contains(err.Error(), "https://") {
			t.Errorf("refusal of %q does not say what to give instead: %v", refused, err)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("refusal repeats a password from the address: %v", err)
		}
	}
	for _, accepted := range []string{"https://get.example.test", "https://get.example.test/mnet?from=invite#install", "HTTPS://Get.Example.test:8443/Mnet", "https://[2001:db8::1]/mnet", fixtureAppURL} {
		if _, err := build(accepted); err != nil {
			t.Errorf("app address %q was refused: %v", accepted, err)
		}
	}
}

// The dashboard learns the app address from the state it already reads. A
// server without one sends the state it always sent.
func TestAdminStateCarriesTheAppAddressOnlyWhenSet(t *testing.T) {
	for _, appURL := range []string{"", fixtureAppURL} {
		app := invitePageServerWithApp(t, appURL)
		login := adminPost(app, "https://control.invalid", "/admin/api/login", `{"password":"fixture"}`)
		if login.Code != 200 {
			t.Fatalf("sign-in: %d %s", login.Code, login.Body)
		}
		req := httptest.NewRequest("GET", "https://control.invalid/admin/api/state", nil)
		for _, cookie := range login.Result().Cookies() {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		var state map[string]json.RawMessage
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &state) != nil {
			t.Fatalf("state: %d %s", rec.Code, rec.Body)
		}
		got, present := state["app_url"]
		if appURL == "" {
			if present {
				t.Errorf("state names an app address nobody set: %s", got)
			}
			continue
		}
		var value string
		if json.Unmarshal(got, &value) != nil || value != appURL {
			t.Errorf("state app_url is %s, want %q", got, appURL)
		}
	}
}

// The Add a device card shows the app link from DOM properties, never by
// writing the address into markup, and only for an https address.
func TestDashboardShowsTheAppLinkSafely(t *testing.T) {
	for _, want := range []string{
		`<p id="appLinkRow" class="muted hidden">`,
		`<a id="appLink" target="_blank" rel="noopener noreferrer">Get the app</a>`,
		"function showAppLink(",
	} {
		if !strings.Contains(dashboardHTML, want) {
			t.Fatalf("dashboard lacks %q", want)
		}
	}
	start := strings.Index(dashboardHTML, "function showAppLink(")
	end := strings.Index(dashboardHTML[start:], "\nfunction ")
	if end < 0 {
		t.Fatal("showAppLink is not followed by another function")
	}
	show := dashboardHTML[start : start+end]
	if !strings.Contains(show, "/^https:\\/\\//") || !strings.Contains(show, "setAttribute('href'") {
		t.Errorf("the app link is not limited to https or not set as an attribute: %s", show)
	}
	for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write"} {
		if strings.Contains(show, banned) {
			t.Errorf("showAppLink uses %s", banned)
		}
	}
}
