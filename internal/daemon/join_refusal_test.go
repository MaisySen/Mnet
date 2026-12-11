package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

const waitingListFull = "too many devices are waiting for approval in this network; ask the network operator to approve or deny waiting requests, or join with an auth key, then try again"

// busyControl answers enrollment the way a control plane with a full waiting
// list or a spent rate limit does: 429, a wait and a reason.
type busyControl struct {
	*httptest.Server
	busy       atomic.Bool
	retryAfter atomic.Value // string
	pending    atomic.Bool  // accepted joins wait for approval
	mapRefused atomic.Bool  // the map poll answers 401
	joins      atomic.Int32
	polls      atomic.Int32
}

func newBusyControl(t *testing.T, retryAfter string) *busyControl {
	t.Helper()
	c := &busyControl{}
	c.busy.Store(true)
	c.retryAfter.Store(retryAfter)
	refuse := func(w http.ResponseWriter) {
		w.Header().Set("Retry-After", c.retryAfter.Load().(string))
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(netmap.APIError{Error: waitingListFull})
	}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		switch r.URL.Path {
		case "/api/join":
			c.joins.Add(1)
			if c.busy.Load() {
				refuse(w)
				return
			}
			json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "node", NodeToken: "fixture-token", Approved: !c.pending.Load(), ApprovalURL: "https://fixture.invalid/approve"})
		case "/api/join/status":
			c.polls.Add(1)
			refuse(w)
		case "/api/map":
			if c.mapRefused.Load() {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			json.NewEncoder(w).Encode(netmap.Map{Version: 1, Network: netmap.Network{Name: "fixture"}, Self: netmap.Node{Approved: true, Name: "node", IPv4: "100.64.0.9"}})
		case "/api/relay/ws":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(c.Close)
	return c
}

// A keyless join into a network whose waiting list is full is answered with
// 429, Retry-After and the way out. The device showed "control: http 429"
// and tried again within a second.
func TestFullWaitingListIsExplainedAndRetriedWhenAsked(t *testing.T) {
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetPendingPolicy(control.PendingPolicy{MaxPerNetwork: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateNetwork("home"); err != nil {
		t.Fatal(err)
	}
	other := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	if first, err := store.Join(netmap.JoinRequest{Network: "home", Name: "first", PubKey: other}); err != nil || first.Approved {
		t.Fatalf("filling the waiting list: %+v %v", first, err)
	}
	server, _, err := control.NewServer(store, relay.NewHub(), "http://fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()
	noPublicStun(t)
	d, err := New(Config{StateDir: t.TempDir(), TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	done := make(chan struct{})
	go func() { defer close(done); d.UpReported(ts.URL, "home", "second", "") }()
	st := waitStatus(t, d, "refused start", func(st *Status) bool { return st.LastError != "" })
	if st.Status != "down" || st.LastError != "up: join: control: http 429: "+waitingListFull {
		t.Fatalf("status %q shows %q", st.Status, st.LastError)
	}
	if st.StartRetry == nil || st.StartRetry.InSec <= 240 || st.StartRetry.InSec > 300 {
		t.Fatalf("the control plane asked for 300 seconds; the next attempt is %+v", st.StartRetry)
	}
	d.Down()
	ended(t, done, "service start after Down")
}

// Retry-After comes from the network. It must not park an unattended start
// for longer than an operator would accept.
func TestServiceStartBoundsTheWaitTheControlPlaneAsksFor(t *testing.T) {
	c := newBusyControl(t, "86400")
	d := retryDaemon(t, 10*time.Millisecond)
	done := serviceStart(d, c.URL)
	st := waitStatus(t, d, "refused start", func(st *Status) bool { return st.StartRetry != nil })
	if st.StartRetry.InSec <= 540 || st.StartRetry.InSec > 600 {
		t.Fatalf("a day-long Retry-After scheduled the next attempt in %ds", st.StartRetry.InSec)
	}
	d.Down()
	ended(t, done, "service start after Down")
}

func busyJoinError(t *testing.T, retryAfter string) error {
	t.Helper()
	c := newBusyControl(t, retryAfter)
	_, err := (&controlclient.Client{Base: c.URL}).Join(context.Background(), netmap.JoinRequest{Network: "fixture"})
	if err == nil {
		t.Fatal("busy control accepted a join")
	}
	return err
}

func TestRejoinWaitsAsLongAsTheControlPlaneAsks(t *testing.T) {
	if got := rejoinPause(busyJoinError(t, "300")); got != 300*time.Second {
		t.Fatalf("Retry-After: 300 paused the re-join for %v", got)
	}
	if got := rejoinPause(busyJoinError(t, "86400")); got != 10*time.Minute {
		t.Fatalf("a day-long Retry-After paused the re-join for %v", got)
	}
	if got := rejoinPause(busyJoinError(t, "2")); got != 10*time.Second {
		t.Fatalf("a short Retry-After paused the re-join for %v", got)
	}
	if got := rejoinPause(context.DeadlineExceeded); got != 10*time.Second {
		t.Fatalf("an ordinary failure paused the re-join for %v", got)
	}
}

// A running node that the control plane forgot asks to join again. When that
// is refused for now, status must say why, and stop saying it once it worked.
func TestRefusedRejoinIsShownUntilItSucceeds(t *testing.T) {
	previous := rejoinPause
	rejoinPause = func(error) time.Duration { return 20 * time.Millisecond }
	defer func() { rejoinPause = previous }()
	c := newBusyControl(t, "300")
	c.busy.Store(false)
	noPublicStun(t)
	d, err := New(Config{StateDir: t.TempDir(), TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Up(c.URL, "fixture", "node", ""); err != nil {
		t.Fatal(err)
	}
	c.busy.Store(true)
	c.mapRefused.Store(true)
	st := waitStatus(t, d, "refused re-join", func(st *Status) bool { return st.LastError != "" })
	if st.LastError != "rejoin: join: control: http 429: "+waitingListFull {
		t.Fatalf("refused re-join shows %q", st.LastError)
	}
	c.mapRefused.Store(false)
	c.busy.Store(false)
	waitStatus(t, d, "re-join recovery", func(st *Status) bool { return st.LastError == "" })
}

// The approval wait polls every few seconds. A control plane that answers a
// poll with 429 and a wait must not be asked again before that wait is over.
func TestApprovalPollWaitsAsLongAsTheControlPlaneAsks(t *testing.T) {
	previous := approvalPoll
	approvalPoll = 20 * time.Millisecond
	defer func() { approvalPoll = previous }()
	c := newBusyControl(t, "60")
	c.busy.Store(false)
	c.pending.Store(true)
	noPublicStun(t)
	d, err := New(Config{StateDir: t.TempDir(), TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	done := make(chan error, 1)
	go func() { done <- d.Up(c.URL, "fixture", "node", "") }()
	waitStatus(t, d, "approval wait", func(st *Status) bool { return st.Status == "waiting-approval" })
	deadline := time.Now().Add(10 * time.Second)
	for c.polls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(400 * time.Millisecond)
	if polls := c.polls.Load(); polls != 1 {
		t.Fatalf("asked to wait 60 seconds, the device polled %d times in under a second", polls)
	}
	if st := d.Status(); st.Status != "waiting-approval" || st.ApprovalURL == "" {
		t.Fatalf("a deferred poll changed the approval wait: %+v", st)
	}
	d.Down()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Down did not end an approval wait that was deferring its poll")
	}
}
