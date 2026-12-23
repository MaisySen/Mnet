package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/session"
)

type listenerFixtureScreen struct{ image []byte }

func (s listenerFixtureScreen) Geometry() (int, int)           { return 16, 16 }
func (s listenerFixtureScreen) Capture() ([]byte, bool, error) { return s.image, true, nil }

// startListenerFixture serves the production session host loop on loopback.
// 127.0.0.1 is the one known peer; other loopback sources are strangers.
func startListenerFixture(t *testing.T, helloBudget time.Duration, ui attendedUI) (*sessionHost, net.Addr) {
	t.Helper()
	return startListenerFixtureWith(t, helloBudget, ui, nil)
}

// startListenerFixtureWith lets a test replace parts of the host, such as its
// capture and input backends, before the loop starts.
func startListenerFixtureWith(t *testing.T, helloBudget time.Duration, ui attendedUI, configure func(*sessionHost)) (*sessionHost, net.Addr) {
	t.Helper()
	host, addr, _ := serveListenerFixture(t, helloBudget, ui, configure)
	return host, addr
}

// serveListenerFixture also tells when the loop has returned.
func serveListenerFixture(t *testing.T, helloBudget time.Duration, ui attendedUI, configure func(*sessionHost)) (*sessionHost, net.Addr, <-chan struct{}) {
	t.Helper()
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	peers := []daemon.SessionPeer{{Name: "viewer", IPv4: "127.0.0.1", PublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}}
	host := &sessionHost{
		safety: func() (attendedSafety, error) { return &fixtureSafety{stopped: make(chan struct{})}, nil },
		owner:  newSessionHostOwner(), nodeName: "host", peers: func() []daemon.SessionPeer { return peers },
		stateDir: dir, autoAccept: ui == nil, ui: ui, audit: &sessionLogger{path: filepath.Join(dir, "sessions.jsonl")}, helloBudget: helloBudget,
		capturer: func(context.Context, string) (session.Capturer, error) {
			return listenerFixtureScreen{encoded.Bytes()}, nil
		},
		injector: func() (session.Injector, error) { return nil, errors.New("fixture has no input") },
	}
	if configure != nil {
		configure(host)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if !host.owner.attachListener(ln) {
		t.Fatal("listener refused")
	}
	done := make(chan struct{})
	go func() { defer close(done); host.serve(ln) }()
	t.Cleanup(func() {
		host.owner.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("session host loop did not stop")
		}
		// Ended sessions write their audit line before returning their place.
		deadline := time.Now().Add(5 * time.Second)
		for {
			host.mu.Lock()
			sessions := host.sessions
			host.mu.Unlock()
			if sessions == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("%d session(s) kept their place after the host closed", sessions)
				return
			}
			time.Sleep(time.Millisecond)
		}
	})
	return host, ln.Addr(), done
}

func dialListenerFixture(t *testing.T, addr net.Addr, from string) net.Conn {
	t.Helper()
	dialer := net.Dialer{Timeout: 2 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(from)}}
	conn, err := dialer.Dial("tcp", addr.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// closedByHost reports whether the host has closed conn, without sending.
func closedByHost(conn net.Conn, wait time.Duration) bool {
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	_, err := conn.Read(make([]byte, 1))
	var timeout net.Error
	return err != nil && !(errors.As(err, &timeout) && timeout.Timeout())
}

// The host handled one connection at a time, so a socket that connected and
// said nothing held the listener for its whole hello budget: any mesh peer
// could keep every viewer out with one idle connection every 15 seconds.
// Hellos are now read concurrently, and a source may only have a few pending.
func TestSessionHostSilentConnectionsDoNotDelayAViewer(t *testing.T) {
	_, addr := startListenerFixture(t, 3*time.Second, nil)
	var silent []net.Conn
	for i := 0; i < maxPendingHelloPerSource+3; i++ {
		silent = append(silent, dialListenerFixture(t, addr, "127.0.0.2"))
	}
	start := time.Now()
	conn := dialListenerFixture(t, addr, "127.0.0.1")
	_ = conn.SetDeadline(time.Now().Add(1500 * time.Millisecond))
	viewer, err := session.Dial(conn, "viewer")
	if err != nil {
		t.Fatalf("viewer was not admitted while silent connections were pending (%s): %v", time.Since(start).Round(time.Millisecond), err)
	}
	defer viewer.Close()
	_ = conn.SetDeadline(time.Time{})
	// The stranger keeps only its allowance of pending hellos...
	open := 0
	for _, c := range silent {
		if !closedByHost(c, 200*time.Millisecond) {
			open++
		}
	}
	if open != maxPendingHelloPerSource {
		t.Fatalf("one source holds %d pending hellos, want %d", open, maxPendingHelloPerSource)
	}
	// ...and each of those ends at its own hello deadline.
	deadline := time.Now().Add(5 * time.Second)
	for _, c := range silent {
		if !closedByHost(c, time.Until(deadline)) {
			t.Fatal("a silent connection outlived its hello budget")
		}
	}
	select {
	case <-viewer.Closed():
		t.Fatal("expiring silent connections ended the admitted session")
	default:
	}
}

// Pending hellos are bounded in total as well, however many sources connect.
func TestSessionHostBoundsPendingHelloConnections(t *testing.T) {
	_, addr := startListenerFixture(t, 10*time.Second, nil)
	var silent []net.Conn
	sources := maxPendingHello/maxPendingHelloPerSource + 4
	for i := 0; i < sources; i++ {
		from := net.IPv4(127, 0, 1, byte(10+i)).String()
		for j := 0; j < maxPendingHelloPerSource; j++ {
			silent = append(silent, dialListenerFixture(t, addr, from))
		}
	}
	time.Sleep(300 * time.Millisecond)
	open := 0
	for _, c := range silent {
		if !closedByHost(c, 20*time.Millisecond) {
			open++
		}
	}
	if open != maxPendingHello {
		t.Fatalf("%d of %d silent connections are pending, want the limit %d", open, len(silent), maxPendingHello)
	}
}

// Every admitted headless session captures and encodes the screen. Nothing
// bounded how many ran at once. The limit is explicit, a refusal names it,
// and a finished session returns its place.
func TestSessionHostBoundsConcurrentSessions(t *testing.T) {
	_, addr := startListenerFixture(t, 3*time.Second, nil)
	connect := func() (*session.Mux, error) {
		conn := dialListenerFixture(t, addr, "127.0.0.1")
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		m, err := session.Dial(conn, "viewer")
		if err == nil {
			_ = conn.SetDeadline(time.Time{})
		}
		return m, err
	}
	var sessions []*session.Mux
	for i := 0; i < maxHostSessions; i++ {
		m, err := connect()
		if err != nil {
			t.Fatalf("session %d of %d refused: %v", i+1, maxHostSessions, err)
		}
		defer m.Close()
		sessions = append(sessions, m)
	}
	m, err := connect()
	var refused *session.RefusedError
	if err == nil {
		m.Close()
		t.Fatalf("session %d admitted past the limit of %d", maxHostSessions+1, maxHostSessions)
	}
	if !errors.As(err, &refused) || !strings.Contains(refused.Reason, "maximum number of sessions") {
		t.Fatalf("session past the limit was not refused with the reason: %v", err)
	}
	for _, m := range sessions {
		select {
		case <-m.Closed():
			t.Fatal("refusing a session ended an existing one")
		default:
		}
	}
	sessions[0].Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		m, err := connect()
		if err == nil {
			m.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("a finished session did not return its place: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// With hellos read concurrently the attended rules must hold without the
// listener's old one-at-a-time ordering: a stranger never reaches the local
// prompt, a second request while one is being answered is refused instead of
// queueing a second prompt, and a declined request leaves the host free.
func TestSessionHostAttendedPromptsOnlyOneKnownPeerAtATime(t *testing.T) {
	ui := &fixtureAttendedUI{make(chan localPromptCall, 8)}
	_, addr := startListenerFixture(t, 3*time.Second, ui)
	type result struct {
		mux *session.Mux
		err error
	}
	request := func(from string) <-chan result {
		done := make(chan result, 1)
		conn := dialListenerFixture(t, addr, from)
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		go func() {
			m, err := session.DialAttendedView(conn, "viewer", nil)
			done <- result{m, err}
		}()
		return done
	}
	refusal := func(done <-chan result, want string) {
		t.Helper()
		select {
		case r := <-done:
			var refused *session.RefusedError
			if r.mux != nil {
				r.mux.Close()
			}
			if !errors.As(r.err, &refused) || !strings.Contains(refused.Reason, want) {
				t.Fatalf("want refusal %q, got %v", want, r.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no answer; want refusal %q", want)
		}
	}
	refusal(request("127.0.0.2"), "identity check failed")
	select {
	case call := <-ui.calls:
		t.Fatalf("an unknown source reached the local prompt: %+v", call.prompt)
	default:
	}
	first := request("127.0.0.1")
	prompt := takePrompt(t, ui, "view")
	refusal(request("127.0.0.1"), "attended desktop already has a session")
	select {
	case call := <-ui.calls:
		t.Fatalf("a second prompt was queued behind the pending one: %+v", call.prompt)
	default:
	}
	prompt.answer <- "deny"
	refusal(first, "local viewing approval unavailable, declined or retired")
	// The declined request did not leave the host marked busy.
	again := request("127.0.0.1")
	prompt = takePrompt(t, ui, "view")
	prompt.answer <- "deny"
	refusal(again, "local viewing approval unavailable, declined or retired")
}
