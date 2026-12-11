package daemon

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/stun"
)

// outageControl is a control plane that can be made to drop every connection
// without answering, as an unreachable host or a restarting server does.
type outageControl struct {
	*httptest.Server
	reachable   atomic.Bool
	joinStatus  atomic.Int32 // non-zero: answer joins with this HTTP status
	pending     atomic.Bool  // answer joins as awaiting approval, then deny
	hold        chan struct{}
	joins       atomic.Int32
	inFlight    atomic.Int32
	overlapping atomic.Bool
}

func newOutageControl(t *testing.T) *outageControl {
	t.Helper()
	c := &outageControl{}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/join":
			c.joins.Add(1)
			if c.inFlight.Add(1) > 1 {
				c.overlapping.Store(true)
			}
			defer c.inFlight.Add(-1)
			// The server notices a departed client only once the body is read.
			io.Copy(io.Discard, r.Body)
			if c.hold != nil {
				select {
				case <-c.hold:
				case <-r.Context().Done():
					return
				}
			}
			if !c.reachable.Load() {
				if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
					conn.Close()
				}
				return
			}
			if status := int(c.joinStatus.Load()); status != 0 {
				w.WriteHeader(status)
				return
			}
			json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "node", NodeToken: "fixture", Approved: !c.pending.Load(), ApprovalURL: "https://fixture.invalid/approve"})
		case "/api/join/status":
			w.WriteHeader(http.StatusUnauthorized)
		case "/api/map":
			json.NewEncoder(w).Encode(netmap.Map{Version: 1, Network: netmap.Network{Name: "fixture"}, Self: netmap.Node{Approved: true, Name: "node", IPv4: "100.64.0.9"}})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(c.Close)
	return c
}

// noPublicStun keeps a fixture daemon from resolving and probing the public
// STUN servers. The resolver finishes such a lookup on a goroutine of its
// own after the daemon stopped, where it races a later test that replaces
// net.DefaultResolver.
func noPublicStun(t *testing.T) {
	t.Helper()
	previous := stun.DefaultServers
	stun.DefaultServers = nil
	t.Cleanup(func() { stun.DefaultServers = previous })
}

func retryDaemon(t *testing.T, delay time.Duration) *Daemon {
	t.Helper()
	noPublicStun(t)
	d, err := New(Config{StateDir: t.TempDir(), TUN: tuntest.NewChannelTUN().TUN()})
	if err != nil {
		t.Fatal(err)
	}
	d.retryDelay = func(int) time.Duration { return delay }
	t.Cleanup(d.Close)
	return d
}

func serviceStart(d *Daemon, server string) <-chan struct{} {
	done := make(chan struct{})
	go func() { defer close(done); d.UpReported(server, "fixture", "node", "") }()
	return done
}

func ended(t *testing.T, done <-chan struct{}, label string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: service start did not end", label)
	}
}

func pendingRetry(attempt int) func(*Status) bool {
	return func(st *Status) bool {
		return st.Status == "down" && st.StartRetry != nil && st.StartRetry.Attempt >= attempt
	}
}

// The generated service definitions run `mnetd -up`, which tried once. A
// machine that booted before its network, or while the control plane was
// restarting, stayed down until someone logged in and ran `mnet up`.
func TestServiceStartRetriesUntilTheControlPlaneIsReachable(t *testing.T) {
	control := newOutageControl(t)
	d := retryDaemon(t, 20*time.Millisecond)
	done := serviceStart(d, control.URL)
	st := waitStatus(t, d, "pending retry", pendingRetry(4))
	if !strings.Contains(st.LastError, "up: join:") || !strings.Contains(st.LastError, "transport failed") {
		t.Fatalf("pending retry does not show why the last attempt failed: %q", st.LastError)
	}
	if st.StartRetry.InSec < 0 || st.StartRetry.InSec > 1 {
		t.Fatalf("retry countdown %d for a 20ms delay", st.StartRetry.InSec)
	}
	control.reachable.Store(true)
	st = waitStatus(t, d, "start after the outage", func(st *Status) bool { return st.Status == "up" })
	ended(t, done, "after success")
	if st = d.Status(); st.StartRetry != nil || st.LastError != "" || st.IPv4 != "100.64.0.9" {
		t.Fatalf("status after recovery: retry=%v error=%q address=%q", st.StartRetry, st.LastError, st.IPv4)
	}
	if control.overlapping.Load() {
		t.Fatal("two start attempts overlapped")
	}
	joins := control.joins.Load()
	time.Sleep(150 * time.Millisecond)
	if control.joins.Load() != joins {
		t.Fatal("service start kept joining after it succeeded")
	}
}

// A refusal is an answer. Repeating it unattended would hammer the control
// plane with a request it has already decided, and hide a problem only a
// person can fix behind an endless "retrying".
func TestServiceStartDoesNotRetryARefusalOrALocalFault(t *testing.T) {
	for name, prepare := range map[string]func(*Daemon, *outageControl) string{
		"forbidden":    func(d *Daemon, c *outageControl) string { c.joinStatus.Store(http.StatusForbidden); return c.URL },
		"unauthorized": func(d *Daemon, c *outageControl) string { c.joinStatus.Store(http.StatusUnauthorized); return c.URL },
		"bad-request":  func(d *Daemon, c *outageControl) string { c.joinStatus.Store(http.StatusBadRequest); return c.URL },
		"denied-approval": func(d *Daemon, c *outageControl) string {
			c.pending.Store(true)
			return c.URL
		},
		"no-target": func(d *Daemon, c *outageControl) string { return "" },
		"unsupported-routing": func(d *Daemon, c *outageControl) string {
			if err := d.SetRouting(false, nil, "gateway"); err != nil {
				panic(err)
			}
			return c.URL
		},
	} {
		t.Run(name, func(t *testing.T) {
			control := newOutageControl(t)
			control.reachable.Store(true)
			d := retryDaemon(t, 10*time.Millisecond)
			server := prepare(d, control)
			done := make(chan struct{})
			go func() {
				defer close(done)
				network := "fixture"
				if server == "" {
					network = ""
				}
				d.UpReported(server, network, "node", "")
			}()
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("a terminal failure did not end the service start")
			}
			joins := control.joins.Load()
			time.Sleep(100 * time.Millisecond)
			st := d.Status()
			if st.Status != "down" || st.LastError == "" || st.StartRetry != nil {
				t.Fatalf("terminal failure: status %q error %q retry %v", st.Status, st.LastError, st.StartRetry)
			}
			if joins > 1 || control.joins.Load() != joins {
				t.Fatalf("terminal failure was retried: %d then %d join requests", joins, control.joins.Load())
			}
		})
	}
}

func TestDownCancelsAPendingServiceStartRetryAtOnce(t *testing.T) {
	control := newOutageControl(t)
	d := retryDaemon(t, time.Hour)
	done := serviceStart(d, control.URL)
	st := waitStatus(t, d, "pending retry", pendingRetry(2))
	if st.StartRetry.InSec < 3590 || st.StartRetry.InSec > 3600 {
		t.Fatalf("retry countdown %d for a one hour delay", st.StartRetry.InSec)
	}
	started := time.Now()
	d.Down()
	ended(t, done, "after Down")
	if time.Since(started) > 2*time.Second {
		t.Fatalf("Down took %v with a retry pending", time.Since(started))
	}
	if st := d.Status(); st.Status != "down" || st.StartRetry != nil {
		t.Fatalf("status after Down: %q retry %v", st.Status, st.StartRetry)
	}
	control.reachable.Store(true)
	time.Sleep(100 * time.Millisecond)
	if control.joins.Load() != 1 || d.Status().Status != "down" {
		t.Fatal("a canceled retry still ran")
	}
}

func TestDownDuringAServiceStartAttemptEndsItWithoutARetry(t *testing.T) {
	control := newOutageControl(t)
	control.hold = make(chan struct{})
	d := retryDaemon(t, 10*time.Millisecond)
	done := serviceStart(d, control.URL)
	deadline := time.Now().Add(10 * time.Second)
	for control.inFlight.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("start attempt never reached the control plane")
		}
		time.Sleep(time.Millisecond)
	}
	d.Down()
	ended(t, done, "after Down")
	time.Sleep(100 * time.Millisecond)
	if st := d.Status(); st.Status != "down" || st.StartRetry != nil || st.LastError != "" || control.joins.Load() != 1 {
		t.Fatalf("after Down: status %q retry %v error %q joins %d", st.Status, st.StartRetry, st.LastError, control.joins.Load())
	}
}

// An explicit `mnet up` takes the start over: it makes its own single
// attempt, as it always has, and the unattended retry does not come back
// underneath it.
func TestExplicitUpTakesOverFromAPendingServiceStartRetry(t *testing.T) {
	control := newOutageControl(t)
	d := retryDaemon(t, time.Hour)
	done := serviceStart(d, control.URL)
	waitStatus(t, d, "pending retry", pendingRetry(2))
	request := httptest.NewRequest(http.MethodPost, "http://mnetd/localapi/up", strings.NewReader(`{}`))
	request.Header.Set(localapi.TokenHeader, "fixture-capability")
	recorder := httptest.NewRecorder()
	d.localAPIHandler("fixture-capability").ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatal(recorder.Code)
	}
	ended(t, done, "after an explicit Up")
	deadline := time.Now().Add(10 * time.Second)
	for control.joins.Load() < 2 || d.Status().Status != "down" {
		if time.Now().After(deadline) {
			t.Fatal("explicit Up did not make its own attempt")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	st := d.Status()
	if st.StartRetry != nil || !strings.Contains(st.LastError, "transport failed") || control.joins.Load() != 2 {
		t.Fatalf("explicit Up: retry %v error %q joins %d", st.StartRetry, st.LastError, control.joins.Load())
	}
}

// Without a service start, a local API Up still tries exactly once.
func TestExplicitUpAloneStaysOneShot(t *testing.T) {
	control := newOutageControl(t)
	d := retryDaemon(t, 10*time.Millisecond)
	d.runLocalUp(localUpRequest{Server: control.URL, Network: "fixture", Name: "node"}, d.stopGeneration)
	time.Sleep(150 * time.Millisecond)
	st := d.Status()
	if st.Status != "down" || st.StartRetry != nil || !strings.Contains(st.LastError, "transport failed") || control.joins.Load() != 1 {
		t.Fatalf("explicit Up: status %q retry %v error %q joins %d", st.Status, st.StartRetry, st.LastError, control.joins.Load())
	}
}

func TestServiceStartBackoffDoublesToAboutOneMinute(t *testing.T) {
	for failures := 1; failures <= 200; failures++ {
		ceiling := time.Second << min(failures-1, 6)
		if ceiling > startRetryCap {
			ceiling = startRetryCap
		}
		for _, jitter := range []float64{0, 0.25, 0.999999} {
			got := startRetryBackoff(failures, jitter)
			if got < ceiling/2 || got > ceiling {
				t.Fatalf("failure %d jitter %v: %v outside [%v, %v]", failures, jitter, got, ceiling/2, ceiling)
			}
		}
	}
	if startRetryCap != time.Minute || startRetryBackoff(1, 0) != 500*time.Millisecond || startRetryBackoff(0, 0) != 500*time.Millisecond || startRetryBackoff(50, 0.999999) > time.Minute {
		t.Fatal("backoff bounds changed")
	}
}
