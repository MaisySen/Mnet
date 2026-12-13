package control

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/invite"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

func inviteFixture(t *testing.T, base string) (*Server, *Store, *netmap.Network) {
	t.Helper()
	st, err := Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	app, _, err := NewServer(st, relay.NewHub(), base, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	app.sessions["valid"] = time.Now().Add(time.Hour)
	network, err := st.CreateNetwork("home")
	if err != nil {
		t.Fatal(err)
	}
	return app, st, network
}

func invitePubKey(b byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))
}

func adminPost(app *Server, base, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", base+path, strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: "mnet_admin", Value: "valid"})
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", base)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec
}

// "Add a device" is one request: it answers with a link that carries this
// server, the network name and a key that works once and stops working
// after a day, plus the QR code for that same link.
func TestAdminInviteIsAOneTimeDayLongLink(t *testing.T) {
	const base = "https://control.invalid"
	app, st, network := inviteFixture(t, base)
	before := time.Now()
	rec := adminPost(app, base, "/admin/api/invites", `{"network_id":"`+network.ID+`"}`)
	if rec.Code != 200 {
		t.Fatalf("invite: %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("an invite may be cached: %q", got)
	}
	var out struct {
		Link      string    `json:"link"`
		ExpiresAt time.Time `json:"expires_at"`
		QR        []string  `json:"qr"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	server, name, key, err := invite.Parse(out.Link)
	if err != nil {
		t.Fatalf("the link %q is not an invite: %v", out.Link, err)
	}
	if server != base || name != "home" {
		t.Fatalf("invite names %s / %s, want %s / home", server, name, base)
	}
	keys := st.Snapshot().AuthKeys
	if len(keys) != 1 {
		t.Fatalf("%d keys stored, want the one invite key", len(keys))
	}
	stored := keys[0]
	if stored.Key != key || stored.NetworkID != network.ID || stored.Reusable || stored.Note != "invite" || stored.ExpiresAt == nil {
		t.Fatalf("stored key is not a one-time invite key for this network: %+v", stored)
	}
	if life := stored.ExpiresAt.Sub(before); life < 24*time.Hour-time.Minute || life > 24*time.Hour+time.Minute {
		t.Errorf("invite lasts %s, want 24 hours", life)
	}
	if !out.ExpiresAt.Equal(*stored.ExpiresAt) {
		t.Errorf("answer says the invite ends %s, the key ends %s", out.ExpiresAt, stored.ExpiresAt)
	}
	want, err := inviteQR(out.Link)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(out.QR, "\n") != strings.Join(want, "\n") || len(out.QR) == 0 {
		t.Error("the QR code is not the code for the link in the same answer")
	}

	// The key in the link joins one device without waiting for approval and
	// then never again.
	first, err := st.Join(netmap.JoinRequest{Network: name, Name: "phone", PubKey: invitePubKey(0x31), AuthKey: key})
	if err != nil || !first.Approved {
		t.Fatalf("invite key did not join a device: %+v %v", first, err)
	}
	if _, err := st.Join(netmap.JoinRequest{Network: name, Name: "second-phone", PubKey: invitePubKey(0x32), AuthKey: key}); err != ErrBadAuthKey {
		t.Fatalf("invite key was accepted twice: %v", err)
	}

	// The audit log records that an invite was made and for which network,
	// never the key.
	log, err := os.ReadFile(app.auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), `"event":"invite_create"`) || !strings.Contains(string(log), network.ID) {
		t.Errorf("invite creation is not audited: %s", log)
	}
	if strings.Contains(string(log), key) || strings.Contains(string(log), strings.TrimPrefix(key, "mnet_")) {
		t.Error("the audit log holds the invite key")
	}
}

// A network the server does not know is refused the way key creation
// refuses it, and nothing is stored.
func TestAdminInviteUnknownNetworkMatchesKeyCreation(t *testing.T) {
	const base = "https://control.invalid"
	app, st, _ := inviteFixture(t, base)
	for _, body := range []string{`{"network_id":"net-does-not-exist"}`, `{"network_id":""}`, `{}`} {
		got := adminPost(app, base, "/admin/api/invites", body)
		want := adminPost(app, base, "/admin/api/authkeys", body)
		if got.Code != want.Code || got.Body.String() != want.Body.String() || got.Code < 400 || got.Code >= 500 {
			t.Errorf("%s: invite answered %d %s, key creation %d %s", body, got.Code, got.Body.String(), want.Code, want.Body.String())
		}
	}
	if keys := st.Snapshot().AuthKeys; len(keys) != 0 {
		t.Fatalf("refused invites stored %d keys", len(keys))
	}
}

func TestAdminInviteNeedsAnOperatorSession(t *testing.T) {
	const base = "https://control.invalid"
	app, st, network := inviteFixture(t, base)
	body := `{"network_id":"` + network.ID + `"}`
	for name, change := range map[string]func(*http.Request){
		"no session":        func(r *http.Request) { r.Header.Del("Cookie") },
		"other site":        func(r *http.Request) { r.Header.Set("Origin", "https://attacker.invalid") },
		"opaque origin":     func(r *http.Request) { r.Header.Set("Origin", "null") },
		"cross-site fetch":  func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"form content type": func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") },
	} {
		req := httptest.NewRequest("POST", base+"/admin/api/invites", strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "mnet_admin", Value: "valid"})
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", base)
		change(req)
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		if rec.Code != 401 && rec.Code != 403 && rec.Code != 415 {
			t.Errorf("%s: invite answered %d %s", name, rec.Code, rec.Body.String())
		}
	}
	for _, method := range []string{"GET", "HEAD", "PUT", "DELETE"} {
		req := httptest.NewRequest(method, base+"/admin/api/invites", strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "mnet_admin", Value: "valid"})
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		if rec.Code != 405 {
			t.Errorf("%s invite answered %d", method, rec.Code)
		}
	}
	if keys := st.Snapshot().AuthKeys; len(keys) != 0 {
		t.Fatalf("refused requests stored %d keys", len(keys))
	}
}

// Apps and the command line refuse an invite that names a plain-http server
// on another machine. Say so when the invite is asked for, instead of
// handing out a link nobody can use.
func TestAdminInviteRefusedWhenTheServerAddressCannotBeInvitedTo(t *testing.T) {
	const base = "http://192.0.2.10:8080"
	app, st, network := inviteFixture(t, base)
	rec := adminPost(app, base, "/admin/api/invites", `{"network_id":"`+network.ID+`"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("invite from a plain-http server: %d %s", rec.Code, rec.Body.String())
	}
	var refusal netmap.APIError
	if err := json.Unmarshal(rec.Body.Bytes(), &refusal); err != nil || !strings.Contains(refusal.Error, "https") {
		t.Errorf("refusal does not say what to change: %s", rec.Body.String())
	}
	if keys := st.Snapshot().AuthKeys; len(keys) != 0 {
		t.Fatalf("refused invite stored %d keys", len(keys))
	}
	// A server on this machine is the one plain-http case clients accept.
	local, _, home := inviteFixture(t, "http://127.0.0.1:8080")
	if rec := adminPost(local, "http://127.0.0.1:8080", "/admin/api/invites", `{"network_id":"`+home.ID+`"}`); rec.Code != 200 {
		t.Fatalf("invite from a server on this machine: %d %s", rec.Code, rec.Body.String())
	}
}
