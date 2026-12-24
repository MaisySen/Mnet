package daemon

import (
	"testing"
	"time"

	"fintex.au/mnet/internal/bind"
	"fintex.au/mnet/internal/netmap"
)

func TestHealthyRelayStillRetriesDirectCandidate(t *testing.T) {
	now := time.Now()
	key := pubKeyOf(t, 0x51)
	st := &peerTrack{node: netmap.Node{PubKey: key, Endpoints: []string{"198.18.10.3:12345"}}, onRelay: true, lastSwitch: now.Add(-time.Minute)}
	d := &Daemon{peers: map[string]*peerTrack{key: st}}
	stats := map[string]*peerStats{key: {endpoint: bind.RelayPrefix + key, handshake: now.Unix()}}
	if !d.selectPaths(stats, now) || !st.probe {
		t.Fatal("healthy relay pinned peer forever despite available direct candidate")
	}
	if !st.onRelay {
		t.Fatal("probing a direct candidate took the data off the relay")
	}
	if st.lastDirectTry != now || st.lastSwitch != now {
		t.Fatal("direct retry did not record timing")
	}
	st.probe = false
	if d.selectPaths(stats, now.Add(time.Second)) || st.probe {
		t.Fatal("relay retry is not rate limited")
	}
	if !d.selectPaths(stats, now.Add(5*time.Second)) || !st.probe || !st.onRelay {
		t.Fatal("the window did not probe again five seconds later, from the relay")
	}
	st.probe = false
	if d.selectPaths(stats, now.Add(36*time.Second)) || st.probe {
		t.Fatal("probes continued after the 30-second window")
	}
	if !d.selectPaths(stats, now.Add(91*time.Second)) || !st.probe || !st.onRelay {
		t.Fatal("relay did not retry after cooldown")
	}
}

func TestPathSelectionKeepsHealthyDirectAndRelayWithoutCandidate(t *testing.T) {
	now := time.Now()
	key := pubKeyOf(t, 0x52)
	for _, tc := range []struct {
		name, endpoint string
		candidates     []string
		wantRelay      bool
	}{
		{"direct-roaming", "198.18.10.3:54321", []string{"198.18.10.3:12345"}, false},
		{"relay-no-candidate", bind.RelayPrefix + key, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &peerTrack{node: netmap.Node{PubKey: key, Endpoints: tc.candidates}, onRelay: true}
			d := &Daemon{peers: map[string]*peerTrack{key: st}}
			changed := d.selectPaths(map[string]*peerStats{key: {endpoint: tc.endpoint, handshake: now.Unix()}}, now)
			if st.onRelay != tc.wantRelay || changed == tc.wantRelay {
				t.Fatal("incorrect healthy-path decision")
			}
			if !st.lastDirectTry.IsZero() {
				t.Fatal("unneeded probe timer changed")
			}
		})
	}
}

func TestUnderlayCandidatesExcludeOverlayAddress(t *testing.T) {
	for _, tc := range []struct {
		ip   string
		want bool
	}{
		{"100.64.0.1", false}, {"198.18.10.2", true}, {"192.168.1.2", true}, {"127.0.0.1", false}, {"169.254.1.2", false},
	} {
		if _, got := parseLocal(tc.ip); got != tc.want {
			t.Errorf("%s: %v", tc.ip, got)
		}
	}
}

func TestRelayRoamingDoesNotCountAsDirectProbeSuccess(t *testing.T) {
	now := time.Now()
	key := pubKeyOf(t, 0x53)
	st := &peerTrack{node: netmap.Node{PubKey: key, Endpoints: []string{"198.18.10.3:12345", "198.18.10.4:12345"}}}
	d := &Daemon{peers: map[string]*peerTrack{key: st}}
	stats := map[string]*peerStats{key: {endpoint: bind.RelayPrefix + key, handshake: now.Unix()}}
	// WireGuard has moved the peer to the relay, so its data stays there.
	if !d.selectPaths(stats, now) || !st.probe || !st.onRelay {
		t.Fatal("did not start authenticated direct probe from the relay")
	}
	st.probe = false
	if d.selectPaths(stats, now.Add(time.Second)) {
		t.Fatal("unbounded probe rate")
	}
	if !d.selectPaths(stats, now.Add(5*time.Second)) || !st.probe || st.cycle != 1 {
		t.Fatal("relay roaming suppressed next direct candidate")
	}
	st.probe = false
	if d.selectPaths(stats, now.Add(31*time.Second)) || st.probe || !st.onRelay {
		t.Fatal("failed direct probe window did not end on the relay")
	}
	if d.selectPaths(stats, now.Add(60*time.Second)) {
		t.Fatal("no cooldown after failed window")
	}
	// Fallen back to the relay, the peer keeps its data there while the next window probes.
	if !d.selectPaths(stats, now.Add(91*time.Second)) || !st.probe || !st.onRelay {
		t.Fatal("next bounded probe window did not open")
	}
}

// A peer on a direct path that has gone quiet is tried at its addresses in
// turn, its data with it, and goes to the relay when the window ends.
func TestAQuietDirectPathIsTriedInTurnAndThenLeftForTheRelay(t *testing.T) {
	now := time.Now()
	key := pubKeyOf(t, 0x54)
	st := &peerTrack{node: netmap.Node{PubKey: key, Endpoints: []string{"198.18.10.3:12345", "198.18.10.4:12345"}}}
	d := &Daemon{peers: map[string]*peerTrack{key: st}}
	stats := map[string]*peerStats{key: {endpoint: "198.18.10.3:12345", handshake: now.Add(-89 * time.Second).Unix()}}
	if d.selectPaths(stats, now) || st.probe || st.onRelay {
		t.Fatal("a direct path with a recent handshake was disturbed")
	}
	stats[key].handshake = now.Add(-91 * time.Second).Unix()
	if !d.selectPaths(stats, now) || !st.probe || st.onRelay || st.cycle != 0 {
		t.Fatal("the window did not open on the direct path")
	}
	st.probe = false
	if d.selectPaths(stats, now.Add(time.Second)) || st.probe {
		t.Fatal("unbounded probe rate")
	}
	for i := 1; i <= 6; i++ {
		if !d.selectPaths(stats, now.Add(time.Duration(i)*5*time.Second)) || !st.probe || st.onRelay || st.cycle != i {
			t.Fatalf("%d seconds into the window: %+v", i*5, *st)
		}
		st.probe = false
	}
	if !d.selectPaths(stats, now.Add(31*time.Second)) || !st.onRelay || st.probe {
		t.Fatal("the window did not end on the relay")
	}
	if d.selectPaths(stats, now.Add(60*time.Second)) || st.probe || !st.onRelay {
		t.Fatal("no rest after the window")
	}
}

func TestCandidatesCannotRecurseIntoMeshOrAdvertisedRoutes(t *testing.T) {
	nodes := []netmap.Node{{Routes: []string{"10.9.0.0/24"}}, {Routes: []string{"192.168.7.0/24"}}}
	got := safePeerEndpoints([]string{"10.9.0.1:1234", "100.64.0.2:1234", "192.168.7.1:1234", "198.18.10.3:1234", "192.168.1.5:1234", "hostname:1234", "malformed"}, nodes)
	if len(got) != 2 || got[0] != "198.18.10.3:1234" || got[1] != "192.168.1.5:1234" {
		t.Fatalf("unsafe recursive endpoints retained: %v", got)
	}
}
