//go:build linux

package main

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/desk"
)

type deskAcceptInput struct{ applied, released atomic.Int32 }

func (i *deskAcceptInput) Apply(desk.Input) error { i.applied.Add(1); return nil }
func (i *deskAcceptInput) Release() error         { i.released.Add(1); return nil }

type deskAcceptFixture struct {
	address   string
	binding   desk.Binding
	layout    *desk.Compiled
	primary   tls.Certificate
	recipient tls.Certificate
	input     *deskAcceptInput
	created   *atomic.Int32
	cancel    context.CancelFunc
	done      chan error
}

// startDeskAccept runs the recipient's production accept path on loopback
// with a recording input backend in place of the native one.
func startDeskAccept(t *testing.T) *deskAcceptFixture {
	t.Helper()
	primary, primaryKey := deskCertificateFixture(t)
	recipient, recipientKey := deskCertificateFixture(t)
	layout, err := desk.Compile(desk.Layout{Version: 1, Displays: []desk.Display{
		{ID: "source", Device: primaryKey, Width: 1000, Height: 1000, PixelWidth: 1000, PixelHeight: 1000},
		{ID: "target", Device: recipientKey, X: 1000, Width: 1000, Height: 1000, PixelWidth: 1000, PixelHeight: 1000},
	}})
	if err != nil {
		t.Fatal(err)
	}
	f := &deskAcceptFixture{layout: layout, primary: primary, recipient: recipient, input: &deskAcceptInput{}, created: &atomic.Int32{}, done: make(chan error, 1)}
	f.binding = desk.Binding{Run: strings.Repeat("a", 64), Primary: primaryKey, Recipient: recipientKey, Layout: layout.Fingerprint(), Keyboard: strings.Repeat("b", 64), Display: "target"}
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	approval, err := desk.NewApproval(f.binding, layout, func() bool { return ctx.Err() == nil }, func(func() bool) (desk.NativeInput, error) {
		f.created.Add(1)
		return f.input, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.address = listener.Addr().String()
	join := closeOnDeskContext(ctx, listener)
	go func() {
		f.done <- acceptDeskPair(ctx, listener, approval, deskRunTLS(recipient, true), io.Discard)
		listener.Close()
		join()
	}()
	t.Cleanup(cancel)
	return f
}

func (f *deskAcceptFixture) dial(t *testing.T) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", f.address, 2*time.Second)
	if err != nil {
		t.Fatalf("recipient no longer listening: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// strays makes the connections a port scan or a stranger would: one that
// sends non-TLS bytes, one that completes TLS with a key the run did not pin,
// and one that connects and stays silent.
func (f *deskAcceptFixture) strays(t *testing.T) {
	t.Helper()
	plain := f.dial(t)
	if _, err := plain.Write([]byte("GET / HTTP/1.0\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	plain.Close()
	foreign, _ := deskCertificateFixture(t)
	stranger := tls.Client(f.dial(t), deskRunTLS(foreign, false))
	_ = stranger.SetDeadline(time.Now().Add(3 * time.Second))
	if err := stranger.Handshake(); err == nil {
		// TLS itself accepts any client certificate; the pin is checked after.
		if _, err := stranger.Read(make([]byte, 1)); err == nil {
			t.Fatal("recipient answered a connection whose key it did not pin")
		}
	}
	stranger.Close()
	f.dial(t) // silent, left open
}

// The recipient accepted exactly one TCP connection, so the first thing to
// connect consumed the locally approved run: a port scan or any stray local or
// mesh connection ended it before the reviewed primary arrived. The run now
// keeps waiting until the pinned primary key authenticates. Connections that
// do not prove that key never reach the approval or create an input backend.
func TestDeskRecipientKeepsWaitingPastStrayConnections(t *testing.T) {
	f := startDeskAccept(t)
	f.strays(t)
	if f.created.Load() != 0 {
		t.Fatal("an unauthenticated connection created an input backend")
	}
	client, err := desk.ConnectPair(tls.Client(f.dial(t), deskRunTLS(f.primary, false)), f.binding, f.layout, func() bool { return true })
	if err != nil {
		t.Fatalf("the pinned primary was not served after stray connections: %v", err)
	}
	// Once the pinned key is proven the run stops listening: one pair only.
	deadline := time.Now().Add(2 * time.Second)
	for {
		probe, err := net.DialTimeout("tcp", f.address, 200*time.Millisecond)
		if err != nil {
			break
		}
		probe.Close()
		if time.Now().After(deadline) {
			t.Fatal("recipient kept listening after the pinned primary connected")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := client.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-f.done:
		if err != nil {
			t.Fatalf("completed run reported %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recipient did not finish after the primary stopped")
	}
	if f.created.Load() != 1 || f.input.released.Load() != 1 {
		t.Fatalf("input backend created %d time(s), released %d", f.created.Load(), f.input.released.Load())
	}
}

// Waiting past strangers grants them nothing: with only unauthenticated
// connections the run ends at its deadline or local stop as a cancellation,
// having created no input backend.
func TestDeskRecipientStrayConnectionsNeverReachInput(t *testing.T) {
	f := startDeskAccept(t)
	f.strays(t)
	select {
	case err := <-f.done:
		t.Fatalf("a stray connection ended the approved run: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	f.cancel()
	select {
	case err := <-f.done:
		if err == nil || !strings.Contains(err.Error(), "canceled or accept failed") {
			t.Fatalf("canceled wait reported %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recipient did not stop waiting when canceled")
	}
	if f.created.Load() != 0 || f.input.applied.Load() != 0 {
		t.Fatal("an unauthenticated connection reached the input backend")
	}
}

// The pinned primary gets one attempt. If it proves its key and then asks for
// a different run, the approval is not offered again to anyone.
func TestDeskRecipientPinnedPeerMismatchEndsTheRun(t *testing.T) {
	f := startDeskAccept(t)
	other := f.binding
	other.Run = strings.Repeat("c", 64)
	client, err := desk.ConnectPair(tls.Client(f.dial(t), deskRunTLS(f.primary, false)), other, f.layout, func() bool { return true })
	if err == nil {
		client.Release()
		t.Fatal("a different run was admitted")
	}
	select {
	case err := <-f.done:
		if err == nil {
			t.Fatal("mismatched pinned attempt reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recipient kept waiting after the pinned primary failed its one attempt")
	}
	if probe, err := net.DialTimeout("tcp", f.address, 200*time.Millisecond); err == nil {
		probe.Close()
		t.Fatal("recipient kept listening after the pinned primary failed")
	}
	if f.created.Load() != 0 {
		t.Fatal("mismatched run created an input backend")
	}
}

// Unproven connections are held in a small bounded set. When that set was
// full the newest connection was the one closed, so a handful of silent
// sockets, renewed every wire deadline, shut out the reviewed primary, which
// dials exactly once. The oldest unproven connection gives way instead.
func TestDeskRecipientSilentConnectionsCannotCrowdOutThePinnedPrimary(t *testing.T) {
	f := startDeskAccept(t)
	for i := 0; i < maxDeskPendingConnections; i++ {
		f.dial(t) // silent, left open
	}
	time.Sleep(100 * time.Millisecond) // let the recipient accept them all
	client, err := desk.ConnectPair(tls.Client(f.dial(t), deskRunTLS(f.primary, false)), f.binding, f.layout, func() bool { return true })
	if err != nil {
		t.Fatalf("silent connections shut out the pinned primary: %v", err)
	}
	if err := client.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-f.done:
		if err != nil {
			t.Fatalf("completed run reported %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recipient did not finish after the primary stopped")
	}
	if f.created.Load() != 1 {
		t.Fatalf("input backend created %d time(s)", f.created.Load())
	}
}
