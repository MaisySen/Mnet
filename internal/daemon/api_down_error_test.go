package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// Down retires the startup it cancels. That worker's cancellation result is
// not a startup failure: published as LastError it made status show an error
// after an ordinary Down and made `mnet wait` report a failed startup.
func TestLocalAPIDownDoesNotPublishCanceledStartupAsError(t *testing.T) {
	for _, phase := range []string{"joining", "waiting-approval"} {
		t.Run(phase, func(t *testing.T) {
			entered := make(chan struct{}, 1)
			release := make(chan struct{})
			control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if phase == "waiting-approval" {
					json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "pending", NodeToken: "fixture", ApprovalURL: "https://control.example/join/approve"})
					return
				}
				select {
				case entered <- struct{}{}:
				default:
				}
				select {
				case <-r.Context().Done():
				case <-release:
				}
			}))
			defer control.Close()
			defer close(release)
			d, err := New(Config{StateDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			d.mu.Lock()
			generation := d.stopGeneration
			d.mu.Unlock()
			worker := make(chan struct{})
			go func() {
				defer close(worker)
				d.runLocalUp(localUpRequest{Server: control.URL, Network: "fixture"}, generation)
			}()
			deadline := time.Now().Add(5 * time.Second)
			for d.Status().Status != phase && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if phase == "joining" {
				select {
				case <-entered:
				case <-time.After(5 * time.Second):
					t.Fatal("startup did not reach control fixture")
				}
			}
			if d.Status().Status != phase {
				t.Fatalf("startup did not reach %s", phase)
			}
			d.Down()
			select {
			case <-worker:
			case <-time.After(5 * time.Second):
				t.Fatal("canceled startup worker did not finish")
			}
			if st := d.Status(); st.Status != "down" || st.LastError != "" {
				t.Fatalf("Down of an admitted startup left status %q error %q", st.Status, st.LastError)
			}
		})
	}
}

// A startup that fails by itself still reports its error.
func TestLocalAPIStartupFailureStillPublishesError(t *testing.T) {
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "missing", http.StatusNotFound)
	}))
	defer control.Close()
	d, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.runLocalUp(localUpRequest{Server: control.URL, Network: "fixture"}, d.stopGeneration)
	if st := d.Status(); st.Status != "down" || st.LastError != fmt.Sprintf("up: join: control: http %d", http.StatusNotFound) {
		t.Fatalf("failed startup status %q error %q", st.Status, st.LastError)
	}
}
