package daemon

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

// endpointClock is the endpoint loop's clock, moved by the test.
type endpointClock struct{ at time.Time }

func (c *endpointClock) install(d *Daemon) {
	c.at = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	d.endpoints.now = func() time.Time { return c.at }
}

// The control plane lets one device change its endpoints 8 times at once and
// then 4 times a minute. A link that flaps, or a NAT that maps a new port for
// every probe, gives the device a different list on every discovery round,
// and it reported each one: most were refused and shown as an error.
func TestFlappingEndpointsStayWithinTheControlPlaneBudget(t *testing.T) {
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.CreateNetwork("churn")
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAuthKey(network.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	node, err := store.Join(netmap.JoinRequest{Network: "churn", Name: "flapper", AuthKey: key.Key, PubKey: base64.StdEncoding.EncodeToString([]byte(strings.Repeat("e", 32)))})
	if err != nil {
		t.Fatal(err)
	}
	server, _, err := control.NewServer(store, relay.NewHub(), "http://fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	var reports, refused atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder := httptest.NewRecorder()
		server.Handler().ServeHTTP(recorder, r)
		if r.URL.Path == "/api/endpoints" {
			reports.Add(1)
			if recorder.Code == http.StatusTooManyRequests {
				refused.Add(1)
			}
		}
		for name, values := range recorder.Header() {
			w.Header()[name] = values
		}
		w.WriteHeader(recorder.Code)
		w.Write(recorder.Body.Bytes())
	}))
	defer ts.Close()
	d := endpointReportDaemon(t, ts.URL)
	d.cc = &controlclient.Client{Base: ts.URL, NodeID: node.NodeID, Token: node.NodeToken}
	var clock endpointClock
	clock.install(d)

	// One minute of a different list every three seconds, all of it inside
	// one instant of the control plane's own clock: only its burst is there.
	for round := 0; round < 20; round++ {
		d.reportEndpoints(context.Background(), []string{fmt.Sprintf("192.0.2.1:%d", 40000+round)})
		clock.at = clock.at.Add(3 * time.Second)
	}
	if refused.Load() != 0 {
		t.Fatalf("the control plane refused %d of %d endpoint reports", refused.Load(), reports.Load())
	}
	if sent := reports.Load(); sent == 0 || sent > 4 {
		t.Fatalf("one minute of flapping sent %d changed reports", sent)
	}
	if st := d.Status(); st.LastError != "" {
		t.Fatalf("flapping endpoints are shown as an error: %q", st.LastError)
	}
	// Once the endpoints hold still the current list is reported.
	clock.at = clock.at.Add(time.Minute)
	final := []string{"192.0.2.9:41641", "198.51.100.7:41641"}
	d.reportEndpoints(context.Background(), []string{final[1], final[0]})
	m, err := store.Map(node.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.Self.Endpoints, final) {
		t.Fatalf("the control plane holds %v after the endpoints settled on %v", m.Self.Endpoints, final)
	}
}

// limitedControl refuses endpoint reports the way the control plane's
// per-device limit does, and counts everything else it is asked.
type limitedControl struct {
	*httptest.Server
	answer  atomic.Int32 // status for endpoint reports; 0 accepts
	reports atomic.Int32
	others  atomic.Int32
}

func newLimitedControl(t *testing.T) *limitedControl {
	t.Helper()
	c := &limitedControl{}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.URL.Path != "/api/endpoints" {
			c.others.Add(1)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		c.reports.Add(1)
		switch status := int(c.answer.Load()); status {
		case 0:
			w.Write([]byte(`{}`))
		case http.StatusTooManyRequests:
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(status)
			w.Write([]byte(`{"error":"endpoints changed too often; the last accepted endpoints are kept, retry later"}`))
		default:
			w.WriteHeader(status)
		}
	}))
	t.Cleanup(c.Close)
	return c
}

// A refused endpoint change is the control plane working as intended: the
// last accepted endpoints stay in force. It is not a connectivity failure to
// show the user, the wait it names must pass before the next report, and it
// says nothing about this device's authorization.
func TestRefusedEndpointChangeIsNotAnErrorAndIsNotRepeatedEarly(t *testing.T) {
	c := newLimitedControl(t)
	d := endpointReportDaemon(t, c.URL)
	var clock endpointClock
	clock.install(d)
	c.answer.Store(http.StatusTooManyRequests)
	d.reportEndpoints(context.Background(), []string{"192.0.2.1:40001"})
	if st := d.Status(); st.LastError != "" {
		t.Fatalf("a rate-limited endpoint report is shown as %q", st.LastError)
	}
	refusedAt := clock.at
	for _, later := range []time.Duration{3 * time.Second, 45 * time.Second, 59 * time.Second} {
		clock.at = refusedAt.Add(later)
		d.reportEndpoints(context.Background(), []string{fmt.Sprintf("192.0.2.1:%d", 40002+int(later/time.Second))})
	}
	if sent := c.reports.Load(); sent != 1 {
		t.Fatalf("asked to wait 60 seconds, the device reported %d times before that", sent)
	}
	c.answer.Store(0)
	clock.at = clock.at.Add(2 * time.Second)
	d.reportEndpoints(context.Background(), []string{"192.0.2.1:40099"})
	if sent := c.reports.Load(); sent != 2 {
		t.Fatalf("the report after the wait was not sent (%d reports)", sent)
	}
	if c.others.Load() != 0 {
		t.Fatalf("a refused endpoint report caused %d other control requests", c.others.Load())
	}
}

// The control plane answered: an earlier report's connectivity error is over.
func TestRefusedEndpointChangeEndsAnEarlierReportError(t *testing.T) {
	c := newLimitedControl(t)
	d := endpointReportDaemon(t, c.URL)
	var clock endpointClock
	clock.install(d)
	c.answer.Store(http.StatusBadGateway)
	d.reportEndpoints(context.Background(), []string{"192.0.2.1:40001"})
	if !strings.Contains(d.Status().LastError, "report endpoints") {
		t.Fatalf("failed report was not shown: %q", d.Status().LastError)
	}
	c.answer.Store(http.StatusTooManyRequests)
	clock.at = clock.at.Add(45 * time.Second)
	d.reportEndpoints(context.Background(), []string{"192.0.2.1:40002"})
	if st := d.Status(); st.LastError != "" {
		t.Fatalf("a rate-limited report left %q", st.LastError)
	}
}

// The 45 second report of an unchanged list is how the control plane sees
// the device alive. It is never a change and must never be held back.
func TestUnchangedEndpointsAreAlwaysReported(t *testing.T) {
	c := newLimitedControl(t)
	d := endpointReportDaemon(t, c.URL)
	var clock endpointClock
	clock.install(d)
	for round := 0; round < 20; round++ {
		d.reportEndpoints(context.Background(), []string{"192.0.2.1:40001", "198.51.100.7:40001"})
		clock.at = clock.at.Add(time.Second)
	}
	if sent := c.reports.Load(); sent != 20 {
		t.Fatalf("20 rounds of one endpoint list sent %d reports", sent)
	}
}
