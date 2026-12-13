package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/bind"
	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/stun"
)

func endpointReportDaemon(t *testing.T, control string) *Daemon {
	t.Helper()
	previous := stun.DefaultServers
	stun.DefaultServers = nil // no public probes from this fixture
	t.Cleanup(func() { stun.DefaultServers = previous })
	b := bind.New()
	if _, _, err := b.Open(0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return &Daemon{bind: b, cc: &controlclient.Client{Base: control, NodeID: "node", Token: "token"}, state: &State{}, stunTx: map[stun.TxID]time.Time{}}
}

// A control outage makes one endpoint report fail. Once a later report
// succeeds the node is healthy again and status must stop showing that error;
// it otherwise stayed until the next Up and, after a Down, made `mnet wait`
// report a failed startup.
func TestEndpointReportErrorClearsAfterLaterSuccess(t *testing.T) {
	var reports atomic.Int32
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reports.Add(1) == 1 {
			http.Error(w, "outage", http.StatusBadGateway)
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer control.Close()
	d := endpointReportDaemon(t, control.URL)
	d.discoverEndpoints(context.Background())
	if !strings.Contains(d.Status().LastError, "report endpoints") {
		t.Fatalf("failed report was not shown: %q", d.Status().LastError)
	}
	d.discoverEndpoints(context.Background())
	if reports.Load() != 2 || d.Status().LastError != "" {
		t.Fatalf("recovered endpoint reporting still shows %q", d.Status().LastError)
	}
	// Another operation's error is not this loop's to clear.
	d.setErr(errFixtureOther)
	d.discoverEndpoints(context.Background())
	if d.Status().LastError != errFixtureOther.Error() {
		t.Fatalf("successful report cleared an unrelated error: %q", d.Status().LastError)
	}
}

type fixtureError string

func (e fixtureError) Error() string { return string(e) }

const errFixtureOther = fixtureError("apply map: fixture")

// Down cancels a report in flight. That is the requested stop, not a failure.
func TestCanceledEndpointReportIsNotAnError(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
	}))
	defer control.Close()
	defer close(release)
	d := endpointReportDaemon(t, control.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); d.discoverEndpoints(ctx) }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("endpoint report did not reach control fixture")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("canceled endpoint report did not return")
	}
	if d.Status().LastError != "" {
		t.Fatalf("canceled report published %q", d.Status().LastError)
	}
}
