package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/session"
)

// A host that answers the hello with a refusal has made its decision. `mnet
// session connect` treated that like a lost transport and redialed forever,
// asking an attended host again on every attempt. The refusal must end the
// run with the host's reason; only a failed transport is redialed.
func TestSessionConnectStopsAfterExplicitHostRefusal(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var asked atomic.Int32
	go func() {
		for {
			_, err := session.Listen(ln, "host", func(session.Hello, net.Addr) (bool, string) {
				asked.Add(1)
				return false, "local viewing approval unavailable, declined or retired"
			})
			if errors.Is(err, net.ErrClosed) {
				return
			}
		}
	}()
	peer := daemon.SessionPeer{Name: "host", IPv4: "127.0.0.1", PublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}
	lookup := func() ([]daemon.SessionPeer, error) { return []daemon.SessionPeer{peer}, nil }
	dial := func(ctx context.Context) (*session.Mux, error) {
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			return nil, err
		}
		return dialAuthorizedCLIContext(ctx, conn, "viewer", 5*time.Second, peer, lookup)
	}
	pauses := 0
	pause := func(context.Context, time.Duration) bool { pauses++; return pauses < 4 }
	var out bytes.Buffer
	err = sessionConnectLoop(context.Background(), &out, dial, func() bool { return false }, pause, func(m *session.Mux) bool {
		m.Close()
		t.Error("a refused session was served")
		return false
	})
	var refused *session.RefusedError
	if !errors.As(err, &refused) || refused.Reason != "local viewing approval unavailable, declined or retired" {
		t.Fatalf("refusal was not the run's result: %v (output %q)", err, out.String())
	}
	if !strings.Contains(sessionConnectFailure(err), "refused") || !strings.Contains(sessionConnectFailure(err), refused.Reason) {
		t.Fatalf("unclear refusal message: %q", sessionConnectFailure(err))
	}
	if asked.Load() != 1 || pauses != 0 {
		t.Fatalf("host was asked %d time(s) with %d redial wait(s); want one request and no redial", asked.Load(), pauses)
	}
	if strings.Contains(out.String(), "reconnecting") {
		t.Fatalf("refusal announced a reconnect: %q", out.String())
	}
}

// A transport that fails before the host answers is still redialed, and the
// established session is served once the host is reachable again.
func TestSessionConnectRedialsAfterTransportFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	hosted := make(chan *session.Mux, 1)
	go func() {
		// First attempt: the socket dies before any hello reply.
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		conn.Close()
		m, _ := session.Listen(ln, "host", func(session.Hello, net.Addr) (bool, string) { return true, "" })
		hosted <- m
	}()
	peer := daemon.SessionPeer{Name: "host", IPv4: "127.0.0.1", PublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}
	lookup := func() ([]daemon.SessionPeer, error) { return []daemon.SessionPeer{peer}, nil }
	dials := 0
	dial := func(ctx context.Context) (*session.Mux, error) {
		dials++
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			return nil, err
		}
		return dialAuthorizedCLIContext(ctx, conn, "viewer", 5*time.Second, peer, lookup)
	}
	pauses, served := 0, 0
	var out bytes.Buffer
	err = sessionConnectLoop(context.Background(), &out, dial, func() bool { return false }, func(context.Context, time.Duration) bool { pauses++; return pauses < 4 }, func(m *session.Mux) bool {
		served++
		m.Close()
		return false
	})
	if err != nil || dials != 2 || pauses != 1 || served != 1 {
		t.Fatalf("err=%v dials=%d pauses=%d served=%d output=%q", err, dials, pauses, served, out.String())
	}
	if !strings.Contains(out.String(), "session connect failed") || !strings.Contains(out.String(), "reconnecting in 500ms") {
		t.Fatalf("transport failure not reported as a retry: %q", out.String())
	}
	if m := <-hosted; m != nil {
		m.Close()
	}
}
