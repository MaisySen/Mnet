//go:build linux || darwin

package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/netmap"
)

// descriptorStarvedTUN forbids new descriptors from the moment the device is
// built around it, so the WireGuard socket cannot open and device Up fails.
type descriptorStarvedTUN struct {
	tun.Device
	starve func()
	closes atomic.Int32
}

func (t *descriptorStarvedTUN) MTU() (int, error) { t.starve(); return t.Device.MTU() }
func (t *descriptorStarvedTUN) Close() error      { t.closes.Add(1); return t.Device.Close() }

// A device that was created but could not be configured or brought up was
// closed and then left installed: status "down" still carried a dead device,
// its tunnel-local DNS and their diagnostics until some later Down or Up.
func TestFailedDeviceStartLeavesNoDeviceBehind(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/join":
			json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "node", NodeToken: "fixture", Approved: true})
		case "/api/map":
			json.NewEncoder(w).Encode(netmap.Map{Version: 1, Network: netmap.Network{Name: "fixture"}, Self: netmap.Node{Approved: true, Name: "phone", IPv4: "100.64.0.7"}})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	noPublicStun(t)
	d, err := New(Config{StateDir: t.TempDir(), LocalDNS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		t.Skipf("descriptor limit unavailable: %v", err)
	}
	restore := func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
			t.Fatal(err)
		}
	}
	defer restore()
	starved := &descriptorStarvedTUN{Device: tuntest.NewChannelTUN().TUN()}
	starved.starve = func() {
		none := syscall.Rlimit{Cur: 0, Max: limit.Max}
		if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &none); err != nil {
			t.Error(err)
		}
	}
	if err := d.SetTUN(starved); err != nil {
		t.Fatal(err)
	}
	err = d.Up(server.URL, "fixture", "phone", "")
	restore()
	// The tunnel's own up event can bring the device up first, in which case
	// the listen port configuration is the step that cannot open the socket.
	if err == nil || (!strings.Contains(err.Error(), "device up") && !strings.Contains(err.Error(), "configure device")) {
		t.Fatalf("device start was expected to fail after creation: %v", err)
	}
	if starved.closes.Load() != 1 {
		t.Fatalf("failed start closed its tunnel %d times", starved.closes.Load())
	}
	d.deviceMu.RLock()
	device, tunnel, socket := d.dev, d.tun, d.bind
	d.deviceMu.RUnlock()
	if device != nil || tunnel != nil || socket != nil || d.localDNS != nil {
		t.Fatalf("failed start left device=%v tun=%v bind=%v localDNS=%v installed", device != nil, tunnel != nil, socket != nil, d.localDNS != nil)
	}
	if st := d.Status(); st.Status != "down" || st.DNSPackets != nil || st.Interface != "" {
		t.Fatalf("status after failed start: %+v", st)
	}

	// The next start owns a fresh tunnel and comes up normally.
	next := &closeCountingTUN{Device: tuntest.NewChannelTUN().TUN()}
	if err := d.SetTUN(next); err != nil {
		t.Fatal(err)
	}
	if err := d.Up("", "", "", ""); err != nil {
		t.Fatalf("start after a failed device start: %v", err)
	}
	if st := d.Status(); st.Status != "up" || st.IPv4 != "100.64.0.7" {
		t.Fatalf("status after recovery: %+v", st)
	}
	d.Down()
	if next.closes.Load() != 1 || starved.closes.Load() != 1 {
		t.Fatalf("tunnel closes after Down: recovered=%d failed=%d", next.closes.Load(), starved.closes.Load())
	}
}

type closeCountingTUN struct {
	tun.Device
	closes atomic.Int32
}

func (t *closeCountingTUN) Close() error { t.closes.Add(1); return t.Device.Close() }
