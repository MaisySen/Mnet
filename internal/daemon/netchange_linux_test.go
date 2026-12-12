//go:build linux

package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/controlclient"
)

// The kernel feed end to end: a real interface gets a real address, and
// the watcher reports it; the address goes away, and it reports that. It
// runs in a network namespace of its own, so the address is not seen by
// the daemons of tests that run at the same time.
func TestLinuxWatcherReportsARealAddressChange(t *testing.T) {
	if os.Getenv("MNET_NETWATCH_NAMESPACE") == "1" {
		watchARealAddressChange(t)
		return
	}
	if os.Geteuid() != 0 {
		t.Skip("needs root to create a network namespace")
	}
	ip, err := exec.LookPath("ip")
	if err != nil {
		t.Skip("needs the ip command")
	}
	namespace := fmt.Sprintf("mnetnw%d", os.Getpid())
	if out, err := exec.Command(ip, "netns", "add", namespace).CombinedOutput(); err != nil {
		t.Skipf("cannot create a network namespace here: %v: %s", err, out)
	}
	defer exec.Command(ip, "netns", "del", namespace).Run()
	child := exec.Command(ip, "netns", "exec", namespace, os.Args[0], "-test.run=^TestLinuxWatcherReportsARealAddressChange$", "-test.v")
	child.Env = append(os.Environ(), "MNET_NETWATCH_NAMESPACE=1")
	out, err := child.CombinedOutput()
	if err != nil {
		t.Fatalf("in the namespace: %v\n%s", err, out)
	}
	if strings.Contains(string(out), "--- SKIP") {
		t.Skipf("in the namespace:\n%s", out)
	}
}

func watchARealAddressChange(t *testing.T) {
	ip, err := exec.LookPath("ip")
	if err != nil {
		t.Skip("needs the ip command")
	}
	const name, address = "mnetnw0", "10.213.77.1"
	device, err := tun.CreateTUN(name, 1280)
	if err != nil {
		t.Skipf("cannot create a tunnel interface here: %v", err)
	}
	defer device.Close()
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(ip, args...).CombinedOutput(); err != nil {
			t.Fatalf("ip %v: %v: %s", args, err, out)
		}
	}
	listed := func() bool {
		addresses, err := underlayAddresses("")
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(addresses, name+" "+address)
	}
	run("link", "set", name, "up")

	var signals atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	watch := &addressWatch{read: func() ([]string, error) { return underlayAddresses("") }}
	go func() {
		defer close(done)
		watchNetwork(ctx, watch, func() { signals.Add(1) })
	}()
	// Let the watcher take its first look before anything changes.
	deadline := time.Now().Add(5 * time.Second)
	for !watch.listed() {
		if time.Now().After(deadline) {
			t.Fatal("the watcher never looked at the addresses")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	quiet := signals.Load()

	run("addr", "add", address+"/24", "dev", name)
	if !listed() {
		t.Skip("the new address is not listed on this system")
	}
	reaches(t, "a signal for the new address", func() bool { return signals.Load() > quiet })
	seen := signals.Load()
	run("addr", "del", address+"/24", "dev", name)
	reaches(t, "a signal for the removed address", func() bool { return signals.Load() > seen })

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the watcher did not end with its context")
	}
}

// Every start adds the change feed, its platform source and, per change, a
// canceled poll, a closed relay and a helper goroutine per interrupted
// call. Down gives all of it back, also in the middle of a settle window.
func TestDownAfterNetworkChangesLeavesNoGoroutineOrDescriptorBehind(t *testing.T) {
	control := newRoamControl(t)
	noPublicStun(t)
	d, err := New(Config{StateDir: t.TempDir(), LocalDNS: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.netSettle = 20 * time.Millisecond // the platform source stays the real one
	cycle := func(index int) {
		t.Helper()
		polls, relays := control.polls.Load(), control.relays.Load()
		if err := d.SetTUN(tuntest.NewChannelTUN().TUN()); err != nil {
			t.Fatalf("cycle %d: %v", index, err)
		}
		if err := d.Up(control.URL, "fixture", "node", ""); err != nil {
			t.Fatalf("cycle %d: %v", index, err)
		}
		reaches(t, "the long poll and relay of this start", func() bool { return control.polls.Load() == polls+1 && control.relays.Load() == relays+1 })
		for change := int32(1); change <= 3; change++ {
			d.NetworkChanged()
			reaches(t, "the recovery", func() bool {
				return control.polls.Load() >= polls+1+change && control.relays.Load() >= relays+1+change
			})
		}
		// One more sign of change, and Down before it has settled.
		d.NetworkChanged()
		d.Down()
		d.mu.Lock()
		d.relay = nil
		d.mu.Unlock()
		(&controlclient.Client{}).ResetConnections()
	}
	goroutines, descriptors := runtime.NumGoroutine(), openDescriptors(t)
	const cycles = 6
	for i := 0; i < cycles; i++ {
		cycle(i)
	}
	afterGoroutines, afterDescriptors := settled(t, goroutines, descriptors)
	if afterGoroutines > goroutines || afterDescriptors > descriptors {
		buf := make([]byte, 1<<20)
		t.Fatalf("%d cycles: goroutines %d -> %d, descriptors %d -> %d\n%s", cycles, goroutines, afterGoroutines, descriptors, afterDescriptors, buf[:runtime.Stack(buf, true)])
	}
	t.Logf("%d cycles: goroutines %d -> %d, descriptors %d -> %d", cycles, goroutines, afterGoroutines, descriptors, afterDescriptors)
}
