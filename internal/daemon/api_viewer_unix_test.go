//go:build !windows

package daemon

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fintex.au/mnet/internal/localapi"
)

// The bound server answers the viewer capability it wrote to disk, for the
// two reads only. A viewer path it cannot use does not stop it: it serves
// the full capability and makes the viewer one once it can.
func TestBoundLocalAPIServesTheViewerTokenOnDisk(t *testing.T) {
	dir := localAPITestDir(t)
	d, err := New(Config{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	d.viewerRetry = 20 * time.Millisecond
	blocked := filepath.Join(dir, "local-api-viewer-token")
	if err := os.Mkdir(blocked, 0o700); err != nil {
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
	full, err := localapi.ReadToken(dir)
	if err != nil {
		t.Fatal("full capability not published beside an unusable viewer path:", err)
	}
	network, addr := SocketPath(dir)
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	viewer := full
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
		t.Fatalf("full status beside an unusable viewer path: HTTP %d", got)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if viewer, err = localapi.ReadViewerToken(dir); err == nil && call(http.MethodGet, "/localapi/status") == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("viewer capability not made once its path was usable:", err)
		}
		time.Sleep(10 * time.Millisecond)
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
