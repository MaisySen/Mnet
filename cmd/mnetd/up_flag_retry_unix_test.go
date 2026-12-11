//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/netmap"
)

// The generated service definitions start `mnetd -up`. A daemon started
// while the control plane could not be reached tried once and stayed down
// for good. It now keeps trying, says so in local status, and comes up
// without anyone running `mnet up`.
func TestUpFlagRetriesUntilTheControlPlaneAnswers(t *testing.T) {
	var reachable atomic.Bool
	var joins atomic.Int32
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/join":
			joins.Add(1)
			io.Copy(io.Discard, r.Body)
			if !reachable.Load() {
				// Drop the connection without an answer, as an outage does.
				if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
					conn.Close()
				}
				return
			}
			json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "node", NodeToken: "fixture", Approved: true})
		case "/api/map":
			json.NewEncoder(w).Encode(netmap.Map{Version: 1, Network: netmap.Network{Name: "fixture"}, Self: netmap.Node{Approved: true, Name: "node", IPv4: "100.64.0.9"}})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer control.Close()
	state, err := os.MkdirTemp("", "mnet-retry-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(state)
	ready := make(chan error, 1)
	done := make(chan error, 1)
	stop := make(chan struct{})
	go func() {
		done <- runDaemon(options{stateDir: state, ifname: daemon.DefaultInterfaceName(), ready: ready, up: true, fakeTun: true, server: control.URL, network: "fixture", name: "node"}, stop)
	}()
	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case err := <-done:
		t.Fatalf("daemon exited before readiness: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("daemon did not become ready")
	}
	defer func() {
		close(stop)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("daemon did not stop")
		}
	}()
	network, address := daemon.SocketPath(state)
	base := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	defer base.CloseIdleConnections()
	client := &http.Client{Transport: localapi.Transport{StateDir: state, Base: base}, Timeout: 5 * time.Second}
	status := func() (daemon.Status, string) {
		t.Helper()
		response, err := client.Get("http://mnetd/localapi/status")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		var st daemon.Status
		if err := json.Unmarshal(raw, &st); err != nil {
			t.Fatal(err)
		}
		return st, string(raw)
	}
	until := func(label string, ok func(daemon.Status) bool) (daemon.Status, string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			st, raw := status()
			if ok(st) {
				return st, raw
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: status %q error %q retry %v", label, st.Status, st.LastError, st.StartRetry)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	// The second failure shows the wait has started to grow from one second.
	st, raw := until("pending retry", func(st daemon.Status) bool {
		return st.Status == "down" && st.StartRetry != nil && st.StartRetry.Attempt >= 3
	})
	if !strings.Contains(st.LastError, "transport failed") || !strings.Contains(raw, `"start_retry":{"attempt":`) || st.StartRetry.InSec < 0 || st.StartRetry.InSec > 2 {
		t.Fatalf("pending retry status: %s", raw)
	}
	if got := joins.Load(); got < 2 || got > 3 {
		t.Fatalf("%d join attempts by the third scheduled attempt", got)
	}
	reachable.Store(true)
	st, raw = until("start after the outage", func(st daemon.Status) bool { return st.Status == "up" })
	if st.IPv4 != "100.64.0.9" || st.LastError != "" || st.StartRetry != nil || strings.Contains(raw, "start_retry") {
		t.Fatalf("status after the outage: %s", raw)
	}
}
