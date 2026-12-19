package localapi

import (
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func validCapability(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == 32
}

// The read-only capability lives and dies with the full one: stable while
// the full token is, new whenever the full token is new, never equal to it.
func TestViewerTokenLifecycleFollowsTheFullToken(t *testing.T) {
	dir := t.TempDir()
	first, err := EnsureTokens(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !validCapability(first.Full) || !validCapability(first.Viewer) || first.Full == first.Viewer {
		t.Fatal("capabilities are not two distinct 32-byte random values")
	}
	again, err := EnsureTokens(dir)
	if err != nil || again != first {
		t.Fatal("capabilities not stable", err)
	}
	if full, err := ReadToken(dir); err != nil || full != first.Full {
		t.Fatal("full capability not readable", err)
	}
	if viewer, err := ReadViewerToken(dir); err != nil || viewer != first.Viewer {
		t.Fatal("viewer capability not readable", err)
	}
	if full, err := EnsureToken(dir); err != nil || full != first.Full {
		t.Fatal("EnsureToken changed the full capability", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(viewerTokenPath(dir))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("viewer capability is not owner-only like the full one", err)
		}
	}

	// An operator removes the full token to make a new one: the viewer token
	// is made new with it, so no reader of the old pair keeps any access.
	if err := os.Remove(tokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	second, err := EnsureTokens(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second.Full == first.Full || second.Viewer == first.Viewer || second.Viewer == second.Full || !validCapability(second.Viewer) {
		t.Fatal("viewer capability outlived the full one it was made with")
	}

	// A daemon from before the viewer capability left only the full token.
	if err := os.Remove(viewerTokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	third, err := EnsureTokens(dir)
	if err != nil {
		t.Fatal(err)
	}
	if third.Full != second.Full || !validCapability(third.Viewer) || third.Viewer == second.Viewer {
		t.Fatal("missing viewer capability not added beside the kept full one")
	}

	// A damaged viewer token authenticates nobody. It grants nothing a new
	// one does not, so it is replaced; the full token is kept.
	for _, damaged := range []string{"", "short", strings.Repeat("z", 64), strings.Repeat("a", 65), third.Full} {
		if err := os.WriteFile(viewerTokenPath(dir), []byte(damaged), 0600); err != nil {
			t.Fatal(err)
		}
		replaced, err := EnsureTokens(dir)
		if err != nil {
			t.Fatalf("damaged viewer capability %q: %v", damaged, err)
		}
		if replaced.Full != third.Full || !validCapability(replaced.Viewer) || replaced.Viewer == replaced.Full {
			t.Fatalf("damaged viewer capability %q not replaced by a distinct valid one", damaged)
		}
		if read, err := ReadViewerToken(dir); err != nil || read != replaced.Viewer {
			t.Fatal("replacement not published", err)
		}
	}

	// A damaged full token still fails closed, and the viewer one is left.
	viewerBefore, err := os.ReadFile(viewerTokenPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenPath(dir), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if tokens, err := EnsureTokens(dir); err == nil || tokens != (Tokens{}) {
		t.Fatal("damaged full capability accepted")
	}
	if after, err := os.ReadFile(viewerTokenPath(dir)); err != nil || string(after) != string(viewerBefore) {
		t.Fatal("refused start changed the viewer capability", err)
	}
}

func TestViewerTokenLinkRefused(t *testing.T) {
	dir := t.TempDir()
	if _, err := EnsureTokens(dir); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte(strings.Repeat("a", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(viewerTokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, viewerTokenPath(dir)); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := ReadViewerToken(dir); err == nil {
		t.Fatal("linked viewer capability read")
	}
	if _, err := EnsureTokens(dir); err == nil || !strings.Contains(err.Error(), viewerTokenPath(dir)) {
		t.Fatalf("linked viewer capability accepted or not named: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != strings.Repeat("a", 64) {
		t.Fatal("link target changed", err)
	}
	// A new full token must not write through the link either.
	if err := os.Remove(tokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureTokens(dir); err == nil {
		t.Fatal("viewer capability replaced through a link")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != strings.Repeat("a", 64) {
		t.Fatal("link target changed", err)
	}
}

// The scope is decided in front of every route: a handler never sees a
// viewer request it was not meant for, whatever the method or path spelling.
func TestViewerScopeIsDecidedBeforeTheHandler(t *testing.T) {
	tokens, err := EnsureTokens(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var reached []string
	var readOnly bool
	h := RequireTokens(tokens.Full, tokens.Viewer, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = append(reached, r.Method+" "+r.URL.Path)
		readOnly = ReadOnly(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	for _, tc := range []struct {
		method, target, credential string
		header                     [2]string
		want                       int
	}{
		{"GET", "/localapi/status", tokens.Viewer, [2]string{}, 200},
		{"GET", "/localapi/session-peers", tokens.Viewer, [2]string{}, 200},
		{"GET", "/localapi/status?verbose=1", tokens.Viewer, [2]string{}, 200},
		{"GET", "http://127.0.0.1:47373/localapi/status", tokens.Viewer, [2]string{}, 200},
		{"HEAD", "/localapi/status", tokens.Viewer, [2]string{}, 403},
		{"POST", "/localapi/status", tokens.Viewer, [2]string{}, 403},
		{"PUT", "/localapi/session-peers", tokens.Viewer, [2]string{}, 403},
		{"OPTIONS", "*", tokens.Viewer, [2]string{}, 403},
		{"GET", "/localapi/up", tokens.Viewer, [2]string{}, 403},
		{"POST", "/localapi/up", tokens.Viewer, [2]string{}, 403},
		{"POST", "/localapi/down", tokens.Viewer, [2]string{}, 403},
		{"POST", "/localapi/leave", tokens.Viewer, [2]string{}, 403},
		{"POST", "/localapi/down", tokens.Viewer, [2]string{"X-HTTP-Method-Override", "GET"}, 403},
		{"GET", "/localapi/down", tokens.Viewer, [2]string{"X-HTTP-Method-Override", "POST"}, 403},
		{"GET", "/localapi/not-a-route", tokens.Viewer, [2]string{}, 403},
		{"GET", "/localapi/status/", tokens.Viewer, [2]string{}, 403},
		{"GET", "/localapi/status/../up", tokens.Viewer, [2]string{}, 403},
		{"GET", "/localapi/session-peers/../down", tokens.Viewer, [2]string{}, 403},
		{"GET", "//localapi/status", tokens.Viewer, [2]string{}, 403},
		{"GET", "/localapi/./status", tokens.Viewer, [2]string{}, 403},
		{"GET", "/localapi%2Fstatus", tokens.Viewer, [2]string{}, 403},
		{"GET", "/localapi/session%2Dpeers", tokens.Viewer, [2]string{}, 403},
		{"GET", "/LOCALAPI/STATUS", tokens.Viewer, [2]string{}, 403},
		{"GET", "/localapi/status", tokens.Viewer, [2]string{"Origin", "http://127.0.0.1:47373"}, 403},
		{"GET", "/localapi/status", tokens.Viewer, [2]string{"Sec-Fetch-Site", "same-origin"}, 403},
		{"GET", "/localapi/status", tokens.Viewer + "0", [2]string{}, 401},
		{"GET", "/localapi/status", "", [2]string{}, 401},
		{"POST", "/localapi/down", tokens.Full, [2]string{}, 200},
		{"GET", "/localapi/not-a-route", tokens.Full, [2]string{}, 200},
	} {
		t.Run(tc.method+" "+tc.target, func(t *testing.T) {
			reached, readOnly = nil, false
			r := httptest.NewRequest(tc.method, tc.target, nil)
			if tc.credential != "" {
				r.Header.Set(TokenHeader, tc.credential)
			}
			if tc.header[0] != "" {
				r.Header.Set(tc.header[0], tc.header[1])
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != tc.want || (len(reached) == 1) != (tc.want == 200) {
				t.Fatalf("status %d, reached %v", rec.Code, reached)
			}
			if tc.want == 200 && readOnly != (tc.credential == tokens.Viewer) {
				t.Fatalf("read-only scope %v for this credential", readOnly)
			}
			if tc.want == 403 && tc.header[0] != "Origin" && tc.header[0] != "Sec-Fetch-Site" && !strings.Contains(rec.Body.String(), "this needs an administrator: run the command elevated") {
				t.Fatalf("scope refusal does not say what to do: %q", rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), tokens.Full) || strings.Contains(rec.Body.String(), tokens.Viewer) {
				t.Fatal("capability echoed in a response")
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("response may be cached")
			}
		})
	}
	// No configured viewer capability: an empty header is not a match for it.
	only := RequireToken(tokens.Full, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	for _, credential := range []string{"", tokens.Viewer} {
		r := httptest.NewRequest("GET", "/localapi/status", nil)
		r.Header.Set(TokenHeader, credential)
		rec := httptest.NewRecorder()
		only.ServeHTTP(rec, r)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("credential %q accepted without a viewer capability: %d", credential, rec.Code)
		}
	}
}

// A program that can read only the viewer capability uses it for the two
// reads, and is told, before anything is sent, that the rest needs an
// administrator. The full capability is preferred whenever it is readable.
func TestTransportFallsBackToViewerTokenForReadsOnly(t *testing.T) {
	dir := t.TempDir()
	tokens, err := EnsureTokens(dir)
	if err != nil {
		t.Fatal(err)
	}
	var sent []string
	base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sent = append(sent, r.Header.Get(TokenHeader))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}")), Header: make(http.Header)}, nil
	})
	transport := Transport{StateDir: dir, Base: base}
	do := func(method, target string) error {
		r, _ := http.NewRequest(method, target, strings.NewReader("{}"))
		resp, err := transport.RoundTrip(r)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	if err := do("POST", "http://mnetd/localapi/down"); err != nil || len(sent) != 1 || sent[0] != tokens.Full {
		t.Fatal("full capability not preferred", err, len(sent))
	}

	// As a person whose account cannot open the full capability.
	if err := os.Remove(tokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	sent = nil
	for _, target := range []string{"http://mnetd/localapi/status", "http://127.0.0.1:47373/localapi/session-peers"} {
		if err := do("GET", target); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 2 || sent[0] != tokens.Viewer || sent[1] != tokens.Viewer {
		t.Fatal("reads did not fall back to the viewer capability")
	}
	sent = nil
	for _, tc := range [][2]string{{"POST", "http://mnetd/localapi/down"}, {"POST", "http://mnetd/localapi/up"}, {"POST", "http://mnetd/localapi/leave"}, {"GET", "http://mnetd/localapi/up"}, {"HEAD", "http://mnetd/localapi/status"}, {"GET", "http://mnetd/localapi/status/../down"}} {
		err := do(tc[0], tc[1])
		if !errors.Is(err, ErrNeedsAdministrator) || err.Error() != "this needs an administrator: run the command elevated" {
			t.Fatalf("%s %s with only the viewer capability: %v", tc[0], tc[1], err)
		}
	}
	if len(sent) != 0 {
		t.Fatal("a request the viewer capability cannot make was sent anyway")
	}
	r, _ := http.NewRequest("GET", "http://untrusted.example/localapi/status", nil)
	if _, err := transport.RoundTrip(r); err == nil || len(sent) != 0 {
		t.Fatal("viewer capability sent to an unapproved destination")
	}

	// Neither capability readable: the existing setup error.
	if err := os.Remove(viewerTokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	if err := do("GET", "http://mnetd/localapi/status"); !errors.Is(err, ErrCredential) || len(sent) != 0 {
		t.Fatal("no capability:", err)
	}
}
