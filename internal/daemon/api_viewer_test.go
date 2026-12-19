package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/netmap"
)

// localAPIHandler is the local API with only the full capability.
func (d *Daemon) localAPIHandler(token string) http.Handler {
	return d.localAPIHandlerFor(token, nil)
}

// A program in the person's session holds only the read-only capability. It
// reads status and the session peers, and nothing else in the local API
// answers it: not the routes that change the device, not a route added
// later, not a spelling of a path that the router would clean into another.
func TestViewerTokenOnlyReads(t *testing.T) {
	const full, viewer = "fixture-full-capability", "fixture-viewer-capability"
	const approval = "https://control.example/approve/fixture-device-token"
	d := testDaemon(t)
	d.mu.Lock()
	d.status = "up"
	d.approvalURL = approval
	d.lastMap = &netmap.Map{Network: netmap.Network{Name: "fixture"}, Self: netmap.Node{Name: "this", Approved: true}, Peers: []netmap.Node{{Name: "peer", IPv4: "100.64.0.2", PubKey: pubKeyOf(t, 2), Approved: true}}}
	d.mu.Unlock()
	d.testLocalUpScheduled = func() { t.Error("a viewer request started the device") }
	handler := d.localAPIHandlerFor(full, func() string { return viewer })
	call := func(method, target, token, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, target, strings.NewReader(body))
		request.Header.Set(localapi.TokenHeader, token)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	got := call(http.MethodGet, "http://mnetd/localapi/status", viewer, "")
	if got.Code != http.StatusOK {
		t.Fatalf("viewer status: HTTP %d", got.Code)
	}
	var st Status
	if err := json.NewDecoder(got.Body).Decode(&st); err != nil || st.Status != "up" || len(st.Peers) != 1 {
		t.Fatalf("viewer status: %+v %v", st, err)
	}
	// The approval link can carry the device's enrollment token: whoever
	// opens it may approve this device as themselves. It is not for every
	// program in every session.
	if st.ApprovalURL != "" || !st.ApprovalHidden || strings.Contains(got.Body.String(), "fixture-device-token") {
		t.Fatal("viewer status shows the approval link, or does not say it left it out")
	}
	if got := call(http.MethodGet, "http://mnetd/localapi/status?verbose=1", viewer, ""); got.Code != http.StatusOK {
		t.Fatalf("viewer status with a query: HTTP %d", got.Code)
	}
	got = call(http.MethodGet, "http://mnetd/localapi/session-peers", viewer, "")
	var peers []SessionPeer
	if got.Code != http.StatusOK || json.NewDecoder(got.Body).Decode(&peers) != nil || len(peers) != 1 || peers[0].Name != "peer" {
		t.Fatalf("viewer session peers: HTTP %d %v", got.Code, peers)
	}

	for _, tc := range [][3]string{
		{http.MethodPost, "/localapi/up", `{"server":"https://control.example"}`},
		{http.MethodPost, "/localapi/down", ""},
		{http.MethodPost, "/localapi/leave", ""},
		{http.MethodGet, "/localapi/up", ""},
		{http.MethodGet, "/localapi/down", ""},
		{http.MethodGet, "/localapi/leave", ""},
		{http.MethodHead, "/localapi/status", ""},
		{http.MethodPost, "/localapi/status", ""},
		{http.MethodPost, "/localapi/session-peers", ""},
		{http.MethodDelete, "/localapi/session-peers", ""},
		{http.MethodGet, "/localapi/not-a-route", ""},
		{http.MethodGet, "/localapi/status/", ""},
		{http.MethodGet, "/localapi/status/../down", ""},
		{http.MethodPost, "/localapi/status/../down", ""},
		{http.MethodGet, "//localapi/status", ""},
		{http.MethodGet, "/localapi/%73tatus", ""},
	} {
		got := call(tc[0], "http://mnetd"+tc[1], viewer, tc[2])
		if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "this needs an administrator: run the command elevated") {
			t.Errorf("viewer %s %s: HTTP %d %q", tc[0], tc[1], got.Code, got.Body.String())
		}
	}
	if st := d.Status(); st.Status != "up" || st.ApprovalURL != approval {
		t.Fatalf("a refused viewer request changed the device: %+v", st)
	}

	// The full capability keeps everything, the approval link included.
	got = call(http.MethodGet, "http://mnetd/localapi/status", full, "")
	st = Status{}
	if got.Code != http.StatusOK || json.NewDecoder(got.Body).Decode(&st) != nil || st.ApprovalURL != approval || st.ApprovalHidden {
		t.Fatalf("full status: HTTP %d %+v", got.Code, st)
	}
	// Nothing to hide: the viewer status does not claim a hidden link.
	d.mu.Lock()
	d.approvalURL = ""
	d.mu.Unlock()
	got = call(http.MethodGet, "http://mnetd/localapi/status", viewer, "")
	st = Status{}
	if got.Code != http.StatusOK || json.NewDecoder(got.Body).Decode(&st) != nil || st.ApprovalHidden {
		t.Fatalf("viewer status without an approval link: HTTP %d %+v", got.Code, st)
	}
	if got := call(http.MethodPost, "http://mnetd/localapi/up", full, "not json"); got.Code != http.StatusBadRequest {
		t.Fatalf("full capability did not reach the up handler: HTTP %d", got.Code)
	}
	if got := call(http.MethodGet, "http://mnetd/localapi/status", "", ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("no capability: HTTP %d", got.Code)
	}
	// The single-capability handler used elsewhere has no viewer scope.
	only := d.localAPIHandler(full)
	request := httptest.NewRequest(http.MethodGet, "http://mnetd/localapi/status", nil)
	request.Header.Set(localapi.TokenHeader, viewer)
	recorder := httptest.NewRecorder()
	only.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("viewer capability accepted by a handler without one: HTTP %d", recorder.Code)
	}
}
