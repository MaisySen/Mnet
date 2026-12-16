package controlclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type statusAsk struct{ query, id, token string }

// statusServer answers /api/join/status. headerForm says whether it reads the
// credential from the headers (a current server) or only from the address (a
// server from before the header form, which then sees no credential).
func statusServer(t *testing.T, headerForm bool) (*Client, *[]statusAsk) {
	t.Helper()
	var mu sync.Mutex
	asks := []statusAsk{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/join/status" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		asks = append(asks, statusAsk{r.URL.RawQuery, r.Header.Get("X-Node-ID"), r.Header.Get("X-Node-Token")})
		mu.Unlock()
		id, token := r.URL.Query().Get("node_id"), r.URL.Query().Get("token")
		if headerForm && r.Header.Get("X-Node-ID") != "" {
			id, token = r.Header.Get("X-Node-ID"), r.Header.Get("X-Node-Token")
		}
		if id != "fixture-node" || token != "fixture-token" {
			http.Error(w, `{"error":"unknown node or token"}`, http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"approved":true}`))
	}))
	t.Cleanup(ts.Close)
	return &Client{Base: ts.URL}, &asks
}

// The device credential travels in the same headers /api/map uses, never in
// the address, where proxies and server logs keep it.
func TestJoinStatusSendsTheCredentialInHeadersNotTheAddress(t *testing.T) {
	c, asks := statusServer(t, true)
	st, err := c.JoinStatus(context.Background(), "fixture-node", "fixture-token")
	if err != nil || !st.Approved {
		t.Fatalf("join status: %v %+v", err, st)
	}
	if len(*asks) != 1 {
		t.Fatalf("asked %d times", len(*asks))
	}
	a := (*asks)[0]
	if a.id != "fixture-node" || a.token != "fixture-token" {
		t.Fatalf("credential not in the headers: %+v", a)
	}
	if strings.Contains(a.query, "fixture-token") || strings.Contains(a.query, "token=") || strings.Contains(a.query, "node_id=") {
		t.Fatalf("credential in the address: %q", a.query)
	}
}

// JoinStatus never falls back to the address by itself: a Multies device's
// 401 means removed and is final.
func TestJoinStatusDoesNotRetryInTheAddress(t *testing.T) {
	c, asks := statusServer(t, false)
	_, err := c.JoinStatus(context.Background(), "fixture-node", "fixture-token")
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("an old server's refusal reads %v", err)
	}
	for _, a := range *asks {
		if strings.Contains(a.query, "token=") {
			t.Fatalf("credential sent in the address: %q", a.query)
		}
	}
}

// An invite-joined device that meets a server from before the header form is
// refused (401) and asks once more the old way.
func TestInviteJoinStatusAsksAnOldServerOnceInTheAddress(t *testing.T) {
	c, asks := statusServer(t, false)
	st, err := c.InviteJoinStatus(context.Background(), "fixture-node", "fixture-token")
	if err != nil || !st.Approved {
		t.Fatalf("old server not asked the old way: %v %+v", err, st)
	}
	if len(*asks) != 2 || strings.Contains((*asks)[0].query, "token=") || !strings.Contains((*asks)[1].query, "token=fixture-token") {
		t.Fatalf("expected the header form then the address form once: %+v", *asks)
	}
}

// A current server answers the header form, so the address form is never used.
func TestInviteJoinStatusUsesOnlyHeadersWithACurrentServer(t *testing.T) {
	c, asks := statusServer(t, true)
	if _, err := c.InviteJoinStatus(context.Background(), "fixture-node", "fixture-token"); err != nil {
		t.Fatal(err)
	}
	if len(*asks) != 1 || strings.Contains((*asks)[0].query, "token=") {
		t.Fatalf("a current server was asked in the address: %+v", *asks)
	}
}

// A refusal of both forms is the refusal: the second 401 is returned once.
func TestInviteJoinStatusRefusedBothWaysIsUnauthorized(t *testing.T) {
	c, asks := statusServer(t, false)
	_, err := c.InviteJoinStatus(context.Background(), "fixture-node", "wrong-token")
	if !errors.Is(err, ErrUnauthorized) || len(*asks) != 2 {
		t.Fatalf("refused both ways: %v after %d asks", err, len(*asks))
	}
}
