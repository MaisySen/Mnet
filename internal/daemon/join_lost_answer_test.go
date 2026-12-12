package daemon

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/relay"
)

// lostAnswerControl is a real control plane whose first join is carried out
// in full, and then its answer is dropped on the way back: the server holds
// the new device and has used up the key, the device holds nothing.
func lostAnswerControl(t *testing.T) (*httptest.Server, *control.Store, string, *atomic.Int32) {
	t.Helper()
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.CreateNetwork("home")
	if err != nil {
		t.Fatal(err)
	}
	server, _, err := control.NewServer(store, relay.NewHub(), "http://fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	real := server.Handler()
	joins := &atomic.Int32{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/join" && joins.Add(1) == 1 {
			real.ServeHTTP(httptest.NewRecorder(), r)
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				conn.Close()
			}
			return
		}
		real.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts, store, network.ID, joins
}

// A retried join can follow a request that reached the server. The server
// then already holds a device with this device's key and will only talk to
// the holder of a credential that never arrived: with the same key pair the
// device is refused for good, whatever invite it is given next. A device
// that was never given a credential has nothing to lose by taking a new key
// pair, and that is what gets it in again.
func TestAJoinWhoseAnswerWasLostDoesNotLockTheDeviceOut(t *testing.T) {
	t.Run("one-time key", func(t *testing.T) {
		ts, store, networkID, joins := lostAnswerControl(t)
		used, err := store.CreateAuthKey(networkID, "invite", false, 0)
		if err != nil {
			t.Fatal(err)
		}
		d := retryDaemon(t, 10*time.Millisecond)
		done := make(chan struct{})
		go func() {
			defer close(done)
			d.runLocalUp(localUpRequest{Server: ts.URL, Network: "home", Name: "laptop", AuthKey: used.Key}, 0)
		}()
		// The key was used up by the join whose answer was lost. The retry
		// is told so, once, and the start ends: it is not an outage.
		ended(t, done, "retry after the lost answer")
		st := d.Status()
		if st.Status != "down" || st.StartRetry != nil || !strings.Contains(st.LastError, control.ErrBadAuthKey.Error()) {
			t.Fatalf("after the retry: status %q retry %v error %q", st.Status, st.StartRetry, st.LastError)
		}
		if strings.Contains(st.LastError, used.Key) {
			t.Fatal("status repeats the invite key")
		}
		settled := joins.Load()
		time.Sleep(100 * time.Millisecond)
		if joins.Load() != settled {
			t.Fatal("a refused key was retried")
		}
		// A new invite gets the device in. Before, the server refused this
		// device's key pair for good.
		fresh, err := store.CreateAuthKey(networkID, "invite", false, 0)
		if err != nil {
			t.Fatal(err)
		}
		d.runLocalUp(localUpRequest{Server: ts.URL, Network: "home", Name: "laptop", AuthKey: fresh.Key}, 0)
		if st := d.Status(); st.Status != "up" || st.LastError != "" || st.IPv4 == "" {
			t.Fatalf("a new invite after the lost answer: status %q error %q", st.Status, st.LastError)
		}
	})
	t.Run("reusable key", func(t *testing.T) {
		ts, store, networkID, _ := lostAnswerControl(t)
		key, err := store.CreateAuthKey(networkID, "fleet", true, 0)
		if err != nil {
			t.Fatal(err)
		}
		d := retryDaemon(t, 10*time.Millisecond)
		d.runLocalUp(localUpRequest{Server: ts.URL, Network: "home", Name: "laptop", AuthKey: key.Key}, 0)
		if st := d.Status(); st.Status != "up" || st.LastError != "" || st.StartRetry != nil {
			t.Fatalf("retry after the lost answer: status %q error %q", st.Status, st.LastError)
		}
	})
	t.Run("approval", func(t *testing.T) {
		ts, _, _, _ := lostAnswerControl(t)
		d := retryDaemon(t, 10*time.Millisecond)
		go d.runLocalUp(localUpRequest{Server: ts.URL, Network: "home", Name: "laptop"}, 0)
		st := waitStatus(t, d, "a new approval request", func(st *Status) bool { return st.Status == "waiting-approval" })
		if st.ApprovalURL == "" || st.StartRetry != nil {
			t.Fatalf("retry after the lost answer: approval link present=%v retry %v", st.ApprovalURL != "", st.StartRetry)
		}
	})
}

// A device that holds a credential keeps its key pair when the server
// refuses it: the credential belongs to that key, and only a device that
// was never enrolled may start over.
func TestAnEnrolledDeviceKeepsItsKeyWhenTheServerRefusesIt(t *testing.T) {
	control := newOutageControl(t)
	control.reachable.Store(true)
	d := retryDaemon(t, 10*time.Millisecond)
	d.runLocalUp(localUpRequest{Server: control.URL, Network: "fixture", Name: "node"}, 0)
	if st := d.Status(); st.Status != "up" {
		t.Fatalf("first start: %q %q", st.Status, st.LastError)
	}
	before := d.State()
	d.Down()
	control.joinStatus.Store(http.StatusUnauthorized)
	joins := control.joins.Load()
	d.runLocalUp(localUpRequest{}, d.stopGeneration)
	after := d.State()
	if after.PublicKey != before.PublicKey || after.PrivateKey != before.PrivateKey || after.NodeID != before.NodeID {
		t.Fatal("an enrolled device replaced its identity after a refusal")
	}
	if st := d.Status(); st.Status != "down" || st.LastError == "" || control.joins.Load() != joins+1 {
		t.Fatalf("refused restart: status %q error %q, %d join requests", st.Status, st.LastError, control.joins.Load()-joins)
	}
}

// The new key pair is one more request, not a loop: a server that still
// refuses ends the start.
func TestARefusedNewKeyPairIsNotTriedAgain(t *testing.T) {
	control := newOutageControl(t)
	control.reachable.Store(true)
	control.joinStatus.Store(http.StatusUnauthorized)
	d := retryDaemon(t, 10*time.Millisecond)
	d.runLocalUp(localUpRequest{Server: control.URL, Network: "fixture", Name: "node"}, 0)
	first := d.State().PublicKey
	time.Sleep(100 * time.Millisecond)
	st := d.Status()
	if st.Status != "down" || st.StartRetry != nil || !strings.Contains(st.LastError, "unauthorized") || control.joins.Load() != 2 {
		t.Fatalf("status %q retry %v error %q after %d join requests", st.Status, st.StartRetry, st.LastError, control.joins.Load())
	}
	if saved, err := LoadState(d.cfg.StateDir); err != nil || saved.PublicKey != first || saved.NodeID != "" {
		t.Fatalf("saved state does not hold the key pair in use: %v", err)
	}
}
