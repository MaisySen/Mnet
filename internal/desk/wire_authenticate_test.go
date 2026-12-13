package desk

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A recipient that waits past strangers must tell "not the pinned primary"
// apart from "the pinned primary, which then failed". Authenticate proves the
// key and nothing else: it consumes no approval and creates no backend, and a
// stranger's attempt leaves the approval usable by the pinned primary.
func TestApprovalAuthenticateSeparatesStrangerFromPinnedPrimary(t *testing.T) {
	layout, binding, primary, recipient := pairTransportFixture(t)
	var created atomic.Int32
	backend := &ownedFixture{}
	approval, err := NewApproval(binding, layout, func() bool { return true }, func(func() bool) (NativeInput, error) { created.Add(1); return backend, nil })
	if err != nil {
		t.Fatal(err)
	}
	foreign, _ := PairTestCertificate(t)
	strangerConn, serverConn := tlsFixturePair(t, foreign, recipient)
	go func() { _ = strangerConn.Handshake() }()
	if err := approval.Authenticate(serverConn); !errors.Is(err, ErrPeerNotAuthenticated) {
		t.Fatalf("a key the run did not pin authenticated: %v", err)
	}
	strangerConn.Close()
	serverConn.Close()
	if err := approval.Authenticate(nil); !errors.Is(err, ErrPeerNotAuthenticated) {
		t.Fatalf("absent TLS authenticated: %v", err)
	}
	if created.Load() != 0 || approval.used.Load() {
		t.Fatal("an unauthenticated attempt consumed the approval or created input")
	}

	clientConn, serverConn := tlsFixturePair(t, primary, recipient)
	connected := make(chan *PairClient, 1)
	go func() {
		client, _ := ConnectPair(clientConn, binding, layout, func() bool { return true })
		connected <- client
	}()
	if err := approval.Authenticate(serverConn); err != nil {
		t.Fatalf("the pinned primary did not authenticate: %v", err)
	}
	if created.Load() != 0 || approval.used.Load() {
		t.Fatal("authentication alone consumed the approval or created input")
	}
	served := make(chan error, 1)
	go func() { served <- approval.ServePair(serverConn) }()
	var client *PairClient
	select {
	case client = <-connected:
	case <-time.After(5 * time.Second):
		t.Fatal("pair did not become ready")
	}
	if client == nil {
		t.Fatal("the pinned primary was refused after authenticating")
	}
	if err := client.Release(); err != nil {
		t.Fatal(err)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	if created.Load() != 1 || backend.released != 1 {
		t.Fatalf("backend created %d, released %d", created.Load(), backend.released)
	}
}

// ServePair reports the same distinction for callers that do not pre-check.
func TestServePairMarksUnauthenticatedPeer(t *testing.T) {
	layout, binding, _, recipient := pairTransportFixture(t)
	approval, err := NewApproval(binding, layout, func() bool { return true }, func(func() bool) (NativeInput, error) { return &ownedFixture{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	foreign, _ := PairTestCertificate(t)
	strangerConn, serverConn := tlsFixturePair(t, foreign, recipient)
	defer strangerConn.Close()
	go func() { _ = strangerConn.Handshake() }()
	err = approval.ServePair(serverConn)
	if !errors.Is(err, ErrPeerNotAuthenticated) || approval.used.Load() {
		t.Fatalf("stranger not marked unauthenticated: %v", err)
	}
	if strings.Contains(err.Error(), "\n") {
		t.Fatalf("refusal is not one line: %q", err)
	}
}
