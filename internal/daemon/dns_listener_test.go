package daemon

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"fintex.au/mnet/internal/dns"
	"fintex.au/mnet/internal/netmap"
)

// On Windows the address of a new adapter cannot be listened on at once. The
// listener was tried only then, and names of devices did not work until the
// daemon was started again.
func TestDNSListenerThatDoesNotStartIsTriedAgain(t *testing.T) {
	d := testDaemon(t)
	d.cfg.ManagedIface = true
	d.dnsAgain = make(chan struct{}, 1)
	d.meshAddr = "100.64.0.2"
	d.lastMap = &netmap.Map{Version: 1, Network: netmap.Network{Name: "home"}, Self: netmap.Node{Approved: true, Name: "pc", IPv4: "100.64.0.2"}}

	oldListen, oldFirst, oldMost := listenMeshDNS, dnsRetryFirst, dnsRetryMost
	dnsRetryFirst, dnsRetryMost = time.Millisecond, 4*time.Millisecond
	var mu sync.Mutex
	var tried []string
	works := 4
	listenMeshDNS = func(addr string) (*dns.Server, error) {
		mu.Lock()
		defer mu.Unlock()
		if tried = append(tried, addr); len(tried) < works {
			return nil, errors.New("bind: The requested address is not valid in its context.")
		}
		return dns.New(addr)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var loop sync.WaitGroup
	loop.Go(func() { d.dnsLoop(ctx) })
	t.Cleanup(func() {
		cancel()
		loop.Wait()
		listenMeshDNS, dnsRetryFirst, dnsRetryMost = oldListen, oldFirst, oldMost
	})
	listening := func() bool { d.applyMu.Lock(); defer d.applyMu.Unlock(); return d.dns != nil }
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s did not happen; tried %v", what, tried)
			}
		}
	}

	d.applyMu.Lock()
	err := d.listenDNSLocked("100.64.0.2")
	d.applyMu.Unlock()
	if err == nil {
		t.Fatal("the first try works")
	}
	if got := d.Status().DNSFailure; got != "address" {
		t.Errorf("status names the trouble %q", got)
	}
	wait("the listener", listening)
	if st := d.Status(); st.DNSError != "" || st.DNSFailure != "none" {
		t.Errorf("status still says %q, %q", st.DNSFailure, st.DNSError)
	}
	mu.Lock()
	if want := slices.Repeat([]string{"100.64.0.2"}, 4); !slices.Equal(tried, want) {
		t.Errorf("tried %v, want %v", tried, want)
	}
	works = 7 // and for another address
	mu.Unlock()

	oldMove := readdressInterface
	defer func() { readdressInterface = oldMove }()
	readdressInterface = func(string, string, string, int) error { return nil }
	m := &netmap.Map{Version: 2, Network: netmap.Network{Name: "home"}, Self: netmap.Node{Approved: true, Name: "pc", IPv4: "100.64.0.5"}}
	d.mu.Lock()
	d.lastMap = m
	d.mu.Unlock()
	d.applyMap(m)
	wait("the listener on the new address", func() bool { mu.Lock(); defer mu.Unlock(); return len(tried) == 7 && tried[6] == "100.64.0.5" })
	wait("its being ready", listening)
}

func TestDNSIsNotTriedAgainWithoutNeed(t *testing.T) {
	oldListen := listenMeshDNS
	defer func() { listenMeshDNS = oldListen }()
	listenMeshDNS = func(string) (*dns.Server, error) { t.Error("tried"); return nil, errors.New("no") }
	stopped, stop := context.WithCancel(t.Context())
	stop()
	for name, c := range map[string]struct {
		ctx     context.Context
		managed bool
		addr    string
	}{"stopped": {stopped, true, "100.64.0.2"}, "a tunnel of another": {t.Context(), false, "100.64.0.2"}, "no address": {t.Context(), true, ""}} {
		d := testDaemon(t)
		d.cfg.ManagedIface, d.meshAddr = c.managed, c.addr
		if !d.retryDNS(c.ctx) {
			t.Errorf("%s: goes on", name)
		}
	}
}

func TestDNSFailureCategories(t *testing.T) {
	for detail, want := range map[string]string{
		"": "none", "odd": "other",
		"listen udp 100.64.0.1:53: bind: permission denied":                                                                            "permission",
		"listen udp 100.64.0.1:53: bind: cannot assign requested address":                                                              "address",
		"listen udp 100.64.0.1:53: bind: address already in use":                                                                       "occupied",
		"listen udp 100.64.0.1:53: bind: An attempt was made to access a socket in a way forbidden by its access permissions.":         "permission",
		"listen udp 100.64.0.1:53: bind: The requested address is not valid in its context.":                                           "address",
		"listen udp 100.64.0.1:53: bind: Only one usage of each socket address (protocol/network address/port) is normally permitted.": "occupied",
	} {
		if got := dnsFailureCategory(detail); got != want {
			t.Errorf("%q is %q, want %q", detail, got, want)
		}
	}
}
