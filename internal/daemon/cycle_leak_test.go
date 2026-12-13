//go:build linux

package daemon

import (
	"net/http/httptest"
	"os"
	"runtime"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/relay"
)

func openDescriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("descriptor table unavailable: %v", err)
	}
	return len(entries)
}

// settled waits for goroutines and descriptors released by a Down to finish
// going away; it returns the lowest pair seen.
func settled(t *testing.T, goroutines, descriptors int) (int, int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		runtime.GC()
		g, f := runtime.NumGoroutine(), openDescriptors(t)
		if (g <= goroutines && f <= descriptors) || time.Now().After(deadline) {
			return g, f
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A long-lived daemon is brought up and down many times: every sleep, every
// `mnet down`, every network move on a phone. Each cycle must give back all
// of its goroutines, sockets and timers, or the process grows until it fails.
func TestRepeatedUpDownReleasesGoroutinesAndDescriptors(t *testing.T) {
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.CreateNetwork("cycle")
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	server, _, err := control.NewServer(store, relay.NewHub(), "http://fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()
	noPublicStun(t)
	d, err := New(Config{StateDir: t.TempDir(), LocalDNS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cycle := func(index int) {
		t.Helper()
		if err := d.SetTUN(tuntest.NewChannelTUN().TUN()); err != nil {
			t.Fatalf("cycle %d: %v", index, err)
		}
		if err := d.Up(ts.URL, network.Name, "cycler", key.Key); err != nil {
			t.Fatalf("cycle %d: %v", index, err)
		}
		// Let the loops reach the control plane and the relay connect.
		waitStatus(t, d, "cycle up", func(st *Status) bool { return st.Status == "up" && st.DNSReady })
		deadline := time.Now().Add(10 * time.Second)
		for {
			d.mu.Lock()
			connected := d.relay != nil
			d.mu.Unlock()
			if connected || time.Now().After(deadline) {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		_ = d.Status()
		d.Down()
		d.mu.Lock()
		d.relay = nil
		d.mu.Unlock()
		// The control client keeps idle HTTP connections between cycles. The
		// server's side is left alone: closing it would end a leaked relay
		// socket for the daemon and hide the leak.
		(&controlclient.Client{}).ResetConnections()
	}
	// The baseline is taken before the first cycle, not after a warm-up: a
	// second relay connection for one key replaces the first at the server,
	// so a socket leaked by every Down never exceeds one and a warmed-up
	// baseline would already contain it.
	goroutines, descriptors := runtime.NumGoroutine(), openDescriptors(t)
	// The control plane admits a burst of twenty joins from one address.
	const cycles = 16
	for i := 0; i < cycles; i++ {
		cycle(i)
	}
	afterGoroutines, afterDescriptors := settled(t, goroutines, descriptors)
	// settled waits for the baseline to return, so one goroutine or one
	// descriptor that never comes back is a failure, not noise.
	if afterGoroutines > goroutines || afterDescriptors > descriptors {
		buf := make([]byte, 1<<20)
		t.Fatalf("%d Up/Down cycles: goroutines %d -> %d, descriptors %d -> %d\n%s", cycles, goroutines, afterGoroutines, descriptors, afterDescriptors, buf[:runtime.Stack(buf, true)])
	}
	t.Logf("%d Up/Down cycles: goroutines %d -> %d, descriptors %d -> %d", cycles, goroutines, afterGoroutines, descriptors, afterDescriptors)
}
