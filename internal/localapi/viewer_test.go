package localapi

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func validCapability(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == 32
}

// prepared is the daemon's start: the full capability, then the viewer one.
func prepared(t *testing.T, dir string) *Capabilities {
	t.Helper()
	c, err := Prepare(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RefreshViewer(); err != nil {
		t.Fatal(err)
	}
	if !validCapability(c.Full()) || !viewerMatches(c.Full(), c.Viewer()) {
		t.Fatal("capabilities are not a full one and a viewer one made for it")
	}
	return c
}

func viewerOnDisk(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(viewerTokenPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The read-only capability lives and dies with the full one: stable while
// the full token is, new whenever the full token is new, never equal to it.
func TestViewerTokenLifecycleFollowsTheFullToken(t *testing.T) {
	dir := t.TempDir()
	first := prepared(t, dir)
	if first.Viewer() == first.Full() || len(first.Viewer()) != 128 {
		t.Fatal("viewer capability is not a distinct 256-bit value with its binding")
	}
	again := prepared(t, dir)
	if again.Full() != first.Full() || again.Viewer() != first.Viewer() {
		t.Fatal("capabilities not stable")
	}
	if full, err := ReadToken(dir); err != nil || full != first.Full() {
		t.Fatal("full capability not readable", err)
	}
	if viewer, err := ReadViewerToken(dir); err != nil || viewer != first.Viewer() {
		t.Fatal("viewer capability not readable", err)
	}
	if full, err := EnsureToken(dir); err != nil || full != first.Full() || viewerOnDisk(t, dir) != first.Viewer() {
		t.Fatal("EnsureToken changed a capability", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(viewerTokenPath(dir))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("viewer capability is not owner-only like the full one", err)
		}
	}

	// An operator removes the full token to make a new one. The old viewer
	// value was made for the old full one: it is read, found not to belong,
	// and replaced, so no reader of the old pair keeps any access.
	if err := os.Remove(tokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	second := prepared(t, dir)
	if second.Full() == first.Full() || second.Viewer() == first.Viewer() || viewerOnDisk(t, dir) != second.Viewer() {
		t.Fatal("viewer capability outlived the full one it was made with")
	}
	// EnsureToken, as the tests of other packages use it, rotates the same way.
	if err := os.Remove(tokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	full, err := EnsureToken(dir)
	if err != nil || full == second.Full() || !viewerMatches(full, viewerOnDisk(t, dir)) {
		t.Fatal("EnsureToken left a viewer capability of the previous full one", err)
	}

	// A daemon from before the viewer capability left only the full token.
	if err := os.Remove(viewerTokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	third := prepared(t, dir)
	if third.Full() != full {
		t.Fatal("full capability changed while adding the viewer one")
	}

	// A damaged viewer token authenticates nobody. It grants nothing a new
	// one does not, so it is replaced; the full token is kept. That includes
	// a copy of the full token, which is never made readable to the session.
	for _, damaged := range []string{"", "short", strings.Repeat("z", 128), strings.Repeat("a", 129), strings.Repeat("a", 128), third.Full()} {
		if err := os.WriteFile(viewerTokenPath(dir), []byte(damaged), 0600); err != nil {
			t.Fatal(err)
		}
		replaced := prepared(t, dir)
		if replaced.Full() != third.Full() || viewerOnDisk(t, dir) != replaced.Viewer() {
			t.Fatalf("damaged viewer capability %q not replaced by a valid one", damaged)
		}
	}

	// A damaged full token still fails closed, and the viewer one is left.
	viewerBefore := viewerOnDisk(t, dir)
	if err := os.WriteFile(tokenPath(dir), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if c, err := Prepare(dir); err == nil || c != nil {
		t.Fatal("damaged full capability accepted")
	}
	if viewerOnDisk(t, dir) != viewerBefore {
		t.Fatal("refused start changed the viewer capability")
	}
}

// Whatever is wrong with the viewer file, the full capability and so the
// local API are not held up by it. What cannot be read is not replaced;
// it authenticates nothing until it can be checked.
func TestViewerTokenProblemsNeverStopTheFullCapability(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(viewerTokenPath(dir), 0700); err != nil {
		t.Fatal(err)
	}
	c, err := Prepare(dir)
	if err != nil {
		t.Fatal("a directory at the viewer path stopped the full capability:", err)
	}
	if err := c.RefreshViewer(); err == nil || !strings.Contains(err.Error(), viewerTokenPath(dir)) {
		t.Fatalf("viewer problem not reported with its file: %v", err)
	}
	if c.Viewer() != "" {
		t.Fatal("an unusable viewer file left a viewer capability in place")
	}
	if full, err := ReadToken(dir); err != nil || full != c.Full() {
		t.Fatal("full capability not published", err)
	}
	if info, err := os.Stat(viewerTokenPath(dir)); err != nil || !info.IsDir() {
		t.Fatal("an unreadable viewer path was replaced")
	}
	// The retry only ever touches the viewer file: a full token the operator
	// removed to rotate at the next start is not made again here.
	if err := os.Remove(tokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(viewerTokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	if err := c.RefreshViewer(); err != nil {
		t.Fatal(err)
	}
	if !viewerMatches(c.Full(), c.Viewer()) || viewerOnDisk(t, dir) != c.Viewer() {
		t.Fatal("retry did not make the viewer capability")
	}
	if _, err := os.Lstat(tokenPath(dir)); !os.IsNotExist(err) {
		t.Fatal("the viewer retry wrote a full capability", err)
	}
}

func TestViewerTokenLinkRefused(t *testing.T) {
	dir := t.TempDir()
	prepared(t, dir)
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte(strings.Repeat("a", 128)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(viewerTokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, viewerTokenPath(dir)); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := ReadViewerToken(dir); err == nil {
		t.Fatal("linked viewer capability read")
	}
	c, err := Prepare(dir)
	if err != nil {
		t.Fatal("a link at the viewer path stopped the full capability:", err)
	}
	if err := c.RefreshViewer(); err == nil || c.Viewer() != "" || !strings.Contains(err.Error(), viewerTokenPath(dir)) {
		t.Fatalf("linked viewer capability accepted or not named: %v", err)
	}
	// A new full token must not write through the link either.
	if err := os.Remove(tokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	if c, err = Prepare(dir); err != nil {
		t.Fatal(err)
	}
	if err := c.RefreshViewer(); err == nil || c.Viewer() != "" {
		t.Fatal("viewer capability replaced through a link")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != strings.Repeat("a", 128) {
		t.Fatal("link target changed", err)
	}
}

// The scope is decided in front of every route: a handler never sees a
// viewer request it was not meant for, whatever the method or path spelling.
func TestViewerScopeIsDecidedBeforeTheHandler(t *testing.T) {
	c := prepared(t, t.TempDir())
	full, viewer := c.Full(), c.Viewer()
	var reached []string
	var readOnly bool
	h := RequireTokens(full, c.Viewer, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = append(reached, r.Method+" "+r.URL.Path)
		readOnly = ReadOnly(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	for _, tc := range []struct {
		method, target, credential string
		header                     [2]string
		want                       int
	}{
		{"GET", "/localapi/status", viewer, [2]string{}, 200},
		{"GET", "/localapi/session-peers", viewer, [2]string{}, 200},
		{"GET", "/localapi/status?verbose=1", viewer, [2]string{}, 200},
		{"GET", "http://127.0.0.1:47373/localapi/status", viewer, [2]string{}, 200},
		{"HEAD", "/localapi/status", viewer, [2]string{}, 403},
		{"POST", "/localapi/status", viewer, [2]string{}, 403},
		{"PUT", "/localapi/session-peers", viewer, [2]string{}, 403},
		{"OPTIONS", "*", viewer, [2]string{}, 403},
		{"GET", "/localapi/up", viewer, [2]string{}, 403},
		{"POST", "/localapi/up", viewer, [2]string{}, 403},
		{"POST", "/localapi/down", viewer, [2]string{}, 403},
		{"POST", "/localapi/leave", viewer, [2]string{}, 403},
		{"POST", "/localapi/down", viewer, [2]string{"X-HTTP-Method-Override", "GET"}, 403},
		{"GET", "/localapi/down", viewer, [2]string{"X-HTTP-Method-Override", "POST"}, 403},
		{"GET", "/localapi/not-a-route", viewer, [2]string{}, 403},
		{"GET", "/localapi/status/", viewer, [2]string{}, 403},
		{"GET", "/localapi/status/../up", viewer, [2]string{}, 403},
		{"GET", "/localapi/session-peers/../down", viewer, [2]string{}, 403},
		{"GET", "//localapi/status", viewer, [2]string{}, 403},
		{"GET", "/localapi/./status", viewer, [2]string{}, 403},
		{"GET", "/localapi%2Fstatus", viewer, [2]string{}, 403},
		{"GET", "/localapi/session%2Dpeers", viewer, [2]string{}, 403},
		{"GET", "/LOCALAPI/STATUS", viewer, [2]string{}, 403},
		{"GET", "/localapi/status", viewer, [2]string{"Origin", "http://127.0.0.1:47373"}, 403},
		{"GET", "/localapi/status", viewer, [2]string{"Sec-Fetch-Site", "same-origin"}, 403},
		{"GET", "/localapi/status", viewer + "0", [2]string{}, 401},
		{"GET", "/localapi/status", viewer[:64], [2]string{}, 401},
		{"GET", "/localapi/status", "", [2]string{}, 401},
		{"POST", "/localapi/down", full, [2]string{}, 200},
		{"GET", "/localapi/not-a-route", full, [2]string{}, 200},
	} {
		t.Run(tc.method+" "+tc.target, func(t *testing.T) {
			reached, readOnly = nil, false
			r := httptest.NewRequest(tc.method, tc.target, nil)
			if tc.credential != "" {
				r.Header.Set(TokenHeader, tc.credential)
			}
			if tc.header[0] != "" {
				r.Header.Set(tc.header[0], tc.header[1])
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != tc.want || (len(reached) == 1) != (tc.want == 200) {
				t.Fatalf("status %d, reached %v", rec.Code, reached)
			}
			if tc.want == 200 && readOnly != (tc.credential == viewer) {
				t.Fatalf("read-only scope %v for this credential", readOnly)
			}
			if tc.want == 403 && tc.header[0] != "Origin" && tc.header[0] != "Sec-Fetch-Site" && !strings.Contains(rec.Body.String(), "this needs an administrator: run the command elevated") {
				t.Fatalf("scope refusal does not say what to do: %q", rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), full) || strings.Contains(rec.Body.String(), viewer) {
				t.Fatal("capability echoed in a response")
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("response may be cached")
			}
		})
	}
	// No viewer capability now, or none at all: an empty header or the old
	// viewer value is not a match for it.
	for _, h := range []http.Handler{
		RequireToken(full, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })),
		RequireTokens(full, func() string { return "" }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })),
	} {
		for _, credential := range []string{"", viewer} {
			r := httptest.NewRequest("GET", "/localapi/status", nil)
			r.Header.Set(TokenHeader, credential)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("credential %q accepted without a viewer capability: %d", credential, rec.Code)
			}
		}
	}
}

// recorded is a transport whose base answers everything and keeps the
// capability each request was sent with.
func recorded(dir string) (transport Transport, sent *[]string) {
	sent = new([]string)
	return Transport{StateDir: dir, Base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		*sent = append(*sent, r.Header.Get(TokenHeader))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}")), Header: make(http.Header)}, nil
	})}, sent
}

func try(transport Transport, method, target string) error {
	r, _ := http.NewRequest(method, target, strings.NewReader("{}"))
	resp, err := transport.RoundTrip(r)
	if err == nil {
		resp.Body.Close()
	}
	return err
}

// failsClosed checks that nothing at all is sent, though the viewer
// capability can be read, and that the refusal names no path or capability.
func failsClosed(t *testing.T, dir, full string, want error) {
	t.Helper()
	viewer, err := ReadViewerToken(dir)
	if err != nil {
		t.Fatal("the viewer capability cannot be read: the check proves nothing", err)
	}
	transport, sent := recorded(dir)
	for _, tc := range [][2]string{{"GET", "http://mnetd/localapi/status"}, {"GET", "http://127.0.0.1:47373/localapi/session-peers"}, {"POST", "http://mnetd/localapi/down"}} {
		if err := try(transport, tc[0], tc[1]); err != want {
			t.Fatalf("%s %s: %v, want %v", tc[0], tc[1], err, want)
		}
	}
	if len(*sent) != 0 {
		t.Fatal("a request was sent with a capability")
	}
	if _, err := ReadToken(dir); err == nil || strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), full) || strings.Contains(err.Error(), viewer) {
		t.Fatalf("the reader accepted the file, or its error names a path or a capability: %v", err)
	}
}

// The full capability is used whenever it can be read. One that is damaged,
// missing or not a plain file is a broken setup, not a lack of rights: it is
// reported, and never made up for with the read-only capability.
func TestTransportPrefersTheFullTokenAndFailsClosed(t *testing.T) {
	dir := t.TempDir()
	c := prepared(t, dir)
	transport, sent := recorded(dir)
	for _, tc := range [][2]string{{"POST", "http://mnetd/localapi/down"}, {"GET", "http://mnetd/localapi/status"}} {
		if err := try(transport, tc[0], tc[1]); err != nil {
			t.Fatal(err)
		}
	}
	if len(*sent) != 2 || (*sent)[0] != c.Full() || (*sent)[1] != c.Full() {
		t.Fatal("full capability not preferred")
	}

	path := tokenPath(dir)
	replace := func(t *testing.T, put func() error) {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if err := put(); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("damaged", func(t *testing.T) {
		replace(t, func() error { return os.WriteFile(path, []byte("damaged"), 0600) })
		failsClosed(t, dir, c.Full(), ErrDamagedCredential)
	})
	t.Run("missing", func(t *testing.T) {
		replace(t, func() error { return nil })
		failsClosed(t, dir, c.Full(), ErrCredential)
	})
	t.Run("directory", func(t *testing.T) {
		replace(t, func() error { return os.Mkdir(path, 0700) })
		failsClosed(t, dir, c.Full(), ErrCredential)
	})
	t.Run("link", func(t *testing.T) {
		target := filepath.Join(dir, "target")
		if err := os.WriteFile(target, []byte(c.Full()), 0600); err != nil {
			t.Fatal(err)
		}
		replace(t, func() error { return nil })
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		failsClosed(t, dir, c.Full(), ErrCredential)
	})
}

// The retry logs what kind of failure keeps the viewer capability away, once
// per kind, and the recovery: a failure whose details change from try to try,
// such as a temporary file name, is still the same failure.
func TestKeepViewerLogsEachKindOfFailureOnce(t *testing.T) {
	c := prepared(t, t.TempDir())
	good := c.Viewer()
	c.viewer.Store(nil)
	tries := []error{
		viewerFail(viewerUnreplaced, errors.New("rename .mnet-private-1 local-api-viewer-token: Access is denied.")),
		viewerFail(viewerUnreplaced, errors.New("rename .mnet-private-2 local-api-viewer-token: Access is denied.")),
		viewerFail(viewerUnreplaced, errors.New("rename .mnet-private-3 local-api-viewer-token: Access is denied.")),
		viewerFail(viewerUnread, errors.New("local API token unavailable")),
		viewerFail(viewerUnread, errors.New("local API token unavailable")),
		nil,
	}
	done := make(chan struct{})
	c.refresh = func() error {
		err := tries[0]
		tries = tries[1:]
		if err == nil {
			c.viewer.Store(&good)
			close(done)
		}
		return err
	}
	var logged []string
	var mu sync.Mutex
	ctx, cancel := context.WithCancel(context.Background())
	kept := make(chan struct{})
	go func() {
		defer close(kept)
		c.KeepViewer(ctx, time.Millisecond, func(format string, args ...any) {
			mu.Lock()
			logged = append(logged, fmt.Sprintf(format, args...))
			mu.Unlock()
		})
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("retries did not run")
	}
	time.Sleep(20 * time.Millisecond) // a few ticks with a value: no more tries
	cancel()
	<-kept
	mu.Lock()
	defer mu.Unlock()
	if len(logged) != 3 || !strings.Contains(logged[0], viewerUnreplaced) || !strings.Contains(logged[1], viewerUnread) || !strings.Contains(logged[2], "available again") {
		t.Fatalf("logged %q", logged)
	}
	if len(tries) != 0 {
		t.Fatal("tries left over")
	}
}

// KeepViewer stops with its context, between tries and after one that
// blocked, without another try.
func TestKeepViewerStopsWithItsContext(t *testing.T) {
	c := prepared(t, t.TempDir())
	c.viewer.Store(nil)
	entered, release := make(chan struct{}), make(chan struct{})
	calls := 0
	c.refresh = func() error {
		calls++
		if calls == 1 {
			close(entered)
			<-release
		}
		return viewerFail(viewerUnread, errors.New("held"))
	}
	ctx, cancel := context.WithCancel(context.Background())
	kept := make(chan struct{})
	logged := 0
	go func() {
		defer close(kept)
		c.KeepViewer(ctx, time.Hour, func(string, ...any) { logged++ })
	}()
	<-entered
	cancel()
	close(release)
	select {
	case <-kept:
	case <-time.After(10 * time.Second):
		t.Fatal("KeepViewer did not stop with its context")
	}
	if calls != 1 || logged != 0 {
		t.Fatalf("after cancel: %d tries, %d log lines", calls, logged)
	}
	// Waiting between tries, it stops at once too.
	ctx, cancel = context.WithCancel(context.Background())
	kept = make(chan struct{})
	go func() {
		defer close(kept)
		c.KeepViewer(ctx, time.Hour, func(string, ...any) {})
	}()
	time.Sleep(10 * time.Millisecond)
	cancel()
	select {
	case <-kept:
	case <-time.After(10 * time.Second):
		t.Fatal("KeepViewer did not stop while waiting")
	}
}

// A try that finds its context over, for example after a file operation that
// blocked across the daemon's stop, changes nothing on disk any more.
func TestViewerRefreshWritesNothingOnceStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name    string
		prepare func(path string) error
	}{
		{"none yet", os.Remove},
		{"another daemon's value", func(path string) error { return os.WriteFile(path, []byte(strings.Repeat("a", 128)), 0600) }},
		{"this daemon's value", func(string) error { return nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			c := prepared(t, dir)
			if err := tc.prepare(viewerTokenPath(dir)); err != nil {
				t.Fatal(err)
			}
			look := func() string {
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				var seen strings.Builder
				for _, e := range entries {
					b, err := os.ReadFile(filepath.Join(dir, e.Name()))
					if err != nil {
						t.Fatal(err)
					}
					fmt.Fprintf(&seen, "%s=%s\n", e.Name(), b)
				}
				return seen.String()
			}
			before := look()
			if err := c.refreshContext(ctx); !errors.Is(err, context.Canceled) || c.Viewer() != "" {
				t.Fatalf("a try after the stop: %v", err)
			}
			if after := look(); after != before {
				t.Fatalf("a try after the stop wrote: %q became %q", before, after)
			}
		})
	}
}
