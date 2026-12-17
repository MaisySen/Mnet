package control

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

// goldenInviteNetwork is an invite network of three devices with fixed values.
func goldenInviteNetwork(t *testing.T) (*Server, *Store) {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	expiry := time.Date(2126, 11, 1, 8, 0, 0, 0, time.UTC)
	st.data.Networks["net-1"] = &netmap.Network{ID: "net-1", Name: "home", CreatedAt: at}
	for i, name := range []string{"laptop", "phone", "server"} {
		id := "node-" + name
		st.data.Nodes[id] = &netmap.Node{ID: id, NetworkID: "net-1", Name: name, PubKey: "key-" + name, IPv4: "100.64.0." + string(rune('1'+i)),
			Endpoints: []string{"192.0.2." + string(rune('1'+i)) + ":41641"}, Approved: true, CreatedAt: at, LastSeen: at, KeyExpiry: &expiry}
		st.data.NodeTokens[id] = "token-" + name
	}
	st.data.Nodes["node-server"].Routes = []string{"192.168.7.0/24"}
	st.data.ApprovedRoutes = map[string][]string{"node-server": {"192.168.7.0/24"}}
	s, _, err := NewServer(st, relay.NewHub(), "https://control.test", "fixture-admin")
	if err != nil {
		t.Fatal(err)
	}
	return s, st
}

var changingTimes = regexp.MustCompile(`"(generated|last_seen)":"[^"]*"`)

// A network that is not a workspace's is answered byte for byte as before
// device permissions existed. The golden file was written by that build.
func TestInviteNetworkMapIsUnchanged(t *testing.T) {
	for _, caps := range []string{"", "access1"} {
		s, st := goldenInviteNetwork(t)
		rec := serve(s, http.MethodGet, "/api/map", nil, map[string]string{"X-Node-ID": "node-laptop", "X-Node-Token": "token-laptop", "X-Mnet-Caps": caps})
		if rec.Code != http.StatusOK {
			t.Fatalf("map: %d %s", rec.Code, rec.Body)
		}
		got := changingTimes.ReplaceAllString(rec.Body.String(), `"$1":"-"`)
		stored, err := json.Marshal(st.data.Nodes["node-server"])
		if err != nil {
			t.Fatal(err)
		}
		got += string(stored) + "\n"
		golden := filepath.Join("testdata", "invite-map.golden")
		if os.Getenv("MNET_WRITE_GOLDEN") == "1" {
			os.MkdirAll("testdata", 0o755)
			if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if clean := regexp.MustCompile(`\r\n`).ReplaceAllString(string(want), "\n"); got != clean {
			t.Fatalf("an invite network's map changed\n got %s\nwant %s", got, clean)
		}
		if v := st.Version(); v != 0 {
			t.Fatalf("asking for a map changed an invite network's version to %d", v)
		}
	}
}
