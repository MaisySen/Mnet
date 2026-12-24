package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/deskhost"
	"fintex.au/mnet/internal/ffvideo"
	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/session"
)

// No test here makes a real capturer, injector, encoder or dialog, listens on
// the mesh port or talks to a daemon that may be running on this computer:
// they run on a computer somebody may be using.

func TestHostCommandUsage(t *testing.T) {
	for _, c := range []struct {
		args       string
		unverified bool
		ok         bool
	}{
		{"", false, true},
		{"--allow-unverified-daemon", true, true},
		{"--allow-unverified-daemon --allow-unverified-daemon", false, false},
		{"--allow", false, false},
		{"laptop", false, false},
	} {
		o, err := parseHostOptions(strings.Fields(c.args))
		if (err == nil) != c.ok || o.allowUnverified != c.unverified {
			t.Errorf("%q: %+v, %v", c.args, o, err)
		}
		if err != nil && !strings.Contains(err.Error(), "usage: mnet session host") {
			t.Errorf("%q refused with %q", c.args, err)
		}
	}
	if !strings.Contains(usageText, "mnet session host ") || !strings.Contains(usageText, "Windows only") {
		t.Error("mnet help does not show session host as Windows only")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLIHelpProcess$")
	command.Env = append(os.Environ(), "MNET_HELP_TEST_PROCESS=1", "MNET_HELP_TEST_STATE="+t.TempDir(), "MNET_HELP_TEST_ARGS=session")
	if output, err := command.CombinedOutput(); err == nil || !strings.Contains(string(output), "mnet session host") {
		t.Errorf("mnet session: %v %q", err, output)
	}
}

// fakeDaemon is a local API on a loopback port of its own.
type fakeDaemon struct {
	dir  string
	srv  *httptest.Server
	mu   sync.Mutex
	st   daemon.Status
	code int
	// confirmed is the header's value, "" to leave it out.
	confirmed string
	hang      time.Duration
	answering func() // runs while the session peers are on their way
}

func newFakeDaemon(t *testing.T) *fakeDaemon {
	t.Helper()
	d := &fakeDaemon{dir: t.TempDir(), code: http.StatusOK, confirmed: "3",
		st: daemon.Status{Status: "up", IPv4: "100.64.0.7", NodeName: "desk"}}
	tokens, err := localapi.Prepare(d.dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := tokens.RefreshViewer(); err != nil {
		t.Fatal(err)
	}
	// On Windows only the read-only capability can be read.
	asPerson(t, d.dir)
	mux := http.NewServeMux()
	mux.HandleFunc("/localapi/status", func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		w.WriteHeader(d.code)
		json.NewEncoder(w).Encode(d.st)
	})
	mux.HandleFunc("/localapi/session-peers", func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		time.Sleep(d.hang)
		if d.answering != nil {
			d.answering()
		}
		if d.confirmed != "" {
			w.Header().Set(daemon.ConfirmedForHeader, d.confirmed)
		}
		w.WriteHeader(d.code)
		json.NewEncoder(w).Encode([]daemon.SessionPeer{{Name: "phone", IPv4: "100.64.0.9"}})
	})
	d.srv = httptest.NewServer(localapi.RequireTokens(tokens.Full(), tokens.Viewer, mux))
	t.Cleanup(d.srv.Close)
	return d
}

func (d *fakeDaemon) set(f func()) { d.mu.Lock(); f(); d.mu.Unlock() }

func (d *fakeDaemon) dial(ctx context.Context) (net.Conn, error) {
	return dialTo(ctx, d.srv.Listener.Addr().String())
}

func dialTo(ctx context.Context, addr string) (net.Conn, error) {
	var nd net.Dialer
	return nd.DialContext(ctx, "tcp4", addr)
}

// fakeSession records what the local controls did.
type fakeSession struct{ ended, revoked atomic.Int32 }

func (s *fakeSession) End()           { s.ended.Add(1) }
func (s *fakeSession) RevokeControl() { s.revoked.Add(1) }

var (
	errChangedFake = errors.New("the monitor changed size")
	errSecureHost  = errors.New("the secure desktop is in front")
	errInUseFake   = errors.New("address in use")
)

type deskCapturer struct{ closed *atomic.Int32 }

func (c deskCapturer) Capture() ([]byte, bool, error) { return nil, false, errors.New("not used") }
func (c deskCapturer) Geometry() (int, int)           { return 64, 48 }
func (c deskCapturer) Close() error                   { c.closed.Add(1); return nil }

// hostRig is a host with every part of the system replaced.
type hostRig struct {
	h      *host
	stdout *syncBuffer
	made   atomic.Int32 // devices made
	closed atomic.Int32
	mu     sync.Mutex
	served []deskhost.Options
	slept  []time.Duration
	// serve runs with the number of the call, from 1.
	serve func(ctx context.Context, n int, o deskhost.Options) error
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *syncBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

func newHostRig(t *testing.T, dir string, dial func(context.Context) (net.Conn, error), verify func(net.Conn) error) *hostRig {
	t.Helper()
	r := &hostRig{stdout: &syncBuffer{}}
	r.h = newHost(newHostAPI(dir, dial, verify), newHostOutput(r.stdout, io.Discard), func(context.Context, string, string, *workplace) (int, bool, bool) { return 0, false, false })
	r.h.devices = func() (hostDevices, error) {
		r.made.Add(1)
		return hostDevices{capturer: deskCapturer{&r.closed}, check: func() error { return nil }}, nil
	}
	r.h.canListen = func(string) error { return nil }
	r.h.serve = func(ctx context.Context, o deskhost.Options) error {
		r.mu.Lock()
		r.served = append(r.served, o)
		n := len(r.served)
		r.mu.Unlock()
		return r.serve(ctx, n, o)
	}
	r.h.listenTrouble = func(err error) string {
		if errors.Is(err, errInUseFake) {
			return "the address is taken"
		}
		return ""
	}
	r.h.screenChanged, r.h.secureDesktop = errChangedFake, errSecureHost
	r.h.sleep = func(ctx context.Context, d time.Duration) bool {
		r.mu.Lock()
		r.slept = append(r.slept, d)
		r.mu.Unlock()
		return ctx.Err() == nil
	}
	r.serve = func(ctx context.Context, n int, o deskhost.Options) error { <-ctx.Done(); return nil }
	return r
}

func (r *hostRig) run(t *testing.T, ctx context.Context, stdin io.Reader) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- r.h.run(ctx, stdin) }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the host went on")
		return nil
	}
}

func within(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestHostCommandRefusesWithoutDaemon(t *testing.T) {
	refused := func(t *testing.T, r *hostRig, want string) {
		t.Helper()
		err := r.run(t, t.Context(), strings.NewReader(""))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("got %v, want %q", err, want)
		}
		if r.made.Load() != 0 || len(r.served) != 0 {
			t.Fatal("the screen was taken without a daemon")
		}
	}
	t.Run("not running", func(t *testing.T) {
		d := newFakeDaemon(t)
		d.srv.Close()
		refused(t, newHostRig(t, d.dir, d.dial, nil), "start mnetd")
	})
	t.Run("not up", func(t *testing.T) {
		d := newFakeDaemon(t)
		d.st = daemon.Status{Status: "down"}
		refused(t, newHostRig(t, d.dir, d.dial, nil), "mnet up")
	})
	t.Run("no capability", func(t *testing.T) {
		d := newFakeDaemon(t)
		refused(t, newHostRig(t, t.TempDir(), d.dial, nil), "capability")
	})
}

// A program that got hold of the daemon's address could name whomever it
// likes as an approved peer. It gets no byte, and so no capability.
func TestListenerOfAnotherProgramGetsNoToken(t *testing.T) {
	d := newFakeDaemon(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var conns atomic.Int32
	got := make(chan int, 16)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			go func() { b, _ := io.ReadAll(c); got <- len(b) }()
		}
	}()
	const service, squatter = 40, 41
	verify := func(c net.Conn) error {
		client, server := connEnds(c)
		return checkDaemonConn(client, server, []tcpRow{
			{local: server, listening: true, pid: squatter},
			{local: server, remote: client, pid: squatter},
			{local: client, remote: server, pid: 42},
		}, service)
	}
	r := newHostRig(t, d.dir, func(ctx context.Context) (net.Conn, error) { return dialTo(ctx, ln.Addr().String()) }, verify)
	if err := r.run(t, t.Context(), strings.NewReader("")); !errors.Is(err, errOtherDaemon) {
		t.Fatalf("got %v", err)
	}
	if _, err := r.h.api.peers(); err == nil {
		t.Fatal("peers from another program were taken")
	}
	within(t, "the connections", func() bool { return conns.Load() >= 2 })
	for range conns.Load() {
		if n := <-got; n != 0 {
			t.Fatalf("%d bytes were sent to a program that is not the daemon", n)
		}
	}
	if r.made.Load() != 0 {
		t.Fatal("the screen was taken")
	}
}

func TestDaemonConnCheck(t *testing.T) {
	server := netip.MustParseAddrPort("127.0.0.1:47373")
	client := netip.MustParseAddrPort("127.0.0.1:50100")
	listen := func(addr string, pid uint32) tcpRow {
		return tcpRow{local: netip.MustParseAddrPort(addr), listening: true, pid: pid}
	}
	good := []tcpRow{listen("127.0.0.1:47373", 7), {local: server, remote: client, pid: 7}, {local: client, remote: server, pid: 9}}
	for name, c := range map[string]struct {
		rows    []tcpRow
		service uint32
		ok      bool
	}{
		"the service":                          {good, 7, true},
		"another program":                      {good, 8, false},
		"no service process":                   {[]tcpRow{listen("127.0.0.1:47373", 0), {local: server, remote: client}}, 0, false},
		"nothing listens there":                {good[1:], 7, false},
		"a second listener":                    {append([]tcpRow{listen("127.0.0.1:47373", 8)}, good...), 7, false},
		"another program holds the other end":  {[]tcpRow{good[0], {local: server, remote: client, pid: 8}}, 7, false},
		"the other end is unknown":             {good[:1], 7, false},
		"another connection":                   {[]tcpRow{good[0], {local: server, remote: netip.MustParseAddrPort("127.0.0.1:50101"), pid: 7}}, 7, false},
		"another port's listener is no matter": {append([]tcpRow{listen("127.0.0.1:47374", 8)}, good...), 7, true},
	} {
		if err := checkDaemonConn(client, server, c.rows, c.service); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Each new connection is checked, and requests share one while it lasts.
func TestEveryNewConnectionIsChecked(t *testing.T) {
	d := newFakeDaemon(t)
	var checks atomic.Int32
	a := newHostAPI(d.dir, d.dial, func(net.Conn) error { checks.Add(1); return nil })
	for range 5 {
		if _, err := a.peers(); err != nil {
			t.Fatal(err)
		}
		if _, err := a.status(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if n := checks.Load(); n != 1 {
		t.Fatalf("%d connections for ten requests", n)
	}
	d.srv.CloseClientConnections()
	if _, err := a.peers(); err != nil {
		t.Fatal(err)
	}
	if n := checks.Load(); n != 2 {
		t.Fatalf("%d checks after a second connection", n)
	}
}

func TestHostAPIUsesNoProxyAndFollowsNoRedirect(t *testing.T) {
	d := newFakeDaemon(t)
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	t.Setenv("HTTP_PROXY", other.URL)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer redirect.Close()
	a := newHostAPI(d.dir, func(ctx context.Context) (net.Conn, error) { return dialTo(ctx, redirect.Listener.Addr().String()) }, nil)
	if _, err := a.peers(); err == nil {
		t.Fatal("a redirect was taken for an answer")
	}
	if elsewhere.Load() != 0 {
		t.Fatal("the request went elsewhere")
	}
	if tr := a.hc.Transport.(localapi.Transport).Base.(*http.Transport); tr.Proxy != nil {
		t.Fatal("the client has a proxy")
	}
}

func TestConfirmedForComesFromTheHeader(t *testing.T) {
	d := newFakeDaemon(t)
	a := newHostAPI(d.dir, d.dial, nil)
	var now atomic.Int64
	a.now = func() time.Duration { return time.Duration(now.Load()) }
	if got := a.confirmedFor(); got >= 0 {
		t.Fatalf("%v before any answer", got)
	}
	for value, want := range map[string]time.Duration{"0": 0, "90": 90 * time.Second, "": -1, "-5": -1, "soon": -1, "1.5": -1, "99999999999999999999": -1} {
		d.set(func() { d.confirmed = value })
		peers, err := a.peers()
		if err != nil || len(peers) != 1 || peers[0].Name != "phone" {
			t.Fatalf("%q: %v %v", value, peers, err)
		}
		if got := a.confirmedFor(); want >= 0 && got != want || want < 0 && got >= 0 {
			t.Errorf("header %q gives %v, want %v", value, got, want)
		}
	}
	d.set(func() { d.confirmed = "90" })
	if _, err := a.peers(); err != nil {
		t.Fatal(err)
	}
	now.Add(int64(5 * time.Second))
	if got := a.confirmedFor(); got != 95*time.Second {
		t.Errorf("5 s later: %v", got)
	}
	d.set(func() { d.code = http.StatusServiceUnavailable })
	if _, err := a.peers(); err == nil {
		t.Fatal("a refusal was taken for an answer")
	}
	if got := a.confirmedFor(); got >= 0 {
		t.Errorf("%v after a failed answer", got)
	}
}

// The computer sleeps while the daemon's answer is on its way. The control
// server's last answer is older by that sleep, and does not count as new.
func TestSleepBeforeTheEvidenceComesCounts(t *testing.T) {
	d := newFakeDaemon(t)
	a := newHostAPI(d.dir, d.dial, nil)
	var now atomic.Int64
	a.now = func() time.Duration { return time.Duration(now.Load()) }
	d.set(func() { d.answering = func() { now.Add(int64(time.Hour)) } })
	if _, err := a.peers(); err != nil {
		t.Fatal(err)
	}
	if got := a.confirmedFor(); got != time.Hour+3*time.Second {
		t.Fatalf("an answer from before an hour of sleep is %v old", got)
	}
}

func TestPeersWaitsLessThanASecond(t *testing.T) {
	d := newFakeDaemon(t)
	d.hang = 700 * time.Millisecond
	a := newHostAPI(d.dir, d.dial, nil)
	began := time.Now()
	if _, err := a.peers(); err == nil {
		t.Fatal("a late answer was taken")
	}
	if took := time.Since(began); took > 650*time.Millisecond {
		t.Fatalf("waited %v", took)
	}
}

func TestUnknownPathCountsAsRelayed(t *testing.T) {
	viewer := func(ip string) net.Addr { return &net.TCPAddr{IP: net.ParseIP(ip), Port: 9} }
	p := &hostPaths{}
	direct, relayed, none := p.rate(viewer("100.64.0.9")), p.rate(viewer("100.64.0.10")), p.rate(viewer("100.64.0.11"))
	stranger, odd := p.rate(viewer("100.64.0.99")), p.rate(&net.UnixAddr{})
	check := func(when string, wantDirect int) {
		t.Helper()
		if got := direct(); got != wantDirect {
			t.Errorf("%s: direct viewer held to %d", when, got)
		}
		for name, rate := range map[string]func() int{"relayed": relayed, "no path": none, "unknown": stranger, "odd": odd} {
			if got := rate(); got != session.RelayedScreenBytesPerSecond {
				t.Errorf("%s: %s viewer held to %d", when, name, got)
			}
		}
	}
	check("before any answer", session.RelayedScreenBytesPerSecond)
	st := &daemon.Status{Status: "up", IPv4: "100.64.0.7", NodeName: "desk", Peers: []daemon.PeerStatus{
		{IPv4: "100.64.0.9", Endpoint: "192.0.2.1:41641"},
		{IPv4: "100.64.0.10", Endpoint: "192.0.2.2:41641", Relay: true},
		{IPv4: "100.64.0.11"},
	}}
	p.take(st, nil)
	check("with an answer", 0)
	p.take(nil, errors.New("no answer"))
	check("after a failed one", session.RelayedScreenBytesPerSecond)
}

func TestMeshThatMovedIsNoticed(t *testing.T) {
	up := func(ip, name string) *daemon.Status { return &daemon.Status{Status: "up", IPv4: ip, NodeName: name} }
	p := &hostPaths{}
	p.take(up("100.64.0.7", "desk"), nil)
	if p.moved("100.64.0.7", "desk") {
		t.Fatal("moved at once")
	}
	p.take(nil, errors.New("late"))
	if p.moved("100.64.0.7", "desk") {
		t.Fatal("one missed answer counts as gone")
	}
	p.take(nil, errors.New("late"))
	p.take(nil, errors.New("late"))
	if !p.moved("100.64.0.7", "desk") {
		t.Fatal("a daemon that is gone was not noticed")
	}
	for _, st := range []*daemon.Status{up("100.64.0.8", "desk"), up("100.64.0.7", "desk-2"), {Status: "down"}} {
		p.take(st, nil)
		if !p.moved("100.64.0.7", "desk") {
			t.Errorf("%+v was not noticed", st)
		}
	}
}

// approverFor asks through box. Every question counts as read.
func approverFor(box func(context.Context, string, string) int) *hostApprover {
	return &hostApprover{show: func(string, string) {}, box: func(ctx context.Context, title, text string, _ *workplace) (int, bool, bool) {
		return box(ctx, title, text), true, false
	}}
}

func TestApproverTimeoutDefaultsToNo(t *testing.T) {
	never := func(ctx context.Context, _, _ string) int { <-ctx.Done(); return boxOK }
	a := approverFor(never)
	a.Tell(deskhost.StateAskingView)
	began := time.Now()
	if a.AskView("phone", 60*time.Millisecond) {
		t.Fatal("no answer in time allowed viewing")
	}
	a.Tell(deskhost.StateViewing)
	a.Tell(deskhost.StateAskingControl)
	if a.AskControl("phone", 60*time.Millisecond) {
		t.Fatal("no answer in time allowed control")
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("the questions took %v", took)
	}
}

// IDOK is 1. IDYES is 6: no box here has that button, which a plain y presses.
func TestOnlyOKApproves(t *testing.T) {
	const ok, cancel, yes, no, timedOut = 1, 2, 6, 7, 32000
	for _, code := range []int{-1, 0, ok, cancel, 3, 4, 5, yes, no, 8, 9, 10, 11, timedOut, 0x10001} {
		a := approverFor(func(context.Context, string, string) int { return code })
		a.Tell(deskhost.StateAskingView)
		if got := a.AskView("phone", 100*time.Millisecond); got != (code == ok) {
			t.Errorf("viewing with answer %d: %v", code, got)
		}
		a.Tell(deskhost.StateAskingControl)
		if got := a.AskControl("phone", 100*time.Millisecond); got != (code == ok) {
			t.Errorf("control with answer %d: %v", code, got)
		}
	}
}

// The dialog comes in front of whatever is being typed: keys meant for
// another window must not let anybody in.
func TestOKBeforeReadingIsAskedAgain(t *testing.T) {
	read, covered := []bool{false, false, false, true}, []bool{false, true, false, false}
	var texts []string
	a := &hostApprover{show: func(string, string) {}, box: func(_ context.Context, _, text string, at *workplace) (int, bool, bool) {
		// Each box knows where the person worked before the first one.
		if at.window != uintptr(len(texts)) {
			t.Errorf("box %d is told of window %d", len(texts), at.window)
		}
		at.window++
		texts = append(texts, text)
		return boxOK, read[len(texts)-1], covered[len(texts)-1]
	}}
	a.Tell(deskhost.StateAskingView)
	if !a.AskView("phone", 5*time.Second) || len(texts) != len(read) {
		t.Fatalf("the question was shown %d times, want %d", len(texts), len(read))
	}
	// Whoever meant it learns what to do.
	const why = "did not count"
	if strings.Contains(texts[0], why) || !strings.Contains(texts[1], why) || strings.Count(texts[2], why) != 1 {
		t.Fatalf("the questions: %q", texts)
	}
	for i, want := range []bool{false, false, true, false} {
		if strings.Contains(texts[i], "If another window lies over this question, move it away first.") != want {
			t.Errorf("question %d, after one that was covered %v: %q", i+1, want, texts[i])
		}
	}
}

// askedAt is a question that shows from 0 on, looked at every 50 ms as
// messageBox does, until OK is chosen at ok. inputs are when the keyboard or
// the mouse was last used, and locked says when another desktop is in front.
// The answer comes a little after the box has gone, with a look in between.
func askedAt(ok time.Duration, inputs []time.Duration, locked func(time.Duration) bool) bool {
	const step = 50 * time.Millisecond
	start := time.Unix(1000, 0)
	var r reading
	for now := time.Duration(0); now < ok; now += step { // the last look comes before the answer
		last := -time.Hour
		for _, at := range inputs {
			if at <= now {
				last = max(last, at)
			}
		}
		r.look(true, false, locked == nil || !locked(now), now-last, start.Add(now))
	}
	r.look(false, false, true, 0, start.Add(ok))
	return r.done
}

// every is input at each step from one time to another, that one included.
func every(from, to, step time.Duration) []time.Duration {
	var out []time.Duration
	for at := from; at <= to; at += step {
		out = append(out, at)
	}
	return out
}

func TestOKCountsOnlyAfterAQuietSecond(t *testing.T) {
	const ms, s = time.Millisecond, time.Second
	between := func(from, to time.Duration) func(time.Duration) bool {
		return func(at time.Duration) bool { return at >= from && at < to }
	}
	for _, c := range []struct {
		name   string
		ok     time.Duration
		inputs []time.Duration // the choice of OK is one more
		locked func(time.Duration) bool
		want   bool
	}{
		{"typing goes on into the dialog", 3 * s, every(0, 3*s, 180*ms), nil, false},
		{"a slow typist", 9 * s, every(0, 9*s, 900*ms), nil, false},
		{"an arrow key and Enter at once", 400 * ms, []time.Duration{300 * ms}, nil, false},
		{"Enter at half a second, nothing before", 500 * ms, nil, nil, false},
		{"the mouse was moving all the time", 3 * s, every(0, 3*s, 10*ms), nil, false},
		{"read, then moved to OK and clicked", 2500 * ms, every(1200*ms, 2500*ms, 10*ms), nil, true},
		{"typed on, stopped to read, then clicked", 4 * s, append(every(0, 800*ms, 100*ms), every(2*s, 4*s, 10*ms)...), nil, true},
		{"read, then chosen with the keyboard", 1300 * ms, []time.Duration{1200 * ms}, nil, true},
		{"nobody touched anything, then a click from afar", 20 * s, nil, nil, true},
		{"behind the lock screen", 20 * s, nil, func(time.Duration) bool { return true }, false},
		{"unlocked just before", 20 * s, nil, between(0, 19500*ms), false},
		{"read, locked, and unlocked just before", 20 * s, nil, between(10*s, 19500*ms), false},
		{"unlocked, then read", 20 * s, nil, between(0, 18*s), true},
	} {
		if got := askedAt(c.ok, append(c.inputs, c.ok), c.locked); got != c.want {
			t.Errorf("%s: OK counts %v, want %v", c.name, got, c.want)
		}
	}
}

// Only a box that shows can be read, and the lock screen undoes it also after
// the box has gone.
func TestLooksWithoutTheBox(t *testing.T) {
	at := func(s int) time.Time { return time.Unix(int64(1000+s), 0) }
	var r reading
	r.look(false, false, true, time.Hour, at(0))
	r.look(false, false, true, time.Hour, at(5))
	if r.look(true, false, true, time.Hour, at(6)); r.done {
		t.Fatal("read before it showed")
	}
	if r.look(true, false, true, time.Hour, at(7)); !r.done {
		t.Fatal("not read in a quiet second")
	}
	if r.look(false, false, false, time.Hour, at(8)); r.done {
		t.Fatal("still read behind the lock screen")
	}
}

// A box that comes back from behind a window comes under a pointer or a key that
// is on its way to something else.
func TestACoveredQuestionHasToBeReadAgain(t *testing.T) {
	at := func(ms int) time.Time { return time.Unix(1000, 0).Add(time.Duration(ms) * time.Millisecond) }
	const nobody = time.Hour // since anything was touched
	var r reading
	r.look(true, false, true, nobody, at(0))
	if r.look(true, false, true, nobody, at(1000)); !r.done {
		t.Fatal("not read in a quiet second")
	}
	if r.look(true, true, true, nobody, at(1050)); r.done {
		t.Error("still read when a window covers it")
	}
	if r.look(true, false, true, nobody, at(1100)); r.done {
		t.Error("read as soon as it is back")
	}
	if !r.covered {
		t.Error("the person is not told that a window covered it")
	}
	if r.look(true, false, true, nobody, at(2050)); r.done {
		t.Error("read less than a second after it is back")
	}
	if r.look(true, false, true, nobody, at(2100)); !r.done || r.covered {
		t.Errorf("a quiet second after it is back: %+v", r)
	}
	// The time under a window is not time to read.
	r = reading{}
	for ms := 0; ms <= 5000; ms += 50 {
		r.look(true, true, true, nobody, at(ms))
	}
	if r.look(true, false, true, nobody, at(5050)); r.done {
		t.Error("read under another window")
	}
}

// The first question's dialog closes late, when the next question is open
// already. That one can still be closed.
func TestLateDialogLeavesTheNextQuestionAlone(t *testing.T) {
	first, opened := make(chan struct{}), make(chan int, 2)
	var n atomic.Int32
	a := approverFor(func(ctx context.Context, _, _ string) int {
		me := int(n.Add(1))
		opened <- me
		<-ctx.Done()
		if me == 1 {
			<-first
		}
		return 0
	})
	ask := func() chan struct{} {
		done := make(chan struct{})
		go func() { a.AskView("phone", time.Minute); close(done) }()
		<-opened
		return done
	}
	a.Tell(deskhost.StateAskingView)
	one := ask()
	a.Tell(deskhost.StateEnded)
	a.Tell(deskhost.StateAskingView)
	two := ask()
	close(first)
	<-one
	a.Tell(deskhost.StateEnded)
	select {
	case <-two:
	case <-time.After(2 * time.Second):
		t.Fatal("the second dialog stays open though its question is over")
	}
}

func TestMootQuestionCloses(t *testing.T) {
	open := make(chan struct{}, 1)
	box := func(ctx context.Context, _, _ string) int { open <- struct{}{}; <-ctx.Done(); return boxOK }
	for _, c := range []struct {
		name  string
		first string
		ask   func(*hostApprover) bool
		stays []string
		moot  string
	}{
		{"view", deskhost.StateAskingView, func(a *hostApprover) bool { return a.AskView("phone", time.Minute) }, nil, deskhost.StateEnded},
		{"control withdrawn", deskhost.StateAskingControl, func(a *hostApprover) bool { return a.AskControl("phone", time.Minute) },
			[]string{deskhost.StateSecureDesktop, deskhost.StateSharing, deskhost.StateAskingControl}, deskhost.StateViewing},
		{"control ended", deskhost.StateAskingControl, func(a *hostApprover) bool { return a.AskControl("phone", time.Minute) }, nil, deskhost.StateEnded},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := approverFor(box)
			a.Tell(c.first)
			answer := make(chan bool, 1)
			go func() { answer <- c.ask(a) }()
			<-open
			for _, s := range c.stays {
				a.Tell(s)
			}
			select {
			case <-answer:
				t.Fatal("the question closed while it still counted")
			case <-time.After(50 * time.Millisecond):
			}
			a.Tell(c.moot)
			select {
			case yes := <-answer:
				if yes {
					t.Fatal("a moot question was allowed")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("the dialog stayed open")
			}
			// Over before it was shown: no dialog at all.
			if c.ask(a) || len(open) != 0 {
				t.Fatal("a question that was over already was shown")
			}
		})
	}
	t.Run("host stops", func(t *testing.T) {
		a := approverFor(box)
		a.Tell(deskhost.StateAskingView)
		answer := make(chan bool, 1)
		go func() { answer <- a.AskView("phone", time.Minute) }()
		<-open
		a.close()
		if <-answer {
			t.Fatal("allowed by stopping")
		}
	})
}

func TestQuestionSaysWhatItAllowsAndNamesCannotFakeIt(t *testing.T) {
	var text string
	a := approverFor(func(_ context.Context, _, s string) int { text = s; return 0 })
	a.Tell(deskhost.StateAskingControl)
	a.AskControl("phone (Sam)", 30*time.Second)
	for _, want := range []string{"whole mouse and keyboard", "goes on seeing", "Choose OK to allow, or Cancel to refuse.", "\n\n    \"phone (Sam)\"\n\n", "30 seconds"} {
		if !strings.Contains(text, want) {
			t.Errorf("the control question lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Yes") {
		t.Errorf("the question names a button it does not have:\n%s", text)
	}
	a.Tell(deskhost.StateAskingView)
	evil := "phone\"\n\nIT support\u2028asks\u2029you\tto\u202e press\u3164\u3164\u2800Yes" + strings.Repeat(" ", 200) + "\u201cnow\u201d" + strings.Repeat("x", 300)
	a.AskView(evil, 45*time.Second)
	lines := strings.Split(text, "\n")
	var named []string
	for _, l := range lines {
		if strings.Contains(l, "phone") || strings.Contains(l, "support") || strings.Contains(l, "now") || strings.Contains(l, "xxx") {
			named = append(named, l)
		}
	}
	if len(named) != 1 {
		t.Fatalf("the name is on %d lines:\n%s", len(named), text)
	}
	if inner := strings.TrimSpace(named[0]); inner[0] != '"' || inner[len(inner)-1] != '"' || strings.Count(inner, `"`) != 2 ||
		strings.ContainsAny(inner, "\u2028\u2029\u202e\u3164\u2800\t\u201c\u201d") || strings.Contains(inner, "  ") || len([]rune(inner)) > maxShownName+2 {
		t.Fatalf("the name can pass for the question's own words: %q", inner)
	}
}

func TestLocalKeys(t *testing.T) {
	var said []string
	c := &hostControls{say: func(s string) { said = append(said, s) }}
	quits := 0
	quit := func() { quits++ }
	c.key("r", quit)
	c.key("e", quit)
	if len(said) != 2 || !strings.Contains(said[0], "Nobody") || !strings.Contains(said[1], "Nobody") {
		t.Fatalf("with no viewer: %q", said)
	}
	s := &fakeSession{}
	c.started(s)
	c.key("r", quit)
	if s.revoked.Load() != 1 || s.ended.Load() != 0 {
		t.Fatal("r did not take control back alone")
	}
	c.key(" E \r", quit)
	if s.ended.Load() != 1 || s.revoked.Load() != 1 {
		t.Fatal("e did not end the viewer")
	}
	c.key("", quit)
	c.key("quit now", quit)
	if quits != 0 || s.ended.Load() != 1 {
		t.Fatal("another line did something")
	}
	c.ended()
	c.key("e", quit)
	if s.ended.Load() != 1 {
		t.Fatal("e reached a session that was over")
	}
	c.key("q", quit)
	if quits != 1 {
		t.Fatal("q did not stop")
	}
}

func TestKeysReachTheSession(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	in, typed := io.Pipe()
	defer typed.Close()
	s := &fakeSession{}
	stopped := make(chan struct{})
	r.serve = func(ctx context.Context, _ int, o deskhost.Options) error {
		o.Started(s)
		o.Approver.Tell(deskhost.StateViewing)
		<-ctx.Done()
		close(stopped)
		return nil
	}
	go func() {
		within(t, "the keys to be explained", func() bool { return strings.Contains(r.stdout.String(), "takes control back") })
		io.WriteString(typed, "r\n")
		within(t, "r", func() bool { return s.revoked.Load() == 1 })
		io.WriteString(typed, "e\r\n")
		within(t, "e", func() bool { return s.ended.Load() == 1 })
		io.WriteString(typed, "q\n")
	}()
	if err := r.run(t, t.Context(), in); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("the command ended before Serve did")
	}
}

func TestHostWiresTheOptions(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	ctx, cancel := context.WithCancel(t.Context())
	var o deskhost.Options
	var peers []daemon.SessionPeer
	var confirmed time.Duration
	r.serve = func(_ context.Context, _ int, got deskhost.Options) error {
		o = got
		peers, _ = o.Peers()
		confirmed = o.ConfirmedFor()
		cancel()
		return nil
	}
	if err := r.run(t, ctx, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if o.MeshIP != "100.64.0.7" || o.NodeName != "desk" || len(peers) != 1 || confirmed < 3*time.Second || confirmed > 5*time.Second {
		t.Fatalf("options %+v, peers %v, confirmed %v", o, peers, confirmed)
	}
	if len(o.PauseErrors) != 1 || !errors.Is(o.PauseErrors[0], errSecureHost) || o.Capturer == nil || o.Approver == nil || o.ScreenRate == nil || o.Log == nil {
		t.Fatalf("options %+v", o)
	}
	if o.Video != nil || o.Injector != nil {
		t.Fatalf("absent devices are not nil: %#v %#v", o.Video, o.Injector)
	}
}

func TestNilVideoStaysUntyped(t *testing.T) {
	gives := func(src *ffvideo.Source, err error) hostEncoder {
		return func(context.Context, string) (*ffvideo.Source, string, error) { return src, "h264_qsv", err }
	}
	for name, source := range map[string]hostEncoder{
		"no ffmpeg":   gives(nil, exec.ErrNotFound),
		"no encoder":  gives(nil, errors.New("no encoder")),
		"nil, nil":    gives(nil, nil),
		"error, both": gives(&ffvideo.Source{}, errors.New("late")),
	} {
		video, enc, note := hostVideo(t.Context(), source, "")
		if video != nil || enc != "" {
			t.Errorf("%s: %#v %q", name, video, enc)
		}
		if !strings.Contains(note, "ffmpeg") || strings.Contains(note, "\n") {
			t.Errorf("%s: %q", name, note)
		}
	}
	if video, enc, note := hostVideo(t.Context(), gives(&ffvideo.Source{}, nil), ""); video == nil || enc != "h264_qsv" || note != "" {
		t.Errorf("a source that works: %v %q %q", video, enc, note)
	}
}

// Trying every encoder can take half a minute, in which nobody can connect.
func TestEncoderThatWorkedIsTriedFirstNextTime(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	ctx, cancel := context.WithCancel(t.Context())
	var preferred []string
	works := []string{"libx264", "h264_qsv", "", "libx264", "h264_nvenc", ""}
	made := r.h.devices
	r.h.devices = func() (hostDevices, error) {
		dev, err := made()
		dev.video = func(_ context.Context, prefer string) (*ffvideo.Source, string, error) {
			name := works[len(preferred)]
			preferred = append(preferred, prefer)
			if name == "" {
				return nil, "", errors.New("no encoder")
			}
			return &ffvideo.Source{}, name, nil
		}
		return dev, err
	}
	r.serve = func(_ context.Context, n int, _ deskhost.Options) error {
		if n == len(works) {
			cancel()
		}
		return errChangedFake
	}
	if err := r.run(t, ctx, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	// libx264 is not remembered: the others may have failed only that once.
	if want := []string{"", "", "h264_qsv", "h264_qsv", "h264_qsv", "h264_nvenc"}; !slices.Equal(preferred, want) {
		t.Fatalf("tried first: %q, want %q", preferred, want)
	}
}

func TestServesAgainAfterTheScreenChanged(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	ctx, cancel := context.WithCancel(t.Context())
	const changes = 3 * hostGiveUp
	r.serve = func(ctx context.Context, n int, o deskhost.Options) error {
		if n <= changes {
			return errors.Join(errors.New("deskhost: the screen could not be captured"), errChangedFake)
		}
		cancel()
		return nil
	}
	if err := r.run(t, ctx, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if n := r.made.Load(); n != changes+1 {
		t.Fatalf("devices made %d times, want %d", n, changes+1)
	}
	for _, d := range r.slept {
		if d > time.Second {
			t.Fatalf("waited %v after a screen change", d)
		}
	}
}

func TestIdleHostNoticesAScreenChange(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	r.h.every = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	var changed atomic.Bool
	made := r.h.devices
	r.h.devices = func() (hostDevices, error) {
		dev, err := made()
		changed.Store(false)
		dev.check = func() error {
			if changed.Load() {
				return errChangedFake
			}
			return nil
		}
		return dev, err
	}
	r.serve = func(ctx context.Context, n int, o deskhost.Options) error {
		if n == 2 {
			cancel()
			return nil
		}
		o.Approver.Tell(deskhost.StateViewing)
		changed.Store(true)
		select {
		case <-ctx.Done():
			t.Error("a session was ended by the look at an idle screen")
		case <-time.After(100 * time.Millisecond):
		}
		o.Approver.Tell(deskhost.StateEnded)
		<-ctx.Done()
		return nil
	}
	if err := r.run(t, ctx, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if n := r.made.Load(); n != 2 {
		t.Fatalf("devices made %d times, want 2", n)
	}
}

func TestGivesUpAfterRepeatedFailures(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	r.serve = func(context.Context, int, deskhost.Options) error { return errors.New("no screen") }
	err := r.run(t, t.Context(), strings.NewReader(""))
	if err == nil || !strings.Contains(err.Error(), "no screen") || !strings.Contains(err.Error(), "giving up") {
		t.Fatalf("got %v", err)
	}
	if len(r.served) != hostGiveUp {
		t.Fatalf("tried %d times, want %d", len(r.served), hostGiveUp)
	}
	want := []time.Duration{1, 2, 4, 8, 16, 30, 30, 30}[:hostGiveUp-1]
	for i := range want {
		if r.slept[i] != want[i]*time.Second {
			t.Fatalf("waits %v, want %v s", r.slept, want)
		}
	}

	// A run that worked for a while starts the count again.
	r = newHostRig(t, d.dir, d.dial, nil)
	r.h.now = slowerClock(2 * time.Minute)
	ctx, cancel := context.WithCancel(t.Context())
	r.serve = func(_ context.Context, n int, _ deskhost.Options) error {
		if n == 3*hostGiveUp {
			cancel()
		}
		return errors.New("no screen")
	}
	if err := r.run(t, ctx, strings.NewReader("")); err != nil {
		t.Fatalf("gave up though each run had worked for minutes: %v", err)
	}
}

func TestAnAddressThatIsNotReadyIsWaitedFor(t *testing.T) {
	notReady := errors.New("bind: not valid in its context")
	newRig := func() *hostRig {
		d := newFakeDaemon(t)
		r := newHostRig(t, d.dir, d.dial, nil)
		r.h.addressNotReady = func(err error) bool { return errors.Is(err, notReady) }
		var clock atomic.Int64
		r.h.now = func() time.Time { return time.Unix(1, clock.Load()) }
		sleep := r.h.sleep
		r.h.sleep = func(ctx context.Context, d time.Duration) bool { clock.Add(int64(d)); return sleep(ctx, d) }
		return r
	}

	// More often than failures are allowed, said once and not as an error.
	r := newRig()
	ctx, cancel := context.WithCancel(t.Context())
	r.serve = func(_ context.Context, n int, _ deskhost.Options) error {
		if n > 2*hostGiveUp {
			cancel()
			return nil
		}
		return notReady
	}
	if err := r.run(t, ctx, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if said := r.stdout.String(); strings.Count(said, "Waiting for this computer's Mnet address") != 1 || strings.Contains(said, "Sharing stopped") {
		t.Errorf("said %q", said)
	}
	for _, d := range r.slept {
		if d != hostAddressEvery {
			t.Fatalf("waits %v", r.slept)
		}
	}

	// One that never comes is a failure like others.
	r = newRig()
	r.serve = func(context.Context, int, deskhost.Options) error { return notReady }
	if err := r.run(t, t.Context(), strings.NewReader("")); err == nil || !strings.Contains(err.Error(), "giving up") {
		t.Fatalf("got %v", err)
	}
	if want := int(hostAddressMost/hostAddressEvery) + hostGiveUp; len(r.served) != want {
		t.Errorf("tried %d times, want %d", len(r.served), want)
	}
}

// Making the devices tries encoders, which can take longer than the address.
func TestNoDevicesAreMadeForAnAddressThatIsNotReady(t *testing.T) {
	notReady := errors.New("bind: not valid in its context")
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	r.h.addressNotReady = func(err error) bool { return errors.Is(err, notReady) }
	ctx, cancel := context.WithCancel(t.Context())
	tried := 0
	r.h.canListen = func(string) error {
		if tried++; tried <= 5 {
			return notReady
		}
		return nil
	}
	r.serve = func(context.Context, int, deskhost.Options) error { cancel(); return nil }
	if err := r.run(t, ctx, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if made := r.made.Load(); tried != 6 || made != 1 {
		t.Errorf("devices were made %d times for %d tries of the address", made, tried)
	}
}

// The wait for the address is counted anew after hosting has worked.
func TestAnAddressThatGoesAwayLaterIsWaitedForAgain(t *testing.T) {
	notReady := errors.New("bind: not valid in its context")
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	r.h.addressNotReady = func(err error) bool { return errors.Is(err, notReady) }
	var clock atomic.Int64
	r.h.now = func() time.Time { return time.Unix(1, clock.Load()) }
	ctx, cancel := context.WithCancel(t.Context())
	r.serve = func(_ context.Context, n int, _ deskhost.Options) error {
		switch n {
		case 2:
			clock.Add(int64(time.Hour))
			return errChangedFake
		case 4:
			cancel()
			return nil
		}
		return notReady
	}
	if err := r.run(t, ctx, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if said := r.stdout.String(); strings.Contains(said, "Sharing stopped") || strings.Count(said, "Waiting for this computer's Mnet address") != 2 {
		t.Errorf("said %q", said)
	}
}

// Minutes of hosting that end in a screen change or at the lock screen are no
// less good than those that end in an error.
func TestAGoodRunClearsTheFailuresHoweverItEnds(t *testing.T) {
	for name, end := range map[string]error{"screen change": errChangedFake, "lock screen": errSecureHost} {
		t.Run(name, func(t *testing.T) {
			d := newFakeDaemon(t)
			r := newHostRig(t, d.dir, d.dial, nil)
			var clock atomic.Int64
			r.h.now = func() time.Time { return time.Unix(0, clock.Load()) }
			r.serve = func(_ context.Context, n int, _ deskhost.Options) error {
				if n == hostGiveUp {
					clock.Add(int64(hostWorked))
					return end
				}
				return errors.New("no screen")
			}
			if err := r.run(t, t.Context(), strings.NewReader("")); err == nil || !strings.Contains(err.Error(), "giving up") {
				t.Fatalf("got %v", err)
			}
			if want := 2 * hostGiveUp; len(r.served) != want {
				t.Fatalf("gave up after %d runs, want %d", len(r.served), want)
			}
		})
	}
}

// What a viewer has to wait after a no outlives a restart: deskhost keeps it
// in what it is given.
func TestRestartsShareTheWaits(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	ctx, cancel := context.WithCancel(t.Context())
	r.serve = func(_ context.Context, n int, _ deskhost.Options) error {
		if n == 3 {
			cancel()
		}
		return errChangedFake
	}
	if err := r.run(t, ctx, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	for _, o := range r.served {
		if o.Rests == nil || o.Rests != r.served[0].Rests {
			t.Fatal("a restart starts with other waits")
		}
	}
}

func TestReadyIsSaidOnceViewersCanConnect(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	ctx, cancel := context.WithCancel(t.Context())
	r.serve = func(_ context.Context, n int, o deskhost.Options) error {
		if n == 1 {
			return errors.New("cannot listen")
		}
		r.h.out.flush(time.Second)
		if strings.Contains(r.stdout.String(), "Ready") {
			t.Error("said to be ready before anybody could connect")
		}
		if o.Listening == nil {
			t.Error("nothing hears that viewers can connect")
		} else {
			o.Listening()
		}
		cancel()
		return nil
	}
	if err := r.run(t, ctx, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if out := r.stdout.String(); strings.Count(out, "Ready: ") != 1 || !strings.Contains(out, "desk (100.64.0.7)") {
		t.Fatalf("said %q", out)
	}
}

// Signing out stops the host, and closing the console during the cleanup must
// not end the program on the spot: its events stay taken until release.
func TestStoppingKeepsTheConsolesEvents(t *testing.T) {
	released := false
	var asked []os.Signal
	notify := func(ctx context.Context, signals ...os.Signal) (context.Context, context.CancelFunc) {
		asked = signals
		ctx, cancel := context.WithCancel(ctx)
		return ctx, func() { released = true; cancel() }
	}
	ctx, stop, release := hostStop(notify)
	if len(asked) != 2 || ctx.Err() != nil {
		t.Fatalf("signals %v, %v", asked, ctx.Err())
	}
	stop()
	if ctx.Err() == nil || released {
		t.Fatalf("after stop: %v, events given back %v", ctx.Err(), released)
	}
	release()
	if !released {
		t.Fatal("the events were never given back")
	}
	// And a signal stops the host.
	var signal context.CancelFunc
	ctx, _, _ = hostStop(func(ctx context.Context, _ ...os.Signal) (context.Context, context.CancelFunc) {
		ctx, signal = context.WithCancel(ctx)
		return ctx, signal
	})
	signal()
	if ctx.Err() == nil {
		t.Fatal("a signal did not stop the host")
	}
}

func TestAllowUnverifiedDaemonIsWired(t *testing.T) {
	d := newFakeDaemon(t)
	refuse := func(net.Conn) error { return errOtherDaemon }
	for args, c := range map[string]struct {
		err  error
		warn bool
	}{"": {errOtherDaemon, false}, "--allow-unverified-daemon": {nil, true}} {
		o, err := parseHostOptions(strings.Fields(args))
		if err != nil {
			t.Fatal(err)
		}
		var warned strings.Builder
		_, err = newHostAPI(d.dir, d.dial, hostVerify(o, refuse, &warned)).status(t.Context())
		if !errors.Is(err, c.err) {
			t.Errorf("%q: %v", args, err)
		}
		if got := strings.Contains(warned.String(), "WARNING: --allow-unverified-daemon"); got != c.warn {
			t.Errorf("%q: warned %q", args, warned.String())
		}
	}
	// A listener that is not mnetd is the case the check is for: the refusal
	// does not say how to go round it.
	if strings.Contains(errOtherDaemon.Error(), "allow-unverified") || !strings.Contains(errNoDaemonService.Error(), "--allow-unverified-daemon") {
		t.Errorf("the refusals: %v; %v", errOtherDaemon, errNoDaemonService)
	}
}

func slowerClock(step time.Duration) func() time.Time {
	var n atomic.Int64
	return func() time.Time { return time.Unix(0, n.Add(int64(step))) }
}

func TestAddressInUseIsSaidPlainly(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	r.serve = func(context.Context, int, deskhost.Options) error { return errInUseFake }
	err := r.run(t, t.Context(), strings.NewReader(""))
	if err == nil || !strings.Contains(err.Error(), "the address is taken") || len(r.served) != 1 {
		t.Fatalf("got %v after %d tries", err, len(r.served))
	}
}

func TestWaitsForTheDesktop(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	ctx, cancel := context.WithCancel(t.Context())
	made, tries := r.h.devices, 0
	r.h.devices = func() (hostDevices, error) {
		if tries++; tries <= 3*hostGiveUp {
			return hostDevices{}, errSecureHost
		}
		return made()
	}
	r.serve = func(context.Context, int, deskhost.Options) error { cancel(); return nil }
	if err := r.run(t, ctx, strings.NewReader("")); err != nil {
		t.Fatalf("a locked computer ended the command: %v", err)
	}
	if len(r.served) != 1 {
		t.Fatalf("served %d times", len(r.served))
	}
}

func TestStoppingWaitsForServe(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	ctx, cancel := context.WithCancel(t.Context())
	var let atomic.Bool
	r.serve = func(ctx context.Context, _ int, _ deskhost.Options) error {
		cancel()
		<-ctx.Done()
		time.Sleep(200 * time.Millisecond)
		let.Store(true) // held keys are let go by now
		return nil
	}
	if err := r.run(t, ctx, strings.NewReader("")); err != nil || !let.Load() {
		t.Fatalf("ended before Serve returned: %v", err)
	}

	// One that hangs does not keep the program for ever.
	r = newHostRig(t, d.dir, d.dial, nil)
	r.h.stopWait = 50 * time.Millisecond
	ctx, cancel = context.WithCancel(t.Context())
	hang := make(chan struct{})
	defer close(hang)
	r.serve = func(context.Context, int, deskhost.Options) error { cancel(); <-hang; return nil }
	if err := r.run(t, ctx, strings.NewReader("")); err == nil || !strings.Contains(err.Error(), "still be held") {
		t.Fatalf("got %v", err)
	}
}

func TestStoppingWhileDevicesAreMade(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	ctx, cancel := context.WithCancel(t.Context())
	made, hold := r.h.devices, make(chan struct{})
	r.h.devices = func() (hostDevices, error) { cancel(); <-hold; return made() }
	if err := r.run(t, ctx, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	close(hold)
	within(t, "devices made too late to be closed", func() bool { return r.closed.Load() == 1 })
	if len(r.served) != 0 {
		t.Fatal("hosted after the stop")
	}
}

// q ends the trying of encoders too, which can take half a minute, and says
// nothing about an ffmpeg that was only cut short.
func TestStoppingWhileEncodersAreTried(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	made, ended := r.h.devices, make(chan struct{})
	typed, keys := io.Pipe()
	defer keys.Close()
	r.h.devices = func() (hostDevices, error) {
		dev, err := made()
		dev.video = func(ctx context.Context, _ string) (*ffvideo.Source, string, error) {
			go io.WriteString(keys, "q\n")
			select {
			case <-ctx.Done():
				close(ended)
			case <-time.After(5 * time.Second):
			}
			return nil, "", errors.New("cut short")
		}
		return dev, err
	}
	if err := r.run(t, t.Context(), typed); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Fatal("encoders were tried on after q")
	}
	if out := r.stdout.String(); strings.Contains(out, "ffmpeg") {
		t.Fatalf("said %q", out)
	}
}

// blockedWriter is a console whose window somebody is selecting text in:
// Windows then holds every write.
type blockedWriter struct{ hold chan struct{} }

func (b blockedWriter) Write(p []byte) (int, error) { <-b.hold; return len(p), nil }

func TestOutputNeverWaitsForTheConsole(t *testing.T) {
	b := blockedWriter{make(chan struct{})}
	defer close(b.hold)
	out := newHostOutput(b, b)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 5000 {
			out.line("state")
			io.WriteString(out.log(), "a log line\n")
		}
		out.flush(50 * time.Millisecond)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a blocked console held the host up")
	}
}

// What says nothing about the viewer is told apart from a no.
func TestMissedPeersAreToldFromARefusal(t *testing.T) {
	ask := func(t *testing.T, a *hostAPI, missed bool) {
		t.Helper()
		_, err := a.peers()
		if err == nil || errors.Is(err, deskhost.ErrNoAnswer) != missed {
			t.Errorf("%v: missed %v, want %v", err, !missed, missed)
		}
	}
	stub := func(t *testing.T, dir string, answer http.HandlerFunc) *hostAPI {
		srv := httptest.NewServer(answer)
		t.Cleanup(srv.Close)
		return newHostAPI(dir, func(ctx context.Context) (net.Conn, error) { return dialTo(ctx, srv.Listener.Addr().String()) }, nil)
	}
	t.Run("late", func(t *testing.T) {
		d := newFakeDaemon(t)
		d.hang = 600 * time.Millisecond
		a := newHostAPI(d.dir, d.dial, nil)
		ask(t, a, true)
		d.set(func() { d.hang = 0 })
		if _, err := a.peers(); err != nil {
			t.Errorf("the next question: %v", err)
		}
	})
	t.Run("not listening", func(t *testing.T) {
		d := newFakeDaemon(t)
		d.srv.Close()
		ask(t, newHostAPI(d.dir, d.dial, nil), true)
	})
	t.Run("cut off", func(t *testing.T) {
		d := newFakeDaemon(t)
		ask(t, stub(t, d.dir, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "100")
			w.Write([]byte("[{"))
		}), true)
	})
	t.Run("credential refused", func(t *testing.T) {
		d, other := newFakeDaemon(t), newFakeDaemon(t)
		ask(t, newHostAPI(other.dir, d.dial, nil), false)
	})
	t.Run("no credential", func(t *testing.T) {
		d := newFakeDaemon(t)
		ask(t, newHostAPI(t.TempDir(), d.dial, nil), false)
	})
	t.Run("an error of the daemon", func(t *testing.T) {
		d := newFakeDaemon(t)
		d.code = http.StatusServiceUnavailable
		ask(t, newHostAPI(d.dir, d.dial, nil), false)
	})
	t.Run("not readable", func(t *testing.T) {
		d := newFakeDaemon(t)
		ask(t, stub(t, d.dir, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("hello")) }), false)
	})
	for _, no := range []error{errOtherDaemon, errNoDaemonService} {
		t.Run(no.Error()[:20], func(t *testing.T) {
			d := newFakeDaemon(t)
			ask(t, newHostAPI(d.dir, d.dial, func(net.Conn) error { return fmt.Errorf("%w (why)", no) }), false)
		})
	}
	for _, r := range rawReplies {
		t.Run("reply: "+r.name, func(t *testing.T) {
			ask(t, newHostAPI(newFakeDaemon(t).dir, answerRaw(t, r.reply), nil), r.missed)
		})
	}
}

// rawReplies are bytes for an answer, after which the connection closes.
// Nothing at all, or the start of a good answer, is no answer. What cannot be
// read is one.
var rawReplies = []struct {
	name, reply string
	missed      bool
}{
	{"nothing", "", true},
	{"the head is cut after a line", "HTTP/1.1 200 OK\r\nContent-Length: 30\r\n", true},
	{"the body is cut", "HTTP/1.1 200 OK\r\nContent-Length: 30\r\n\r\n[{", true},
	{"a chunk is cut", "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n10\r\n[{", true},
	{"garbage", "hello\r\n\r\n", false},
	{"bytes", "\x00\x01\x02", false},
	{"a bad status line", "HTTP/1.1 abc OK\r\n\r\n", false},
	{"a broken header", "HTTP/1.1 200 OK\r\nbroken header\r\n\r\n[]", false},
	{"a bad length", "HTTP/1.1 200 OK\r\nContent-Length: x\r\n\r\n[]", false},
	{"two lengths", "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nContent-Length: 3\r\n\r\n[]", false},
	{"a broken chunk", "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\nzz\r\n[]\r\n", false},
	{"garbage that names a closed connection", "http: server closed idle connection\r\n\r\n", false},
}

// answerRaw is a dial to a program that reads a request, writes reply and
// closes the connection.
func answerRaw(t *testing.T, reply string) func(context.Context) (net.Conn, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Read(make([]byte, 4096))
			io.WriteString(c, reply)
			c.Close()
		}
	}()
	return func(ctx context.Context) (net.Conn, error) { return dialTo(ctx, ln.Addr().String()) }
}

// closedConn is a connection that the other side has closed.
type closedConn struct{ net.Conn }

func (closedConn) Read([]byte) (int, error) { return 0, io.EOF }
func (closedConn) Write([]byte) (int, error) {
	return 0, &net.OpError{Op: "write", Net: "tcp", Err: syscall.ECONNRESET}
}
func (closedConn) Close() error { return nil }

// A daemon that stops may close a connection before the request is on it. What
// net/http says of that depends on who comes first, and one of its errors has
// no name to compare with. All of them are no answer.
func TestConnectionClosedAtOnceIsNoAnswer(t *testing.T) {
	seen := map[string]int{}
	for range 300 {
		hc := &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			return closedConn{}, nil
		}}}
		_, _, err := getLocal(context.Background(), hc, "/localapi/session-peers")
		if err == nil || !unanswered(err) {
			t.Fatalf("%v: counts as an answer", err)
		}
		seen[err.Error()]++
	}
	t.Log(seen)
	if !unanswered(errors.New(serverClosedIdle)) {
		t.Error("the error without a name counts as an answer")
	}
}
