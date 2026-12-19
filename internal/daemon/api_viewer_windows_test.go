//go:build windows

package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fintex.au/mnet/internal/localapi"
	"golang.org/x/sys/windows"
)

// Any program in the person's session may open the viewer file with no
// sharing and keep it open. The local API still starts, a rotation of the
// full capability still happens and is published, the old viewer value
// opens nothing, and the viewer capability comes back once the file is let go.
func TestPinnedViewerTokenDoesNotStopTheLocalAPI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	d := testDaemon(t)
	d.cfg.StateDir = dir
	earlier, _, err := d.prepareLocalAPI()
	if err != nil {
		t.Fatal(err)
	}
	if err := earlier.RefreshViewer(); err != nil {
		t.Fatal(err)
	}
	old := earlier.Viewer()

	name, err := windows.UTF16PtrFromString(filepath.Join(dir, "local-api-viewer-token"))
	if err != nil {
		t.Fatal(err)
	}
	pin, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	pinned := true
	release := func() {
		if pinned {
			pinned = false
			windows.CloseHandle(pin)
		}
	}
	defer release()
	// The operator rotates the full capability while the file is held.
	if err := os.Remove(filepath.Join(dir, "local-api-token")); err != nil {
		t.Fatal(err)
	}
	caps, handler, err := d.prepareLocalAPI()
	if err != nil {
		t.Fatal("a pinned viewer file stopped the local API:", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	kept := make(chan struct{})
	go func() {
		defer close(kept)
		caps.KeepViewer(ctx, 10*time.Millisecond, func(string, ...any) {})
	}()
	defer func() { cancel(); <-kept }()
	if full, err := localapi.ReadToken(dir); err != nil || full != caps.Full() || full == earlier.Full() {
		t.Fatal("rotated full capability not published", err)
	}
	call := func(method, credential string) int {
		request := httptest.NewRequest(method, "http://127.0.0.1:47373/localapi/status", nil)
		request.Header.Set(localapi.TokenHeader, credential)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder.Code
	}
	time.Sleep(50 * time.Millisecond) // several retries while held
	if caps.Viewer() != "" || call(http.MethodGet, old) != http.StatusUnauthorized {
		t.Fatal("the old viewer value opens the local API after rotation")
	}
	if call(http.MethodGet, caps.Full()) != http.StatusOK {
		t.Fatal("the full capability does not open the local API")
	}
	release()
	deadline := time.Now().Add(10 * time.Second)
	for caps.Viewer() == "" {
		if time.Now().After(deadline) {
			t.Fatal("viewer capability not back once the file was let go")
		}
		time.Sleep(10 * time.Millisecond)
	}
	viewer, err := localapi.ReadViewerToken(dir)
	if err != nil || viewer != caps.Viewer() || viewer == old {
		t.Fatal("a new viewer capability was not published", err)
	}
	if call(http.MethodGet, viewer) != http.StatusOK || call(http.MethodPost, viewer) != http.StatusForbidden || call(http.MethodGet, old) != http.StatusUnauthorized {
		t.Fatal("new viewer capability not scoped to reads, or the old one still opens")
	}
}
