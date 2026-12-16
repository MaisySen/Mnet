package control

import (
	"encoding/json"
	"net/http"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// A map for a Multies workspace network says how long the device may rely
// on it without a newer one: a day. Other maps say nothing.
func TestWorkspaceMapsSayHowLongTheyHold(t *testing.T) {
	fake := newFakeMulties(t)
	s, st, _ := multiesServer(t, fake)
	phone := newFixtureDevice(t).enrollVia(t, s, fake, "fixture-code-0000000001", teamA)
	rec := serve(s, http.MethodGet, "/api/map", nil, nodeHeadersFor(phone.JoinResponse))
	var m map[string]any
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &m) != nil {
		t.Fatalf("map: %d %s", rec.Code, rec.Body)
	}
	if m["valid_for_s"] != float64(86400) || WorkspaceMapValidFor != 86400 {
		t.Fatalf("workspace map valid_for_s: %v", m["valid_for_s"])
	}

	network, err := st.CreateNetwork("home")
	if err != nil {
		t.Fatal(err)
	}
	key, err := st.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	member, err := st.Join(netmap.JoinRequest{Network: "home", Name: "member", PubKey: fixturePubKey(1), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	rec = serve(s, http.MethodGet, "/api/map", nil, nodeHeadersFor(*member))
	m = nil
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &m) != nil {
		t.Fatalf("map: %d %s", rec.Code, rec.Body)
	}
	if _, ok := m["valid_for_s"]; ok {
		t.Fatalf("an invite network's map carries valid_for_s: %s", rec.Body)
	}
}

// The join status route takes the device's credential in the headers the
// map route uses, and still takes it in the query from older apps.
func TestJoinStatusTakesTheCredentialInHeaders(t *testing.T) {
	s, st, _ := fileServer(t)
	waiting, err := st.Join(netmap.JoinRequest{Network: "home", Name: "waiting", PubKey: fixturePubKey(1)})
	if err != nil {
		t.Fatal(err)
	}
	ok := nodeHeadersFor(*waiting)
	if rec := serve(s, http.MethodGet, "/api/join/status", nil, ok); rec.Code != http.StatusOK {
		t.Fatalf("headers: %d %s", rec.Code, rec.Body)
	}
	if rec := serve(s, http.MethodGet, "/api/join/status", nil, map[string]string{"X-Node-ID": waiting.NodeID, "X-Node-Token": "wrong"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong header token: %d", rec.Code)
	}
	query := "/api/join/status?node_id=" + waiting.NodeID + "&token=" + waiting.NodeToken
	if rec := serve(s, http.MethodGet, query, nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("query form: %d", rec.Code)
	}
	// Headers come first: a wrong header token is not rescued by the query.
	if rec := serve(s, http.MethodGet, query, nil, map[string]string{"X-Node-ID": waiting.NodeID, "X-Node-Token": "wrong"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("headers and query: %d", rec.Code)
	}
}
