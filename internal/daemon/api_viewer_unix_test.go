//go:build !windows

package daemon

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"fintex.au/mnet/internal/localapi"
)

// The bound server answers the viewer capability it wrote to disk, for the
// two reads only.
func TestBoundLocalAPIServesTheViewerTokenOnDisk(t *testing.T) {
	dir := localAPITestDir(t)
	d, err := New(Config{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan error, 1)
	done := make(chan error, 1)
	go func() { done <- d.ServeLocalAPIContext(ctx, ready) }()
	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no readiness")
	}
	viewer, err := localapi.ReadViewerToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	network, addr := SocketPath(dir)
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	call := func(method, path string) int {
		request, _ := http.NewRequest(method, "http://mnetd"+path, nil)
		request.Header.Set(localapi.TokenHeader, viewer)
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	if got := call(http.MethodGet, "/localapi/status"); got != http.StatusOK {
		t.Fatalf("viewer status: HTTP %d", got)
	}
	if got := call(http.MethodGet, "/localapi/session-peers"); got != http.StatusOK {
		t.Fatalf("viewer session peers: HTTP %d", got)
	}
	if got := call(http.MethodPost, "/localapi/down"); got != http.StatusForbidden {
		t.Fatalf("viewer down: HTTP %d", got)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("API did not stop")
	}
}
