package control

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"fintex.au/mnet/internal/netmap"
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
