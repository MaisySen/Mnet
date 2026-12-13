package controlclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// A caller that retries must tell "the control plane was not reached" from
// "the control plane decided". Only the first may be retried unattended.
func TestUnreachableSeparatesOutageFromDecision(t *testing.T) {
	for status, want := range map[int]bool{
		400: false, 401: false, 403: false, 404: false, 409: false, 301: false, 307: false,
		408: true, 429: true, 500: true, 502: true, 503: true, 504: true,
	} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
			defer srv.Close()
			_, err := (&Client{Base: srv.URL}).Join(context.Background(), netmap.JoinRequest{})
			if err == nil {
				t.Fatal("status accepted")
			}
			if got := Unreachable(fmt.Errorf("up: join: %w", err)); got != want {
				t.Fatalf("http %d: unreachable=%v, want %v (%v)", status, got, want, err)
			}
			if err.Error() != fmt.Sprintf("control: http %d", status) && status != 401 && status != 403 {
				t.Fatalf("status text changed: %v", err)
			}
		})
	}
	refused := httptest.NewServer(http.NotFoundHandler())
	base := refused.URL
	refused.Close()
	_, err := (&Client{Base: base}).Join(context.Background(), netmap.JoinRequest{})
	if err == nil || !Unreachable(err) {
		t.Fatalf("refused connection is an outage: %v", err)
	}
	// An intermediary answered in the control plane's place.
	portal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>sign in to this network</html>")) }))
	defer portal.Close()
	_, err = (&Client{Base: portal.URL}).Join(context.Background(), netmap.JoinRequest{})
	if err == nil || !Unreachable(err) {
		t.Fatalf("a reply that is not the control plane's is an outage: %v", err)
	}
	// The control plane answered, with something this client must not accept.
	incomplete := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"approved":true}`)) }))
	defer incomplete.Close()
	_, err = (&Client{Base: incomplete.URL}).Join(context.Background(), netmap.JoinRequest{})
	if err == nil || Unreachable(err) {
		t.Fatalf("an incomplete credential is a decision, not an outage: %v", err)
	}
	// A request the caller canceled was not an outage, and no error is not one.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = (&Client{Base: portal.URL}).Join(canceled, netmap.JoinRequest{})
	if err == nil || Unreachable(err) || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation classified as an outage: %v", err)
	}
	if Unreachable(nil) || Unreachable(errors.New("need --server")) || Unreachable(ErrUnauthorized) || Unreachable(ErrForbidden) {
		t.Fatal("a local or authorization failure classified as an outage")
	}
}
