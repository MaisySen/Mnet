package control

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

// A failed state write is a server fault. Device routes must report it as
// one without echoing the operator's state path (or any other filesystem
// detail) to a caller that needs no approval to reach them.
func TestDeviceRoutesHidePersistenceFailureDetail(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.CreateNetwork("home"); err != nil {
		t.Fatal(err)
	}
	joined, err := st.Join(netmap.JoinRequest{Network: "home", Name: "known", PubKey: base64.StdEncoding.EncodeToString(make([]byte, 32))})
	if err != nil {
		t.Fatal(err)
	}
	// Only an approved device may report endpoints.
	if err := st.ApproveNode(joined.NodeID); err != nil {
		t.Fatal(err)
	}
	s, _, err := NewServer(st, nil, "https://control.example.test", "pw")
	if err != nil {
		t.Fatal(err)
	}
	s.auditPath = ""
	// An existing regular file cannot also become the parent directory.
	st.path = filepath.Join(st.path, "not-a-directory", "state.json")

	pk := make([]byte, 32)
	pk[0] = 1
	join := httptest.NewRequest("POST", "/api/join", strings.NewReader(`{"network":"home","name":"second","pubkey":"`+base64.StdEncoding.EncodeToString(pk)+`"}`))
	endpoints := httptest.NewRequest("POST", "/api/endpoints", strings.NewReader(`{"endpoints":["192.0.2.1:12345"]}`))
	endpoints.Header.Set("X-Node-ID", joined.NodeID)
	endpoints.Header.Set("X-Node-Token", joined.NodeToken)
	for name, request := range map[string]*http.Request{"join": join, "endpoints": endpoints} {
		request.Header.Set("Content-Type", "application/json")
		r := httptest.NewRecorder()
		s.Handler().ServeHTTP(r, request)
		if r.Code != 500 {
			t.Errorf("%s: failed save reported as %d", name, r.Code)
		}
		if body := r.Body.String(); strings.Contains(body, dir) || strings.Contains(body, "not-a-directory") || strings.Contains(body, "mkdir") {
			t.Errorf("%s: filesystem detail disclosed: %s", name, body)
		}
	}
}

// The dashboard reads a 4xx from an admin route as "rejected, nothing to
// inspect" and a 5xx as "outcome unknown". A change that could not be
// written to disk is a server fault, and its cause names the operator's
// state path, so it must be a generic 500 with the store left unchanged.
func TestAdminRoutesReportFailedSaveAsServerFault(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	network, err := st.CreateNetwork("home")
	if err != nil {
		t.Fatal(err)
	}
	key, err := st.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := st.Join(netmap.JoinRequest{Network: "home", Name: "waiting", PubKey: base64.StdEncoding.EncodeToString(make([]byte, 32))})
	if err != nil {
		t.Fatal(err)
	}
	pk := make([]byte, 32)
	pk[0] = 1
	member, err := st.Join(netmap.JoinRequest{Network: "home", Name: "member", PubKey: base64.StdEncoding.EncodeToString(pk), AuthKey: key.Key, Routes: []string{"10.9.0.0/24"}})
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := NewServer(st, relay.NewHub(), "https://control.example.test", "pw")
	if err != nil {
		t.Fatal(err)
	}
	s.auditPath = ""
	s.sessions["fixture"] = time.Now().Add(time.Minute)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "mnet_admin", Value: "fixture"})
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	before, err := json.Marshal(st.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	// An existing regular file cannot also become the parent directory.
	good := st.path
	st.path = filepath.Join(st.path, "not-a-directory", "state.json")
	for _, c := range []struct{ name, method, path, body string }{
		{"create network", "POST", "/admin/api/networks", `{"name":"second"}`},
		{"create auth key", "POST", "/admin/api/authkeys", `{"network_id":"` + network.ID + `","note":"n"}`},
		{"delete auth key", "POST", "/admin/api/authkeys/delete", `{"id":"` + key.ID + `"}`},
		{"approve", "POST", "/admin/api/nodes/approve", `{"node_id":"` + waiting.NodeID + `"}`},
		{"deny", "POST", "/admin/api/nodes/deny", `{"node_id":"` + waiting.NodeID + `"}`},
		{"remove", "POST", "/admin/api/nodes/delete", `{"node_id":"` + member.NodeID + `"}`},
		{"expire", "POST", "/admin/api/nodes/expire", `{"node_id":"` + member.NodeID + `"}`},
		{"approve route", "POST", "/admin/api/nodes/routes", `{"node_id":"` + member.NodeID + `","route":"10.9.0.0/24","approve":true}`},
		{"save policy", "PUT", "/admin/api/acl", `{"network_id":"` + network.ID + `","rules":[{"src":"*","dst":"*"}]}`},
		{"save sign-in rule", "PUT", "/admin/api/networks/sso", `{"network_id":"` + network.ID + `","allowed_email_domains":["example.test"],"allowed_subjects":[]}`},
		{"grant membership", "POST", "/admin/api/memberships", `{"network_id":"` + network.ID + `","issuer":"https://issuer.example.test","subject":"s","allow":true}`},
	} {
		w := call(c.method, c.path, c.body)
		if w.Code != http.StatusInternalServerError {
			t.Errorf("%s: failed save reported as %d %s", c.name, w.Code, w.Body)
		}
		if body := w.Body.String(); strings.Contains(body, dir) || strings.Contains(body, "not-a-directory") || strings.Contains(body, "mkdir") || strings.Contains(body, "state.json") {
			t.Errorf("%s: filesystem detail disclosed: %s", c.name, body)
		}
		var answer netmap.APIError
		if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil || answer.Error == "" {
			t.Errorf("%s: no readable reason: %s", c.name, w.Body)
		}
	}
	after, err := json.Marshal(st.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("a failed save changed the live store\nbefore %s\nafter  %s", before, after)
	}
	// Requests the store refuses for their own content stay client errors.
	st.path = good
	for _, c := range []struct {
		name, method, path, body string
		want                     int
	}{
		{"invalid network name", "POST", "/admin/api/networks", `{"name":"Not Valid"}`, 400},
		{"duplicate network", "POST", "/admin/api/networks", `{"name":"home"}`, 400},
		{"key for unknown network", "POST", "/admin/api/authkeys", `{"network_id":"net-missing"}`, 400},
		{"unknown key", "POST", "/admin/api/authkeys/delete", `{"id":"key-missing"}`, 404},
		{"unknown device approve", "POST", "/admin/api/nodes/approve", `{"node_id":"node-missing"}`, 404},
		{"unknown device remove", "POST", "/admin/api/nodes/delete", `{"node_id":"node-missing"}`, 404},
		{"unknown device expire", "POST", "/admin/api/nodes/expire", `{"node_id":"node-missing"}`, 404},
		{"unknown device route", "POST", "/admin/api/nodes/routes", `{"node_id":"node-missing","route":"10.9.0.0/24","approve":true}`, 404},
		{"route the device does not offer", "POST", "/admin/api/nodes/routes", `{"node_id":"` + member.NodeID + `","route":"10.8.0.0/24","approve":true}`, 400},
		{"policy for unknown network", "PUT", "/admin/api/acl", `{"network_id":"net-missing","rules":[]}`, 404},
		{"sign-in rule for unknown network", "PUT", "/admin/api/networks/sso", `{"network_id":"net-missing","allowed_email_domains":[],"allowed_subjects":[]}`, 404},
		{"sign-in rule with a wildcard", "PUT", "/admin/api/networks/sso", `{"network_id":"` + network.ID + `","allowed_email_domains":["*.example.test"],"allowed_subjects":[]}`, 400},
		{"policy naming unknown device", "PUT", "/admin/api/acl", `{"network_id":"` + network.ID + `","rules":[{"src":"nobody","dst":"*"}]}`, 400},
	} {
		if w := call(c.method, c.path, c.body); w.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, w.Code, w.Body, c.want)
		}
	}
}
