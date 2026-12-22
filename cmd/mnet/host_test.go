package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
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
	// As an ordinary person: only the read-only capability can be read.
	if err := os.Remove(d.dir + "/local-api-token"); err != nil {
		t.Fatal(err)
	}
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
	r.h = newHost(newHostAPI(dir, dial, verify), newHostOutput(r.stdout, io.Discard), func(context.Context, string, string) int { return 0 })
	r.h.devices = func() (hostDevices, error) {
		r.made.Add(1)
		return hostDevices{capturer: deskCapturer{&r.closed}, check: func() error { return nil }}, nil
	}
	r.h.serve = func(ctx context.Context, o deskhost.Options) error {
		r.mu.Lock()
		r.served = append(r.served, o)
		n := len(r.served)
		r.mu.Unlock()
		return r.serve(ctx, n, o)
	}
	r.h.addressInUse = func(err error) bool { return errors.Is(err, errInUseFake) }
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

func approverFor(box func(context.Context, string, string) int) *hostApprover {
	a := &hostApprover{box: box, now: func() time.Time { return time.Now() }, show: func(string, string) {}}
	return a
}

// slowClock makes every dialog look as if it was read first.
func slowClock() func() time.Time {
	var n atomic.Int64
	return func() time.Time { return time.Unix(n.Add(10), 0) }
}

func TestApproverTimeoutDefaultsToNo(t *testing.T) {
	never := func(ctx context.Context, _, _ string) int { <-ctx.Done(); return boxYes }
	a := approverFor(never)
	a.now = slowClock()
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

func TestOnlyYesApproves(t *testing.T) {
	const boxNo, boxTimedOut = 7, 32000
	for _, code := range []int{-1, 0, 1, 2, 3, 4, 5, boxNo, 8, 9, 10, 11, boxTimedOut, 0x10006, boxYes} {
		a := approverFor(func(context.Context, string, string) int { return code })
		a.now = slowClock()
		a.Tell(deskhost.StateAskingView)
		if got := a.AskView("phone", time.Second); got != (code == boxYes) {
			t.Errorf("viewing with answer %d: %v", code, got)
		}
		a.Tell(deskhost.StateAskingControl)
		if got := a.AskControl("phone", time.Second); got != (code == boxYes) {
			t.Errorf("control with answer %d: %v", code, got)
		}
	}
}

// The dialog comes in front of whatever is being typed: a y meant for
// another window must not let anybody in.
func TestYesBeforeReadingIsAskedAgain(t *testing.T) {
	var clock atomic.Int64
	shown := 0
	a := approverFor(func(context.Context, string, string) int {
		shown++
		if shown == 3 {
			clock.Add(int64(2 * time.Second))
		} else {
			clock.Add(int64(200 * time.Millisecond))
		}
		return boxYes
	})
	a.now = func() time.Time { return time.Unix(0, clock.Load()) }
	a.Tell(deskhost.StateAskingView)
	if !a.AskView("phone", 5*time.Second) || shown != 3 {
		t.Fatalf("the question was shown %d times, want 3", shown)
	}
}

func TestMootQuestionCloses(t *testing.T) {
	open := make(chan struct{}, 1)
	box := func(ctx context.Context, _, _ string) int { open <- struct{}{}; <-ctx.Done(); return boxYes }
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
			a.now = slowClock()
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
	for _, want := range []string{"whole mouse and keyboard", "goes on seeing", "\n\n    \"phone (Sam)\"\n\n", "30 seconds"} {
		if !strings.Contains(text, want) {
			t.Errorf("the control question lacks %q:\n%s", want, text)
		}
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
	for name, source := range map[string]func() (*ffvideo.Source, error){
		"no ffmpeg":   func() (*ffvideo.Source, error) { return nil, exec.ErrNotFound },
		"no encoder":  func() (*ffvideo.Source, error) { return nil, errors.New("no encoder") },
		"nil, nil":    func() (*ffvideo.Source, error) { return nil, nil },
		"error, both": func() (*ffvideo.Source, error) { return &ffvideo.Source{}, errors.New("late") },
	} {
		video, note := hostVideo(source)
		if video != nil {
			t.Errorf("%s: %#v", name, video)
		}
		if !strings.Contains(note, "ffmpeg") || strings.Contains(note, "\n") {
			t.Errorf("%s: %q", name, note)
		}
	}
	if video, note := hostVideo(func() (*ffvideo.Source, error) { return &ffvideo.Source{}, nil }); video == nil || note != "" {
		t.Errorf("a source that works: %v %q", video, note)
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

func slowerClock(step time.Duration) func() time.Time {
	var n atomic.Int64
	return func() time.Time { return time.Unix(0, n.Add(int64(step))) }
}

func TestAddressInUseIsSaidPlainly(t *testing.T) {
	d := newFakeDaemon(t)
	r := newHostRig(t, d.dir, d.dial, nil)
	r.serve = func(context.Context, int, deskhost.Options) error { return errInUseFake }
	err := r.run(t, t.Context(), strings.NewReader(""))
	if err == nil || !strings.Contains(err.Error(), "already hosts sessions") || len(r.served) != 1 {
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
