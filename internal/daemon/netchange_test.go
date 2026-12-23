package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/netmap"
)

// scriptedAddresses is an address source that returns one prepared answer
// per look.
type scriptedAddresses struct {
	mu      sync.Mutex
	answers [][]string // nil: the look fails
	looks   int
}

func (s *scriptedAddresses) read() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.looks
	s.looks++
	if i >= len(s.answers) {
		i = len(s.answers) - 1
	}
	if s.answers[i] == nil {
		return nil, errors.New("address list refused")
	}
	return append([]string(nil), s.answers[i]...), nil
}

func (s *scriptedAddresses) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.looks
}

// The portable source reports a change exactly when the set of addresses
// differs from the one before: not for the first look, not for the same
// addresses in another order, not for a look that failed.
func TestAddressWatchReportsExactlyWhenTheAddressSetChanges(t *testing.T) {
	wifi, cell, lan := "wlan0 192.168.1.20", "rmnet0 10.44.0.7", "eth0 192.168.1.21"
	steps := []struct {
		addresses []string
		want      bool
		why       string
	}{
		{[]string{wifi}, false, "the first look has nothing to differ from"},
		{[]string{wifi}, false, "nothing changed"},
		{[]string{wifi, lan}, true, "an address appeared"},
		{[]string{lan, wifi}, false, "the same set in another order"},
		{[]string{lan, wifi, wifi}, false, "the same set listed twice"},
		{nil, false, "a look that failed says nothing"},
		{[]string{wifi, lan}, false, "the set from before the failed look"},
		{[]string{lan}, true, "an address went away"},
		{[]string{cell}, true, "one address replaced another"},
		{[]string{}, true, "every address went away"},
		{[]string{}, false, "still none"},
		{[]string{cell}, true, "an address came back"},
	}
	source := &scriptedAddresses{}
	for _, step := range steps {
		source.answers = append(source.answers, step.addresses)
	}
	watch := &addressWatch{read: source.read}
	for i, step := range steps {
		if got := watch.changed(); got != step.want {
			t.Errorf("look %d (%s): changed = %v, want %v", i, step.why, got, step.want)
		}
	}
}

// After a recovery the addresses of that moment are the baseline: the
// watch's next look must not report the change the daemon just handled.
func TestAddressWatchDoesNotReportAChangeAlreadyRecoveredFrom(t *testing.T) {
	source := &scriptedAddresses{answers: [][]string{{"wlan0 192.168.1.20"}, {"rmnet0 10.44.0.7"}, {"rmnet0 10.44.0.7"}, {"wlan0 192.168.1.20"}}}
	watch := &addressWatch{read: source.read}
	watch.rebase()
	watch.rebase() // the phone app reported the move and the daemon recovered
	if watch.changed() {
		t.Fatal("a change the daemon had recovered from was reported again")
	}
	if !watch.changed() {
		t.Fatal("the next real change was not reported")
	}
}

func TestAddressPollerSignalsEachChangeAndEndsWithItsContext(t *testing.T) {
	home, office := []string{"en0 192.168.1.20"}, []string{"en0 10.20.0.9"}
	source := &scriptedAddresses{answers: [][]string{home, home, office, office, nil, office, home, home}}
	var signals atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		pollAddresses(ctx, time.Millisecond, &addressWatch{read: source.read}, func() { signals.Add(1) })
	}()
	deadline := time.Now().Add(5 * time.Second)
	for source.count() < len(source.answers)+5 {
		if time.Now().After(deadline) {
			t.Fatalf("the poller looked %d times", source.count())
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the poller did not end with its context")
	}
	if signals.Load() != 2 {
		t.Fatalf("%d signals for 2 changes of the address set", signals.Load())
	}
}

// A system that never lists its addresses is not polled for ever.
func TestAddressPollerGivesUpWhereAddressesCannotBeListed(t *testing.T) {
	source := &scriptedAddresses{answers: [][]string{nil}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		pollAddresses(context.Background(), time.Millisecond, &addressWatch{read: source.read}, func() { t.Error("signal without an address list") })
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the poller kept looking at a list it cannot read")
	}
	if looks := source.count(); looks < 2 || looks > 10 {
		t.Fatalf("the poller looked %d times before giving up", looks)
	}
}

func TestUnderlayAddressesLeaveOutLoopbackLinkLocalAndTheMeshAddress(t *testing.T) {
	addresses, err := underlayAddresses("")
	if err != nil {
		t.Skipf("this system does not list its addresses: %v", err)
	}
	for _, entry := range addresses {
		for _, bad := range []string{" 127.", " ::1", " fe80:", " 169.254."} {
			if len(entry) > 0 && containsAt(entry, bad) {
				t.Errorf("underlay address list holds %q", entry)
			}
		}
	}
	if len(addresses) == 0 {
		return
	}
	// Whatever the first address is, naming it as the mesh address removes it.
	first := addresses[0]
	ip := first[lastSpace(first)+1:]
	without, err := underlayAddresses(ip)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range without {
		if entry[lastSpace(entry)+1:] == ip {
			t.Fatalf("the mesh address %s is listed as an underlay address", ip)
		}
	}
}

func lastSpace(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == ' ' {
			return i
		}
	}
	return -1
}

func containsAt(s, part string) bool {
	for i := 0; i+len(part) <= len(s); i++ {
		if s[i:i+len(part)] == part {
			return true
		}
	}
	return false
}

// roamControl is a control plane whose long polls and relay connections
// never answer by themselves, as on a path that went silent. It counts what
// the daemon opens and what the daemon gives up.
type roamControl struct {
	*httptest.Server
	polls        atomic.Int32 // long polls received
	asked        atomic.Int32 // of these, the ones that want an answer at once
	pollsDropped atomic.Int32 // long polls the daemon canceled
	relays       atomic.Int32 // relay connections accepted
	relaysClosed atomic.Int32 // relay connections the daemon closed
	reports      atomic.Int32 // endpoint reports received
	stop         chan struct{}
}

func newRoamControl(t *testing.T) *roamControl {
	t.Helper()
	c := &roamControl{stop: make(chan struct{})}
	upgrader := websocket.Upgrader{}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/join":
			json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "node", NodeToken: "fixture", Approved: true})
		case "/api/map":
			if r.URL.Query().Get("since") == "0" {
				json.NewEncoder(w).Encode(netmap.Map{Version: 1, Network: netmap.Network{Name: "fixture"}, Self: netmap.Node{Approved: true, Name: "node", IPv4: "100.64.0.9"}})
				return
			}
			c.polls.Add(1)
			if !r.URL.Query().Has("wait") {
				c.asked.Add(1)
			}
			select {
			case <-r.Context().Done():
				c.pollsDropped.Add(1)
			case <-c.stop:
			}
		case "/api/relay/ws":
			ws, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			c.relays.Add(1)
			for {
				if _, _, err := ws.ReadMessage(); err != nil {
					break
				}
			}
			c.relaysClosed.Add(1)
			ws.Close()
		case "/api/endpoints":
			c.reports.Add(1)
			w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(func() {
		close(c.stop)
		c.CloseClientConnections()
		c.Close()
	})
	return c
}

// roamDaemon is a running daemon whose only source of network changes is
// the test, with a short settle time.
func roamDaemon(t *testing.T, control *roamControl, settle time.Duration) *Daemon {
	t.Helper()
	noPublicStun(t)
	d, err := New(Config{StateDir: t.TempDir(), TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	d.netSettle = settle
	d.netWatch = func(ctx context.Context, w *addressWatch, changed func()) { <-ctx.Done() }
	t.Cleanup(d.Close)
	if err := d.Up(control.URL, "fixture", "node", ""); err != nil {
		t.Fatal(err)
	}
	reaches(t, "the first long poll and relay connection", func() bool { return control.polls.Load() == 1 && control.relays.Load() == 1 })
	return d
}

func reaches(t *testing.T, label string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 5s", label)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// The long poll is the daemon's only way to hear from the control plane.
// One that is waiting on the network the machine just left would sit there
// for 70 seconds; a change makes the daemon drop it and ask again at once.
func TestNetworkChangeDropsTheStuckMapPollAndAsksAgainAtOnce(t *testing.T) {
	control := newRoamControl(t)
	d := roamDaemon(t, control, 30*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	if control.polls.Load() != 1 || control.pollsDropped.Load() != 0 {
		t.Fatalf("without a change: %d polls, %d dropped", control.polls.Load(), control.pollsDropped.Load())
	}
	changed := time.Now()
	d.NetworkChanged()
	reaches(t, "the dropped poll and its replacement", func() bool { return control.pollsDropped.Load() == 1 && control.polls.Load() == 2 })
	if took := time.Since(changed); took > 2*time.Second {
		t.Fatalf("the poll was reissued %v after the change", took)
	}
	// The replacement stays in flight: one change is one new poll.
	time.Sleep(300 * time.Millisecond)
	if control.polls.Load() != 2 || control.pollsDropped.Load() != 1 {
		t.Fatalf("after the change: %d polls, %d dropped", control.polls.Load(), control.pollsDropped.Load())
	}
	if st := d.Status(); st.Status != "up" || st.LastError != "" {
		t.Fatalf("status after the change: %q %q", st.Status, st.LastError)
	}
}

// The network changes while a session's doubt has the server asked. What was
// asked for has not been answered: the next poll wants an answer at once too,
// and does not wait for a change of the map.
func TestNetworkChangeDoesNotLoseWhatADoubtAsked(t *testing.T) {
	control := newRoamControl(t)
	d := roamDaemon(t, control, 30*time.Millisecond)
	bootclock.Skip(ConfirmLimit)
	t.Cleanup(func() { bootclock.Skip(-ConfirmLimit) })
	var doubt Doubt
	if !d.Trusted(&doubt, false, 0) {
		t.Fatal("ended before the server was asked")
	}
	reaches(t, "the poll the doubt asked for", func() bool { return control.asked.Load() == 1 })
	d.NetworkChanged()
	reaches(t, "the same poll on the new network", func() bool { return control.asked.Load() == 2 })
}

// A relay connection on the old network says nothing for up to 100 seconds
// before its read window ends. A change closes it and dials again at once.
func TestNetworkChangeRedialsTheRelayAtOnce(t *testing.T) {
	control := newRoamControl(t)
	d := roamDaemon(t, control, 30*time.Millisecond)
	changed := time.Now()
	d.NetworkChanged()
	reaches(t, "the closed relay connection and its replacement", func() bool { return control.relaysClosed.Load() == 1 && control.relays.Load() == 2 })
	if took := time.Since(changed); took > 2*time.Second {
		t.Fatalf("the relay was redialled %v after the change", took)
	}
	time.Sleep(300 * time.Millisecond)
	if control.relays.Load() != 2 || control.relaysClosed.Load() != 1 {
		t.Fatalf("after the change: %d relay connections, %d closed", control.relays.Load(), control.relaysClosed.Load())
	}
	// The new connection carries the relay path.
	d.mu.Lock()
	relay := d.relay
	d.mu.Unlock()
	select {
	case <-relay.Done():
		t.Fatal("the daemon's relay is the closed connection")
	default:
	}
}

// One move between networks reports itself many times, from several
// sources. All of it inside the settle window is one recovery, and so is
// the next burst.
func TestABurstOfNetworkChangeSignalsCausesOneRecovery(t *testing.T) {
	control := newRoamControl(t)
	d := roamDaemon(t, control, 150*time.Millisecond)
	for burst := int32(1); burst <= 2; burst++ {
		var callers sync.WaitGroup
		for i := 0; i < 8; i++ {
			callers.Add(1)
			go func() {
				defer callers.Done()
				for j := 0; j < 25; j++ {
					d.NetworkChanged()
					time.Sleep(time.Millisecond)
				}
			}()
		}
		callers.Wait()
		reaches(t, "the recovery", func() bool { return control.polls.Load() == 1+burst && control.relays.Load() == 1+burst })
		time.Sleep(500 * time.Millisecond)
		if control.polls.Load() != 1+burst || control.pollsDropped.Load() != burst || control.relays.Load() != 1+burst || control.relaysClosed.Load() != burst {
			t.Fatalf("burst %d: %d polls (%d dropped), %d relay connections (%d closed)", burst,
				control.polls.Load(), control.pollsDropped.Load(), control.relays.Load(), control.relaysClosed.Load())
		}
	}
}

// The endpoint re-probe that a change always caused still happens.
func TestNetworkChangeStillReprobesEndpoints(t *testing.T) {
	control := newRoamControl(t)
	d := roamDaemon(t, control, 30*time.Millisecond)
	reaches(t, "the first endpoint report", func() bool { return control.reports.Load() == 1 })
	d.NetworkChanged()
	reaches(t, "the endpoint report after the change", func() bool { return control.reports.Load() == 2 })
}

func TestNetworkChangedDoesNothingWhileTheDaemonIsNotRunning(t *testing.T) {
	control := newRoamControl(t)
	noPublicStun(t)
	d, err := New(Config{StateDir: t.TempDir(), TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.netSettle = 10 * time.Millisecond
	d.NetworkChanged() // never started
	if err := d.Up(control.URL, "fixture", "node", ""); err != nil {
		t.Fatal(err)
	}
	reaches(t, "the first long poll and relay connection", func() bool { return control.polls.Load() == 1 && control.relays.Load() == 1 })
	d.Down()
	for i := 0; i < 100; i++ {
		d.NetworkChanged() // stopped
	}
	time.Sleep(200 * time.Millisecond)
	if control.polls.Load() != 1 || control.relays.Load() != 1 || d.Status().Status != "down" {
		t.Fatalf("a stopped daemon reacted: %d polls, %d relay connections, status %q", control.polls.Load(), control.relays.Load(), d.Status().Status)
	}
	d.Close()
	d.NetworkChanged() // closed
}
