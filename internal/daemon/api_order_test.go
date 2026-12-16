package daemon

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/localapi"
)

type downBeforeAcknowledgement struct {
	*httptest.ResponseRecorder
	stop func()
}

func (w *downBeforeAcknowledgement) Write(p []byte) (int, error) {
	w.stop()
	return w.ResponseRecorder.Write(p)
}

// whatAStartDid lists what a start left behind: a private key, saved
// routes, a last error, a status other than down.
func whatAStartDid(d *Daemon) []string {
	state := d.State()
	status := d.Status()
	var acted []string
	if state.PrivateKey != "" {
		acted = append(acted, "a private key exists")
	}
	if len(state.AdvertiseRoutes) != 0 {
		acted = append(acted, fmt.Sprintf("routes are saved %v", state.AdvertiseRoutes))
	}
	if status.LastError != "" {
		acted = append(acted, fmt.Sprintf("LastError is %q", status.LastError))
	}
	if status.Status != "down" {
		acted = append(acted, fmt.Sprintf("Status is %q", status.Status))
	}
	return acted
}

// upWithDownAtAcknowledgement sends a local Up through the authenticated
// handler and runs stop while the handler writes its acknowledgement.
func upWithDownAtAcknowledgement(t *testing.T, d *Daemon, body string, stop func()) {
	t.Helper()
	handler := d.localAPIHandler("fixture-capability")
	req := httptest.NewRequest(http.MethodPost, "http://mnetd/localapi/up", strings.NewReader(body))
	req.Header.Set(localapi.TokenHeader, "fixture-capability")
	var stopped bool
	writer := &downBeforeAcknowledgement{ResponseRecorder: httptest.NewRecorder(), stop: func() { stop(); stopped = true }}
	handler.ServeHTTP(writer, req)
	if writer.Code != http.StatusOK || !stopped {
		t.Fatal("did not complete Down at Up acknowledgement")
	}
}

func waitFor(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not happen", what)
	}
}

// An Up is acknowledged and its worker scheduled, and a Down completes
// before the worker runs: the worker must do nothing. The order is forced,
// not hoped for: the worker is held until Down has completed, and the
// checks run once the worker has finished. (An earlier version ran on one
// processor and slept 50 ms. On a loaded machine the scheduler could still
// run the worker first, which is the order of the next test, and it failed
// now and then for that reason only.)
func TestLocalAPIQueuedUpCannotRunAfterCompletedDown(t *testing.T) {
	for _, body := range []string{`{}`, `{"reset_routing":true}`, `{"advertise_routes":["10.8.0.0/24"]}`} {
		t.Run(body, func(t *testing.T) {
			d, err := New(Config{StateDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			held, finished := make(chan struct{}), make(chan struct{})
			d.testLocalUpScheduled = func() { <-held }
			d.testLocalUpFinished = func() { close(finished) }
			upWithDownAtAcknowledgement(t, d, body, d.Down)
			close(held) // Down has completed; now let the queued worker run
			waitFor(t, finished, "the queued worker finishing")
			if acted := whatAStartDid(d); len(acted) > 0 {
				t.Fatalf("queued startup acted after completed Down: %s", strings.Join(acted, "; "))
			}
		})
	}
}

// The other order: the worker runs before Down. That start was admitted,
// not queued, and Down ends it. Mnet ends and stays down; what the start
// did before Down stays, as for any start a Down ends (see
// TestLocalAPIDownCancelsAlreadyAdmittedStartup), such as a key and the
// start's own error. These are the effects the earlier, unforced version
// of the test above sometimes saw.
func TestLocalAPIStartBeforeDownEndsDown(t *testing.T) {
	for _, body := range []string{`{}`, `{"reset_routing":true}`, `{"advertise_routes":["10.8.0.0/24"]}`} {
		t.Run(body, func(t *testing.T) {
			d, err := New(Config{StateDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			finished := make(chan struct{})
			d.testLocalUpFinished = func() { close(finished) }
			upWithDownAtAcknowledgement(t, d, body, func() {
				waitFor(t, finished, "the worker finishing before Down")
				d.Down()
			})
			if status := d.Status().Status; status != "down" {
				t.Fatalf("Mnet is %q after Down", status)
			}
			// What it left depends on the platform: a key and the error of a
			// start with no target, or only the refusal of routes this
			// platform cannot serve.
			acted := whatAStartDid(d)
			if len(acted) == 0 {
				t.Fatal("the start did not run before Down")
			}
			t.Logf("left behind by the start that ran before Down: %s", strings.Join(acted, "; "))
		})
	}
}

func TestLocalAPIRetiredWorkerCannotOverwriteFreshAttempt(t *testing.T) {
	d, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	stale := d.stopGeneration
	d.Down()
	// The current generation still starts normally and exposes the existing
	// missing-target error. A late older request must not reset that result.
	d.runLocalUp(localUpRequest{}, d.stopGeneration)
	before := d.State()
	message := d.Status().LastError
	if before.PrivateKey == "" || !strings.Contains(message, "for the first join") {
		t.Fatal("fresh generation did not reach ordinary startup")
	}
	d.runLocalUp(localUpRequest{AdvertiseRoutes: []string{"10.8.0.0/24"}}, stale)
	if !reflect.DeepEqual(before, d.State()) || d.Status().LastError != message {
		t.Fatal("retired worker changed fresh attempt configuration/error")
	}
}

func TestLocalAPIDownCancelsAlreadyAdmittedStartup(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	api := httptest.NewServer(d.localAPIHandler("fixture-capability"))
	defer api.Close()
	post := func(path, body string) error {
		req, err := http.NewRequest(http.MethodPost, api.URL+path, strings.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set(localapi.TokenHeader, "fixture-capability")
		response, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
		if err != nil {
			return err
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("local API status%d", response.StatusCode)
		}
		return nil
	}
	if err := post("/localapi/up", fmt.Sprintf(`{"server":%q,"network":"fixture"}`, control.URL)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("startup did not reach control fixture")
	}
	identity := d.State()
	if identity.PrivateKey == "" || d.Status().Status != "joining" {
		t.Fatal("startup not admitted before Down")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- post("/localapi/down", "") }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Down waited for blocked enrollment")
	}
	if d.Status().Status != "down" || d.State().PrivateKey != identity.PrivateKey {
		t.Fatal("Down did not preserve stopped identity")
	}
}
