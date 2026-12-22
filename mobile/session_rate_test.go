package mobile

import (
	"net"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/session"
)

func TestPicturesAreLimitedOnlyWhileTheViewerIsRelayed(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	viewer := daemon.PeerStatus{IPv4: "100.64.0.9", Endpoint: "relay:key", Relay: true}
	other := daemon.PeerStatus{IPv4: "100.64.0.8", Endpoint: "192.0.2.1:51820"}
	asked := 0
	rate := screenRateFor(&net.TCPAddr{IP: net.ParseIP("100.64.0.9"), Port: 4000}, func() []daemon.PeerStatus {
		asked++
		return []daemon.PeerStatus{other, viewer}
	}, func() time.Time { return now })
	want := func(when string, w int) {
		t.Helper()
		if got := rate(); got != w {
			t.Fatalf("%s: rate %d, want %d", when, got, w)
		}
	}
	want("relayed", session.RelayedScreenBytesPerSecond)
	viewer.Relay, viewer.Endpoint = false, "192.0.2.7:51820"
	want("within the check interval", session.RelayedScreenBytesPerSecond)
	if asked != 1 {
		t.Fatalf("asked for the path %d times within one interval", asked)
	}
	now = now.Add(session.PathCheckEvery)
	want("direct", 0)
	viewer.Endpoint = ""
	now = now.Add(session.PathCheckEvery)
	want("path unknown", session.RelayedScreenBytesPerSecond)
	viewer.IPv4 = "100.64.0.77"
	now = now.Add(session.PathCheckEvery)
	want("viewer not in the map", session.RelayedScreenBytesPerSecond)
}
