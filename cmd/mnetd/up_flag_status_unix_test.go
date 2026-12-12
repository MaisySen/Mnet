//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/localapi"
)

// The generated service definitions start `mnetd -up`. When that startup
// fails, the reason was written to the daemon log only: authenticated status
// showed a plain "down" and `mnet wait` ran to its timeout instead of
// reporting the failed start.
func TestUpFlagFailureIsVisibleInLocalStatus(t *testing.T) {
	state, err := os.MkdirTemp("", "mnet-up-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(state)
	ready := make(chan error, 1)
	done := make(chan error, 1)
	stop := make(chan struct{})
	go func() {
		// Fresh state and no target: startup fails before any network use.
		done <- runDaemon(options{stateDir: state, ifname: daemon.DefaultInterfaceName(), ready: ready, up: true}, stop)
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
	var status daemon.Status
	deadline := time.Now().Add(5 * time.Second)
	for {
		response, err := client.Get("http://mnetd/localapi/status")
		if err != nil {
			t.Fatal(err)
		}
		err = json.NewDecoder(response.Body).Decode(&status)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if status.LastError != "" || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if status.Status != "down" || !strings.Contains(status.LastError, "for the first join") {
		t.Fatalf("failed -up start left status %q error %q", status.Status, status.LastError)
	}
}
