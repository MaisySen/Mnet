package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/netmap"
)

// A workspace device whose control server has gone quiet keeps no peers past
// the map's valid_for_s: a person removed from the workspace must not keep
// their direct connections because the server cannot be reached. It shows
// the waiting state, never the removed one, and the next map brings the
// peers back by itself.
func TestWorkspaceMapDropsPeersWhenControlIsSilentPastItsValidity(t *testing.T) {
	d := testDaemon(t)
	d.status = "up"
	d.state.Enrollment = EnrollmentMulties
	key := pubKeyOf(t, 0x61)
	first := netmap.Map{Version: 7, WorkspaceName: "Fintex", ValidForSeconds: 1,
		Self: netmap.Node{Approved: true, IPv4: "100.64.0.1"}, Peers: []netmap.Node{{PubKey: key, IPv4: "100.64.0.2"}}}
	release := make(chan struct{})
	firstSince := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
			select {
			case firstSince <- r.URL.Query().Get("since"):
			default:
			}
			fresh := first
			fresh.Version = 7
			json.NewEncoder(w).Encode(fresh)
		default:
			// Asleep or unreachable: an answer about nothing.
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	d.cc = &controlclient.Client{Base: srv.URL}
	d.noteMap(&first)
	d.applyMap(&first)
	if len(allowedIPsOf(t, d, key)) != 1 {
		t.Fatal("fixture peer not installed")
	}
	startExpiryGuard(t, d)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); d.mapLoop(ctx) }()
	defer func() { cancel(); <-done }()

	awaitPeerRemoval(t, d, key)
	st := d.Status()
	if !st.Paused || st.Removed || st.Status == "down" {
		t.Fatalf("a map past its validity must show the waiting state: paused=%v removed=%v status=%q", st.Paused, st.Removed, st.Status)
	}
	if len(st.Peers) != 0 {
		t.Fatalf("status still lists peers of the old map: %v", st.Peers)
	}
	d.refreshPaths()
	if len(allowedIPsOf(t, d, key)) != 0 {
		t.Fatal("path refresh put back a peer of the old map")
	}

	close(release)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if len(allowedIPsOf(t, d, key)) == 1 && !d.Status().Paused {
			// The same version again counts: after a gap the device asks for the whole map.
			if since := <-firstSince; since != "0" {
				t.Fatalf("after its map ran out the device asked since=%q, not for the whole map", since)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the next map did not bring the peers back")
}

// Networks joined with an invite keep their last map while control is away,
// as before: the rule is for workspace networks.
func TestInviteNetworkKeepsItsMapWhileControlIsSilent(t *testing.T) {
	d := testDaemon(t)
	d.status = "up"
	key := pubKeyOf(t, 0x62)
	m := netmap.Map{Version: 3, ValidForSeconds: 1, Self: netmap.Node{Approved: true, IPv4: "100.64.0.1"},
		Peers: []netmap.Node{{PubKey: key, IPv4: "100.64.0.2"}}}
	d.noteMap(&m)
	d.applyMap(&m)
	startExpiryGuard(t, d)
	time.Sleep(2500 * time.Millisecond)
	if len(allowedIPsOf(t, d, key)) != 1 || d.Status().Paused {
		t.Fatal("an invite network lost its peers while control was away")
	}
}

// A workspace map that names no validity lasts a day.
func TestWorkspaceMapValidityDefaultsToADay(t *testing.T) {
	cases := []struct {
		name string
		m    netmap.Map
		e    string
		want time.Duration
	}{
		{"workspace without valid_for_s", netmap.Map{WorkspaceName: "Fintex"}, "", 24 * time.Hour},
		{"workspace network name", netmap.Map{Network: netmap.Network{WorkspaceName: "Fintex"}}, "", 24 * time.Hour},
		{"Multies device", netmap.Map{}, EnrollmentMulties, 24 * time.Hour},
		{"workspace with valid_for_s", netmap.Map{WorkspaceName: "Fintex", ValidForSeconds: 600}, "", 10 * time.Minute},
		{"invite network", netmap.Map{ValidForSeconds: 600}, "", 0},
	}
	for _, c := range cases {
		if got := mapValidity(&c.m, c.e); got != c.want {
			t.Errorf("%s: validity %v, want %v", c.name, got, c.want)
		}
	}
}

// The map's age is the longest of the clocks: setting the phone's clock back
// (a negative wall reading) never makes an old map look younger.
func TestMapAgeIgnoresAClockSetBack(t *testing.T) {
	cases := []struct {
		mono, wall, boot, want time.Duration
	}{
		{time.Hour, -48 * time.Hour, 0, time.Hour},              // clock set back two days
		{time.Hour, time.Hour, 0, time.Hour},                    // nothing changed
		{time.Hour, 30 * time.Hour, 0, 30 * time.Hour},          // clock set forward: sooner, never later
		{time.Hour, time.Hour, 25 * time.Hour, 25 * time.Hour},  // the phone slept: boot time counts it
		{time.Hour, -time.Hour, 25 * time.Hour, 25 * time.Hour}, // slept, and the clock set back
		{2 * time.Hour, time.Hour, -time.Hour, 2 * time.Hour},   // no boot clock reading
	}
	for _, c := range cases {
		if got := mapAge(c.mono, c.wall, c.boot); got != c.want {
			t.Errorf("mapAge(%v, %v, %v) = %v, want %v", c.mono, c.wall, c.boot, got, c.want)
		}
	}
}
