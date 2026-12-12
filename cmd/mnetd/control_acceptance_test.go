package main

// Manual-only disposable attended-control acceptance counterpart. No production
// endpoint includes this test. The loopback command server is not shipped.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/proofnet"
	"fintex.au/mnet/internal/session"
)

type acceptanceScreen struct {
	tick   atomic.Uint32
	inputs atomic.Uint32
}

func (s *acceptanceScreen) Geometry() (int, int) { return 320, 480 }
func (s *acceptanceScreen) Capture() ([]byte, bool, error) {
	im := image.NewRGBA(image.Rect(0, 0, 320, 480))
	n := s.tick.Add(1)
	for y := 0; y < 480; y++ {
		for x := 0; x < 320; x++ {
			im.SetRGBA(x, y, color.RGBA{30, byte(40 + n%80), 80, 255})
		}
	}
	var b bytes.Buffer
	err := jpeg.Encode(&b, im, nil)
	return b.Bytes(), true, err
}
func (s *acceptanceScreen) Inject(e session.InputEvent) error { s.inputs.Add(1); return nil }

type acceptancePeer struct {
	listener      net.Listener
	mu            sync.Mutex
	peer          *proofNodeT
	mux           *session.Mux
	viewer        *session.Viewer
	vc            *session.ViewerControl
	hc            *session.HostControl
	host          *session.Host
	screen        *acceptanceScreen
	frames        atomic.Uint32
	old           session.ControlStatus
	staleRefused  bool
	admission     string
	diagnostics   map[string]any // fixed booleans, small integers and fixed words only
	diagnosing    bool           // the gated dial has failed; only describing dials follow
	lookupAndroid func() (daemon.SessionPeer, bool)
	dialAndroid   func(context.Context, netip.AddrPort) (net.Conn, error)
}

func (p *acceptancePeer) currentAndroid() (daemon.SessionPeer, bool) {
	if p.lookupAndroid != nil {
		return p.lookupAndroid()
	}
	if p.peer == nil || p.peer.d == nil {
		return daemon.SessionPeer{}, false
	}
	for _, v := range p.peer.d.SessionPeers() {
		if v.Name == "android-emulator" {
			return v, true
		}
	}
	return daemon.SessionPeer{}, false
}
func (p *acceptancePeer) close() {
	if p.host != nil {
		p.host.Stop()
		p.host = nil
	}
	if p.mux != nil {
		p.mux.Close()
	}
	p.mux = nil
	p.viewer = nil
	p.vc = nil
	p.hc = nil
}
func (p *acceptancePeer) command(cmd string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch cmd {
	case "status":
		return nil
	case "viewer":
		p.close()
		p.frames.Store(0)
		p.admission = "queued"
		go p.connectViewer()

	case "request":
		if p.vc == nil {
			return net.ErrClosed
		}
		return p.vc.Request()
	case "cancel":
		if p.vc == nil {
			return net.ErrClosed
		}
		return p.vc.Cancel()
	case "tap", "rawtap":
		if p.viewer == nil {
			return net.ErrClosed
		}
		data, err := os.ReadFile(filepath.Join(os.Getenv("MNET_CONTROL_ROOT"), "target.json"))
		if err != nil {
			return err
		}
		var point struct{ X, Y, Width, Height int }
		if json.Unmarshal(data, &point) != nil || point.Width < 1 || point.Height < 1 {
			return net.ErrClosed
		}
		g := p.viewer.Geometry()
		if g == nil {
			return net.ErrClosed
		}
		event := session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: point.X * g.Width / point.Width, Y: point.Y * g.Height / point.Height}
		if cmd == "rawtap" {
			st := p.vc.Snapshot()
			event.ControlSession = st.Session
			event.ControlRequest = st.Request
			return p.mux.SendJSON(session.StreamInput, session.PriInteractive, event)
		}
		return p.viewer.SendInput(event)
	case "host", "unsupported", "accept-next-unsupported":
		if cmd != "accept-next-unsupported" {
			p.close()
			p.staleRefused = false
		}
		ln, err := p.hostListener()
		if err != nil {
			return err
		}
		go p.acceptHost(ln, cmd == "host")
	case "allow", "decline", "keep", "pause", "revoke", "stale":
		if p.hc == nil {
			return net.ErrClosed
		}
		s := p.hc.Snapshot()
		switch cmd {
		case "allow", "keep":
			p.old = s
			return p.hc.Decide(s.Session, s.Request, true)
		case "decline":
			p.old = s
			return p.hc.Decide(s.Session, s.Request, false)
		case "pause":
			return p.hc.Pause(s.Session, s.Request)
		case "revoke":
			return p.hc.Revoke(s.Session, s.Request)
		case "stale":
			p.staleRefused = p.hc.Decide(p.old.Session, p.old.Request, true) != nil
			return nil
		}
	case "close":
		p.close()
	default:
		return net.ErrClosed
	}
	return nil
}
func (p *acceptancePeer) setAdmission(outcome string) {
	p.mu.Lock()
	p.admission = outcome
	p.mu.Unlock()
}
func (p *acceptancePeer) connectViewer() {
	target, ok := p.currentAndroid()
	if !ok {
		p.setAdmission("no-authorized-peer")
		return
	}
	p.setAdmission("dialing")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	dial := p.dialAndroid
	if dial == nil {
		dial = func(ctx context.Context, addr netip.AddrPort) (net.Conn, error) {
			return p.peer.net.DialContextTCPAddrPort(ctx, addr)
		}
	}
	before := p.androidPath()
	conn, err := dial(ctx, netip.AddrPortFrom(netip.MustParseAddr(target.IPv4), 5909))
	if err != nil {
		// The outcome is already decided. What follows only describes the
		// failure; it is recorded before the outcome is published so the
		// fixture reads both together, and it can never turn into a pass.
		p.describeDialFailure(err, before, target)
		p.setAdmission("tcp-dial-failed")
		return
	}
	p.setAdmission("hello-pending")
	conn.SetDeadline(time.Now().Add(20 * time.Second))
	m, err := session.DialWithControl(conn, "control-peer", func(r session.HelloReply, from net.Addr) error {
		now, ok := p.currentAndroid()
		if !ok || now.PublicKey != target.PublicKey || r.NodeName != "android-emulator" {
			return net.ErrClosed
		}
		return nil
	}, true)
	if err != nil {
		p.setAdmission("hello-failed")
		return
	}
	conn.SetDeadline(time.Time{})
	p.mu.Lock()
	defer p.mu.Unlock()
	p.admission = "admitted"
	p.mux = m
	p.vc = session.NewViewerControl(nil)
	p.viewer = session.ConnectViewerWithOptions(m, session.ViewerOptions{Control: p.vc, OnFrame: func(f session.ScreenFrame) {
		if _, err := jpeg.Decode(bytes.NewReader(f.Image)); err == nil {
			p.frames.Add(1)
		}
	}})
}

// androidPath is this peer's WireGuard view of the Android device. It holds
// no address: an endpoint is reduced to the kind of address it is.
type androidPath struct {
	known     bool
	kind      string // none, relay, loopback, private or public
	handshake int64  // seconds since the last handshake, -1 for none
	rx, tx    int64
}

func (p *acceptancePeer) androidPath() androidPath {
	if p.peer == nil || p.peer.d == nil {
		return androidPath{handshake: -1, kind: "none"}
	}
	for _, v := range p.peer.d.PeerStatuses() {
		if v.Name != "android-emulator" {
			continue
		}
		return androidPath{known: true, kind: endpointKind(v.Endpoint, v.Relay), handshake: v.LastHandshake, rx: v.Rx, tx: v.Tx}
	}
	return androidPath{handshake: -1, kind: "none"}
}

func endpointKind(endpoint string, relay bool) string {
	if relay {
		return "relay"
	}
	ap, err := netip.ParseAddrPort(endpoint)
	if err != nil {
		return "none"
	}
	switch a := ap.Addr().Unmap(); {
	case a.IsLoopback():
		return "loopback"
	case a.IsPrivate(), a.IsLinkLocalUnicast():
		return "private"
	default:
		return "public"
	}
}

func dialErrorKind(err error) string {
	var timeout net.Error
	text := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "timeout"
	case strings.Contains(text, "refused"):
		return "refused"
	case strings.Contains(text, "reset"):
		return "reset"
	case strings.Contains(text, "unreachable"), strings.Contains(text, "no route"):
		return "unreachable"
	}
	return "other"
}

// admissionRedialBudget bounds the diagnostic dials after a failed admission.
// Android's fixture waits 60 seconds for an outcome; the first dial took 8.
const admissionRedialBudget = 30 * time.Second

// describeDialFailure records why the one admission dial may have failed:
// where this peer was sending, whether anything came back during the dial,
// and how long the same dial keeps failing afterwards. The later dials are
// closed at once and admit nobody.
func (p *acceptancePeer) describeDialFailure(err error, before androidPath, target daemon.SessionPeer) {
	failed := p.androidPath()
	d := map[string]any{
		"dial_error":              dialErrorKind(err),
		"path_known":              failed.known,
		"endpoint_before":         before.kind,
		"endpoint_at_failure":     failed.kind,
		"handshake_age_before":    before.handshake,
		"handshake_age_failure":   failed.handshake,
		"sent_during_dial":        failed.tx > before.tx,
		"received_during_dial":    failed.rx > before.rx,
		"received_before_dial":    before.rx > 0,
		"redial_seconds":          -1,
		"endpoint_at_redial":      "none",
		"handshake_age_at_redial": -1,
	}
	// The phone reads this flag to tell an opening packet that arrived
	// during the gated dial from one that arrived during the dials below.
	p.mu.Lock()
	p.diagnosing = true
	p.mu.Unlock()
	if p.peer != nil && p.peer.net != nil && p.dialAndroid == nil {
		start := time.Now()
		for time.Since(start) < admissionRedialBudget {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			conn, e := p.peer.net.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(netip.MustParseAddr(target.IPv4), 5909))
			cancel()
			if e == nil {
				conn.Close()
				now := p.androidPath()
				d["redial_seconds"] = int(time.Since(start).Seconds())
				d["endpoint_at_redial"] = now.kind
				d["handshake_age_at_redial"] = now.handshake
				break
			}
		}
	}
	p.mu.Lock()
	p.diagnostics = d
	p.mu.Unlock()
}

// Called under the command mutex. Listen succeeds before readiness is reported.
func (p *acceptancePeer) hostListener() (net.Listener, error) {
	if p.listener != nil {
		return p.listener, nil
	}
	ln, err := p.peer.net.ListenTCPAddrPort(netip.AddrPortFrom(p.peer.ip, 5909))
	if err != nil {
		return nil, err
	}
	p.listener = ln
	return ln, nil
}
func (p *acceptancePeer) acceptHost(ln net.Listener, capable bool) {
	// The listener deadline is owned by the outer bounded test process.
	m, err := session.Listen(ln, "control-peer", func(h session.Hello, from net.Addr) (bool, string) {
		target, ok := p.currentAndroid()
		if !ok || h.NodeName != "android-emulator" {
			return false, "denied"
		}
		name, _, matched := daemon.MatchSessionPeer(p.peer.d.SessionPeers(), h.NodeName, from)
		return matched && name == target.Name, "denied"
	})
	if err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.host != nil {
		p.host.Stop()
	}
	p.screen = &acceptanceScreen{}
	p.mux = m
	p.hc = session.NewHostControl(nil)
	p.host = session.ServeHostWithOptions(m, p.screen, p.screen, 8, session.HostOptions{Control: p.hc, NegotiateControl: capable})
}
func (p *acceptancePeer) status() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	state := session.ControlStatus{State: "unavailable"}
	if p.vc != nil {
		state = p.vc.Snapshot()
	}
	if p.hc != nil {
		state = p.hc.Snapshot()
	}
	closed := true
	if p.mux != nil {
		select {
		case <-p.mux.Closed():
		default:
			closed = false
		}
	}
	inputs := uint32(0)
	if p.screen != nil {
		inputs = p.screen.inputs.Load()
	}
	return map[string]any{"control": state, "frames": p.frames.Load(), "inputs": inputs, "closed": closed, "stale_refused": p.staleRefused, "listener_ready": p.listener != nil, "admission": p.admission, "diagnosing": p.diagnosing, "diagnostics": p.diagnostics, "authorized_peer": func() bool { _, ok := p.currentAndroid(); return ok }()}
}
func TestControlAcceptancePeer(t *testing.T) {
	path := os.Getenv("MNET_CONTROL_CONFIG")
	if path == "" {
		t.Skip("manual disposable acceptance only")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Fatal("disposable public CI only")
	}
	var cfg struct{ Server, Network, Key, Root string }
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &cfg) != nil {
		t.Fatal("private config invalid")
	}
	peer, err := newProofNode(cfg.Root, "control-peer", cfg.Server, cfg.Network, "control-peer", cfg.Key, false)
	if err != nil {
		t.Fatal("fixture setup failed")
	}
	defer peer.d.Down()
	os.Setenv("MNET_CONTROL_ROOT", cfg.Root)
	p := &acceptancePeer{peer: peer}
	defer func() {
		p.close()
		if p.listener != nil {
			p.listener.Close()
		}
	}()
	http.HandleFunc("/command", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.Error(w, "method", 405)
			return
		}
		var v struct{ Command string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 128)).Decode(&v) != nil {
			http.Error(w, "input", 400)
			return
		}
		err := p.command(v.Command)
		result := p.status()
		result["ok"] = err == nil
		json.NewEncoder(w).Encode(result)
	})
	ready, _ := json.Marshal(map[string]string{"ipv4": peer.ip.String()})
	os.WriteFile(filepath.Join(cfg.Root, "ready.json"), ready, 0600)
	server := &http.Server{Addr: "127.0.0.1:8081", ReadHeaderTimeout: 3 * time.Second}
	if err := server.ListenAndServe(); err != nil {
		t.Fatal("fixture loopback server stopped")
	}
}

// The fixture must admit later connections on one listener instead of rebinding
// a port still occupied by the just-ended accepted TCP connection.
func TestControlAcceptancePersistentListenerReconnect(t *testing.T) {
	dev, n, err := proofnet.CreateNetTUN([]netip.Addr{netip.MustParseAddr("100.64.0.1")}, nil, 1280)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	p := &acceptancePeer{peer: &proofNodeT{net: n, ip: netip.MustParseAddr("100.64.0.1")}}
	defer func() {
		if p.listener != nil {
			p.listener.Close()
		}
	}()
	var previous session.ControlStatus
	for i := 0; i < 3; i++ {
		ln, err := p.hostListener()
		if err != nil {
			t.Fatal(err)
		}
		ready := make(chan *session.HostControl, 1)
		end := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			m, e := session.Listen(ln, "fixture", func(session.Hello, net.Addr) (bool, string) { return true, "" })
			if e != nil {
				return
			}
			c := session.NewHostControl(nil)
			screen := &acceptanceScreen{}
			h := session.ServeHostWithOptions(m, screen, screen, 8, session.HostOptions{Control: c, NegotiateControl: true})
			ready <- c
			<-end
			h.Stop()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		conn, e := n.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(p.peer.ip, 5909))
		cancel()
		if e != nil {
			t.Fatal(e)
		}
		m, e := session.DialWithControl(conn, "android", nil, true)
		if e != nil {
			t.Fatal(e)
		}
		vc := session.NewViewerControl(nil)
		session.ConnectViewerWithOptions(m, session.ViewerOptions{Control: vc})
		hc := <-ready
		until := time.Now().Add(time.Second)
		for vc.Snapshot().State != "available" && time.Now().Before(until) {
			time.Sleep(time.Millisecond)
		}
		now := vc.Snapshot()
		if now.State != "available" || now.Session == previous.Session || vc.BindInput(&session.InputEvent{}) == nil {
			t.Fatal("reconnect inherited grant or lacked fresh available")
		}
		if i > 0 && hc.Decide(previous.Session, previous.Request, true) == nil {
			t.Fatal("prior-session answer accepted")
		}
		if err := vc.Request(); err != nil {
			t.Fatal(err)
		}
		until = time.Now().Add(time.Second)
		for hc.Snapshot().State != "pending" && time.Now().Before(until) {
			time.Sleep(time.Millisecond)
		}
		previous = hc.Snapshot()
		if err := hc.Decide(previous.Session, previous.Request, true); err != nil {
			t.Fatal(err)
		}
		close(end)
		<-done
		m.Close()
	}
}

func TestControlAcceptanceSyntheticCaptureAndRefusedUnreadyCommands(t *testing.T) {
	s := &acceptanceScreen{}
	frame, changed, err := s.Capture()
	if err != nil || !changed {
		t.Fatal("capture unavailable")
	}
	im, err := jpeg.Decode(bytes.NewReader(frame))
	if err != nil || im.Bounds().Dx() != 320 || im.Bounds().Dy() != 480 {
		t.Fatal("invalid synthetic target")
	}
	if err := s.Inject(session.InputEvent{}); err != nil || s.inputs.Load() != 1 {
		t.Fatal("fixture input counter")
	}
	p := &acceptancePeer{}
	for _, cmd := range []string{"request", "cancel", "tap", "rawtap", "allow", "decline", "keep", "pause", "revoke", "stale", "unknown"} {
		if p.command(cmd) == nil {
			t.Fatalf("unready fixture command accepted: %s", cmd)
		}
	}
	status := p.status()
	if status["closed"] != true || status["inputs"] != uint32(0) {
		t.Fatal("unready status")
	}
}

func TestControlAcceptanceListenerFailureDoesNotClaimReady(t *testing.T) {
	dev, n, err := proofnet.CreateNetTUN([]netip.Addr{netip.MustParseAddr("100.64.0.1")}, nil, 1280)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	addr := netip.MustParseAddrPort("100.64.0.1:5909")
	occupied, err := n.ListenTCPAddrPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	p := &acceptancePeer{peer: &proofNodeT{net: n, ip: addr.Addr()}}
	if p.command("host") == nil {
		t.Fatal("listener collision silently reported ready")
	}
	if p.status()["listener_ready"] != false {
		t.Fatal("failed listener published")
	}
}

func TestControlAcceptanceAdmissionFixedOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		lookup func() (daemon.SessionPeer, bool)
		dial   func(context.Context, netip.AddrPort) (net.Conn, error)
		want   string
	}{
		{name: "absent", lookup: func() (daemon.SessionPeer, bool) { return daemon.SessionPeer{}, false }, want: "no-authorized-peer"},
		{name: "dial", lookup: func() (daemon.SessionPeer, bool) { return daemon.SessionPeer{IPv4: "100.64.0.2"}, true }, dial: func(context.Context, netip.AddrPort) (net.Conn, error) { return nil, net.ErrClosed }, want: "tcp-dial-failed"},
		{name: "hello", lookup: func() (daemon.SessionPeer, bool) { return daemon.SessionPeer{IPv4: "100.64.0.2"}, true }, dial: func(context.Context, netip.AddrPort) (net.Conn, error) { a, b := net.Pipe(); b.Close(); return a, nil }, want: "hello-failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &acceptancePeer{lookupAndroid: tc.lookup, dialAndroid: tc.dial}
			p.connectViewer()
			st := p.status()
			if st["admission"] != tc.want || st["closed"] != true {
				t.Fatal(st)
			}
			if st["admission"] == "admitted" {
				t.Fatal("failed operation claimed admission")
			}
		})
	}
}

func TestControlAcceptanceDialFailureIsDescribedNotExcused(t *testing.T) {
	p := &acceptancePeer{
		lookupAndroid: func() (daemon.SessionPeer, bool) { return daemon.SessionPeer{IPv4: "100.64.0.2"}, true },
		dialAndroid: func(ctx context.Context, _ netip.AddrPort) (net.Conn, error) {
			return nil, context.DeadlineExceeded
		},
	}
	p.connectViewer()
	st := p.status()
	if st["admission"] != "tcp-dial-failed" {
		t.Fatal("a described failure is still a failure: ", st["admission"])
	}
	d, _ := st["diagnostics"].(map[string]any)
	if d["dial_error"] != "timeout" || d["redial_seconds"] != -1 || d["endpoint_at_failure"] != "none" {
		t.Fatal(d)
	}
	for key, value := range d {
		switch v := value.(type) {
		case bool, int, int64:
		case string:
			if !map[string]bool{"none": true, "relay": true, "loopback": true, "private": true, "public": true, "timeout": true, "refused": true, "reset": true, "unreachable": true, "other": true}[v] {
				t.Fatalf("%s carries free text %q", key, v)
			}
		default:
			t.Fatalf("%s has an unlisted type", key)
		}
	}
	for endpoint, want := range map[string]string{"127.0.0.1:9": "loopback", "10.1.0.4:9": "private", "172.17.0.1:9": "private", "20.1.2.3:9": "public", "": "none", "not-an-address": "none"} {
		if got := endpointKind(endpoint, false); got != want {
			t.Fatalf("%q is %s, want %s", endpoint, got, want)
		}
	}
	if endpointKind("relay:anything", true) != "relay" {
		t.Fatal("a relayed endpoint was not named as one")
	}
}

func TestControlAcceptanceArmFontSessionDoesNotCloseCurrent(t *testing.T) {
	dev, n, err := proofnet.CreateNetTUN([]netip.Addr{netip.MustParseAddr("100.64.0.1")}, nil, 1280)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ready := make(chan *session.Mux, 1)
	go func() {
		m, e := session.Listen(ln, "fixture", func(session.Hello, net.Addr) (bool, string) { return true, "" })
		if e == nil {
			ready <- m
		}
	}()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	client, err := session.DialWithControl(conn, "android", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	active := <-ready
	defer active.Close()
	p := &acceptancePeer{peer: &proofNodeT{net: n, ip: netip.MustParseAddr("100.64.0.1")}, mux: active, screen: &acceptanceScreen{}}
	defer func() {
		if p.listener != nil {
			p.listener.Close()
		}
	}()
	if err := p.command("accept-next-unsupported"); err != nil {
		t.Fatal(err)
	}
	if p.mux != active || p.status()["closed"] != false || p.listener == nil {
		t.Fatal("font preparation closed live session instead of only arming next accept")
	}
}
