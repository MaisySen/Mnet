package daemon

import (
	"encoding/base64"
	"net"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/device"
)

func noiseKey(t *testing.T, pub string) device.NoisePublicKey {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(pub)
	if err != nil || len(raw) != 32 {
		t.Fatalf("bad key %q", pub)
	}
	var key device.NoisePublicKey
	copy(key[:], raw)
	return key
}

// The bind of a device from before (0.11.0) passes every copy of an
// initiation to WireGuard. So the copies of one probe leave a moment apart:
// by the time the next copy arrives, the first has been taken and the next
// is refused as a replay.
func TestTheCopiesOfAProbeLeaveAMomentApart(t *testing.T) {
	a, b := newRelayNode(t, "100.64.0.1"), newRelayNode(t, "100.64.0.2")
	joinByRelay(a, b)
	var listeners []*net.UDPConn
	var to []string
	for i := 0; i < 4; i++ {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		listeners = append(listeners, c)
		to = append(to, c.LocalAddr().String())
	}
	meet(a, b, deadAddress(t), deadAddress(t))
	arrived := make(chan time.Time, len(listeners))
	for _, c := range listeners {
		go func(c *net.UDPConn) {
			buf := make([]byte, 256)
			c.SetReadDeadline(time.Now().Add(3 * time.Second))
			if _, err := c.Read(buf); err == nil {
				arrived <- time.Now()
			}
		}(c)
	}
	a.d.deviceMu.RLock()
	a.d.probeDirect(directProbe{key: noiseKey(t, b.pub), to: to})
	a.d.deviceMu.RUnlock()
	var times []time.Time
	for range listeners {
		select {
		case at := <-arrived:
			times = append(times, at)
		case <-time.After(3 * time.Second):
			t.Fatalf("%d of %d copies arrived", len(times), len(listeners))
		}
	}
	sortTimes(times)
	for i := 1; i < len(times); i++ {
		if gap := times[i].Sub(times[i-1]); gap < probeSpacing*3/4 {
			t.Fatalf("copies %d and %d arrived %v apart", i-1, i, gap)
		}
	}
}

func sortTimes(times []time.Time) {
	for i := 1; i < len(times); i++ {
		for j := i; j > 0 && times[j].Before(times[j-1]); j-- {
			times[j], times[j-1] = times[j-1], times[j]
		}
	}
}
