package controlclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Leave is the device's request to be removed from its network. It carries
// the same credential headers as an endpoint report and nothing else.
func TestLeavePostsTheNodeCredentialAndNoBody(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.URL.Path != "/api/leave" || r.URL.RawQuery != "" {
			t.Errorf("leave request was %s %s", r.Method, r.URL)
		}
		if r.Header.Get("X-Node-ID") != "fixture-id" || r.Header.Get("X-Node-Token") != "fixture-token" {
			t.Error("leave request lacks the node credential headers")
		}
		if len(body) != 0 {
			t.Errorf("leave request carried a body of %d bytes", len(body))
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	c := &Client{Base: server.URL + "/", NodeID: "fixture-id", Token: "fixture-token"}
	if err := c.Leave(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("leave made %d requests", calls)
	}
}

// The daemon decides what to tell the owner from the class of the failure.
func TestLeaveReportsWhyTheServerWasNotTold(t *testing.T) {
	status := http.StatusUnauthorized
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(`{"error":"fixture-token is not known"}`))
	}))
	c := &Client{Base: server.URL, NodeID: "fixture-id", Token: "fixture-token"}
	if err := c.Leave(context.Background()); !errors.Is(err, ErrUnauthorized) || Unreachable(err) {
		t.Fatalf("a device the server no longer knows: %v", err)
	}
	status = http.StatusBadGateway
	if err := c.Leave(context.Background()); err == nil || !Unreachable(err) {
		t.Fatalf("a gateway failure: %v", err)
	}
	server.Close()
	err := c.Leave(context.Background())
	if err == nil || !Unreachable(err) {
		t.Fatalf("a server that is gone: %v", err)
	}
	if got := err.Error(); got != (transportError{}).Error() {
		t.Fatalf("transport failure text %q may carry request details", got)
	}
}
