package main

// A proof-only userspace peer for the native kernel-interface CI fixture.
// It has no OS TCP listener: connections must cross WireGuard to proofnet.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/session"
	"golang.zx2c4.com/wireguard/tun"
	"image/jpeg"
	"io"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestNativeKernelPeerFixture(t *testing.T) {
	path := os.Getenv("MNET_NATIVE_PEER_CONFIG")
	if path == "" {
		t.Skip("disposable native kernel CI fixture only")
	}
	if !nativePeerAllowed(os.Getenv) {
		t.Fatal("requires a disposable GitHub Actions runner, or MNET_NATIVE_PEER_OPERATOR_RUN=1 from scripts/phone-connected-journey.py")
	}
	// ViewOnly and ScreenSeconds are for a run with a person at the phone:
	// nothing asks to control it, and there is time to answer its question.
	var config struct {
		Server, Network, Key, Root string
		ViewOnly                   bool
		ScreenSeconds              int
		StartSeconds               int // how long to wait for screen-start; 600 when unset
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("read private fixture configuration")
	}
	if json.Unmarshal(data, &config) != nil || config.Server == "" || config.Network == "" || config.Key == "" || config.Root == "" {
		t.Fatal("invalid private fixture configuration")
	}
	trace := &nativePeerTrace{}
	peer, err := newProofNodeWithTUN(config.Root, "userspace-peer", config.Server, config.Network, "userspace-peer", config.Key, false, func(dev tun.Device) tun.Device { trace.Device = dev; return trace })
	if err != nil {
		t.Fatal("proof peer setup failed")
	}
	defer peer.d.Down()
	listener, err := peer.net.ListenTCPAddrPort(netip.AddrPortFrom(peer.ip, 45993))
	if err != nil {
		t.Fatal("proof peer listen failed")
	}
	defer listener.Close()
	ready, _ := json.Marshal(map[string]any{"ipv4": peer.ip.String(), "port": 45993})
	if os.WriteFile(filepath.Join(config.Root, "peer-ready.json"), ready, 0o600) != nil {
		t.Fatal("write private fixture readiness")
	}
	done := make(chan os.Signal, 1)
	signal.Notify(done, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(done)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveNativePeerHash(conn)
		}
	}()
	screenWait := 90 * time.Second
	if config.ScreenSeconds > 0 {
		screenWait = time.Duration(config.ScreenSeconds) * time.Second
	}
	startWait := 600 * time.Second
	if config.StartSeconds > 0 {
		startWait = time.Duration(config.StartSeconds) * time.Second
	}
	go nativePeerScreenProof(peer, config.Root, config.ViewOnly, startWait, screenWait)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			data, _ := json.Marshal(trace.snapshot())
			// Private staging file is read only through a fixed boolean allowlist.
			_ = os.WriteFile(filepath.Join(config.Root, "peer-packets.json"), data, 0o600)
		}
	}
}

func nativePeerResponse() []byte {
	return bytes.Repeat([]byte("reverse-native-peer-proof"), (4<<20)/25+1)[:4<<20]
}

func serveNativePeerHash(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	hash := sha256.New()
	if _, err := io.CopyN(hash, conn, 4<<20); err != nil {
		return
	}
	if _, err := conn.Write(hash.Sum(nil)); err != nil {
		return
	}
	response := nativePeerResponse()
	if _, err := io.Copy(conn, bytes.NewReader(response)); err != nil {
		return
	}
	got := make([]byte, sha256.Size)
	expected := sha256.Sum256(response)
	if _, err := io.ReadFull(conn, got); err != nil || !bytes.Equal(got, expected[:]) {
		return
	}
	_, _ = conn.Write([]byte("OK"))
}

func TestNativePeerHashProtocol(t *testing.T) {
	t.Run("receiver hash acknowledges exact payload", func(t *testing.T) {
		client, server := net.Pipe()
		defer client.Close()
		go serveNativePeerHash(server)
		payload := bytes.Repeat([]byte("kernel-peer-proof"), (4<<20)/17+1)[:4<<20]
		_ = client.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := client.Write(payload); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, sha256.Size)
		if _, err := io.ReadFull(client, got); err != nil {
			t.Fatal(err)
		}
		expected := sha256.Sum256(payload)
		if !bytes.Equal(got, expected[:]) {
			t.Fatal("receiver hash differs")
		}
		response := make([]byte, 4<<20)
		if _, err := io.ReadFull(client, response); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(response, nativePeerResponse()) {
			t.Fatal("reverse payload differs")
		}
		reverseHash := sha256.Sum256(response)
		if _, err := client.Write(reverseHash[:]); err != nil {
			t.Fatal(err)
		}
		ack := make([]byte, 2)
		if _, err := io.ReadFull(client, ack); err != nil || string(ack) != "OK" {
			t.Fatal("reverse receiver hash not acknowledged")
		}
	})
	t.Run("truncated payload does not acknowledge", func(t *testing.T) {
		client, server := net.Pipe()
		done := make(chan struct{})
		go func() { serveNativePeerHash(server); close(done) }()
		_ = client.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := client.Write([]byte("short")); err != nil {
			t.Fatal(err)
		}
		client.Close()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("truncated receiver leaked")
		}
	})
}

func TestNativePeerHashRejectsReverseMismatch(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	go serveNativePeerHash(server)
	_ = client.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.CopyN(client, bytes.NewReader(make([]byte, 4<<20)), 4<<20); err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(io.Discard, client, sha256.Size+(4<<20)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write(make([]byte, sha256.Size)); err != nil {
		t.Fatal(err)
	}
	ack := make([]byte, 2)
	if n, err := client.Read(ack); n != 0 || err == nil {
		t.Fatal("invalid reverse receiver hash accepted")
	}
}

// Traces only the disposable fixture's packet boundaries, never packet bytes.
type nativePeerTrace struct {
	tun.Device
	inboundTCP, outboundTCP, inboundSYN, outboundSYNACK atomic.Bool
}

func nativePeerTCP(packet []byte) (tcp, syn, synack bool) {
	if len(packet) < 40 || packet[0]>>4 != 4 || packet[9] != 6 {
		return
	}
	h := int(packet[0]&15) * 4
	if h < 20 || len(packet) < h+20 {
		return
	}
	src, dst := int(packet[h])<<8|int(packet[h+1]), int(packet[h+2])<<8|int(packet[h+3])
	if src != 45993 && dst != 45993 {
		return
	}
	flags := packet[h+13]
	return true, flags&2 != 0 && flags&16 == 0, flags&18 == 18
}
func (p *nativePeerTrace) Read(b [][]byte, sizes []int, offset int) (int, error) {
	n, err := p.Device.Read(b, sizes, offset)
	for i := 0; i < n; i++ {
		tcp, _, ack := nativePeerTCP(b[i][offset : offset+sizes[i]])
		if tcp {
			p.outboundTCP.Store(true)
		}
		if ack {
			p.outboundSYNACK.Store(true)
		}
	}
	return n, err
}
func (p *nativePeerTrace) Write(b [][]byte, offset int) (int, error) {
	for _, packet := range b {
		tcp, syn, _ := nativePeerTCP(packet[offset:])
		if tcp {
			p.inboundTCP.Store(true)
		}
		if syn {
			p.inboundSYN.Store(true)
		}
	}
	return p.Device.Write(b, offset)
}
func (p *nativePeerTrace) snapshot() map[string]bool {
	return map[string]bool{"peerInboundTCP": p.inboundTCP.Load(), "peerOutboundTCP": p.outboundTCP.Load(), "peerInboundSYN": p.inboundSYN.Load(), "peerOutboundSYNACK": p.outboundSYNACK.Load()}
}
func TestNativePeerTCPFlags(t *testing.T) {
	packet := make([]byte, 40)
	packet[0] = 0x45
	packet[9] = 6
	packet[22] = byte(45993 >> 8)
	packet[23] = byte(45993 & 255)
	packet[33] = 2
	if tcp, syn, ack := nativePeerTCP(packet); !tcp || !syn || ack {
		t.Fatal("SYN classification")
	}
	packet[33] = 18
	if tcp, syn, ack := nativePeerTCP(packet); !tcp || syn || !ack {
		t.Fatal("SYNACK classification")
	}
	for _, bad := range [][]byte{nil, packet[:30], make([]byte, 40)} {
		if tcp, _, _ := nativePeerTCP(bad); tcp {
			t.Fatal("invalid packet accepted")
		}
	}
	if len((&nativePeerTrace{}).snapshot()) != 4 {
		t.Fatal("diagnostic disclosure changed")
	}
}

// The hosted runner is disposable. Anywhere else this peer runs only for the
// script that says so, which gives it a server and a key of its own making.
func nativePeerAllowed(env func(string) string) bool {
	return env("GITHUB_ACTIONS") == "true" || env("MNET_NATIVE_PEER_OPERATOR_RUN") == "1"
}

// The device to view. An empty marker is the emulator fixture's: its device
// has a fixed name. A marker with an IPv4 address names the device itself.
// Anything else names nothing.
func nativePeerScreenTarget(marker []byte, peers []daemon.PeerStatus) string {
	text := strings.TrimSpace(string(marker))
	if text == "" {
		for _, p := range peers {
			if p.Name == "android-emulator" {
				return p.IPv4
			}
		}
		return ""
	}
	if addr, err := netip.ParseAddr(text); err == nil && addr.Is4() {
		return addr.String()
	}
	return ""
}

// Opt-in marker exists only in the disposable Android fixture and in an
// operator's run with a phone.
func nativePeerScreenProof(peer *proofNodeT, root string, viewOnly bool, startWait, wait time.Duration) {
	marker, ok := nativePeerAwaitMarker(root, startWait, time.Second)
	if !ok {
		return
	}
	var attempts nativePeerAttempts
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		target := nativePeerScreenTarget(marker, peer.d.Status().Peers)
		if target == "" {
			time.Sleep(time.Second)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		conn, err := peer.net.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(netip.MustParseAddr(target), 5909))
		cancel()
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		attempts.reached.Add(1)
		attempts.write(root)
		conn.SetDeadline(time.Now().Add(75 * time.Second))
		mux, err := session.DialWithControl(conn, "userspace-peer", nil, true)
		if err != nil {
			conn.Close()
			time.Sleep(time.Second)
			continue
		}
		attempts.admitted.Add(1)
		attempts.write(root)
		conn.SetDeadline(time.Time{})
		var frames atomic.Int32
		control := session.NewViewerControl(nil)
		controlRequests := 0
		viewer := session.ConnectViewerWithOptions(mux, session.ViewerOptions{Control: control, OnFrame: func(frame session.ScreenFrame) {
			if image, e := jpeg.Decode(bytes.NewReader(frame.Image)); e == nil && image.Bounds().Dx() > 0 && image.Bounds().Dy() > 0 {
				frames.Add(1)
			}
		}})
		for time.Now().Before(deadline) {
			// Compatibility only: explicit request, one retry after the fixture's
			// first decline. Revocation never auto-requests or restores a grant.
			state := control.Snapshot().State
			if !viewOnly && ((state == "available" && controlRequests == 0) || (state == "declined" && controlRequests == 1)) {
				if control.Request() == nil {
					controlRequests++
				}
			}
			flags := map[string]bool{"decoded_frames": frames.Load() >= 2, "one_decoded_frame": frames.Load() >= 1, "viewer_connected": true, "geometry_received": viewer.Geometry() != nil, "closed_after_stop": false}
			if viewOnly && frames.Load() >= 1 {
				// Seen is enough. Close, so the phone is not left being watched.
				data, _ := json.Marshal(flags)
				writeScreenProof(root, data)
				mux.Close()
				return
			}
			if frames.Load() >= 2 {
				var point struct{ X, Y, Width, Height int }
				if data, e := os.ReadFile(filepath.Join(root, "input-target.json")); e == nil && json.Unmarshal(data, &point) == nil && point.Width > 0 && point.Height > 0 {
					if geometry := viewer.Geometry(); geometry != nil {
						_ = viewer.SendInput(session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: point.X * geometry.Width / point.Width, Y: point.Y * geometry.Height / point.Height})
					}
				}
			}
			select {
			case <-mux.Closed():
				flags["closed_after_stop"] = true
				data, _ := json.Marshal(flags)
				writeScreenProof(root, data)
				return
			default:
			}
			data, _ := json.Marshal(flags)
			writeScreenProof(root, data)
			time.Sleep(200 * time.Millisecond)
		}
		mux.Close()
		return
	}
}

// How far the viewer got, as two counts and nothing else: connections that
// reached the phone's sharing port, and sessions the phone let in.
type nativePeerAttempts struct{ reached, admitted atomic.Int32 }

func (a *nativePeerAttempts) write(root string) {
	data, _ := json.Marshal(map[string]int32{"reached": a.reached.Load(), "admitted": a.admitted.Load()})
	path := filepath.Join(root, "screen-attempts.next")
	if os.WriteFile(path, data, 0o600) == nil {
		_ = os.Rename(path, filepath.Join(root, "screen-attempts.json"))
	}
}

// The screen-start marker's contents, once it is there, or false after wait.
func nativePeerAwaitMarker(root string, wait, poll time.Duration) ([]byte, bool) {
	deadline := time.Now().Add(wait)
	for {
		if data, err := os.ReadFile(filepath.Join(root, "screen-start")); err == nil {
			return data, true
		}
		if !time.Now().Before(deadline) {
			return nil, false
		}
		time.Sleep(poll)
	}
}

// Atomic replacement avoids transient empty JSON while the runner reads flags.
func writeScreenProof(root string, data []byte) {
	path := filepath.Join(root, "screen-proof.next")
	if os.WriteFile(path, data, 0o600) == nil {
		_ = os.Rename(path, filepath.Join(root, "screen-proof.json"))
	}
}

func TestNativePeerRunsOnlyWhereAskedFor(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(name string) string { return values[name] }
	}
	if nativePeerAllowed(env(nil)) {
		t.Fatal("ran with neither the hosted runner nor the operator's switch")
	}
	if !nativePeerAllowed(env(map[string]string{"GITHUB_ACTIONS": "true"})) {
		t.Fatal("refused the hosted runner")
	}
	if !nativePeerAllowed(env(map[string]string{"MNET_NATIVE_PEER_OPERATOR_RUN": "1"})) {
		t.Fatal("refused the operator's switch")
	}
	if nativePeerAllowed(env(map[string]string{"MNET_NATIVE_PEER_OPERATOR_RUN": "true"})) {
		t.Fatal("took a value other than 1 for the operator's switch")
	}
}

func TestNativePeerScreenTarget(t *testing.T) {
	peers := []daemon.PeerStatus{{Name: "laptop", IPv4: "100.64.0.9"}, {Name: "android-emulator", IPv4: "100.64.0.2"}}
	// The emulator fixture's marker is empty: the device is found by its fixed name.
	if got := nativePeerScreenTarget(nil, peers); got != "100.64.0.2" {
		t.Fatalf("empty marker: %q", got)
	}
	if got := nativePeerScreenTarget(nil, peers[:1]); got != "" {
		t.Fatalf("no device of that name yet: %q", got)
	}
	// An operator's run names the phone by the address the server gave it.
	if got := nativePeerScreenTarget([]byte("100.64.0.9\n"), peers); got != "100.64.0.9" {
		t.Fatalf("address in the marker: %q", got)
	}
	for _, bad := range []string{"laptop", "100.64.0.9 extra", "fd00::1", "999.1.1.1"} {
		if got := nativePeerScreenTarget([]byte(bad), peers); got != "" {
			t.Fatalf("marker %q was taken as %q", bad, got)
		}
	}
}

func TestNativePeerWaitsForTheMarkerAsLongAsItIsTold(t *testing.T) {
	root := t.TempDir()
	go func() {
		time.Sleep(150 * time.Millisecond)
		_ = os.WriteFile(filepath.Join(root, "screen-start"), []byte("100.64.0.2\n"), 0o600)
	}()
	if _, ok := nativePeerAwaitMarker(root, 50*time.Millisecond, 10*time.Millisecond); ok {
		t.Fatal("took a marker written after the wait")
	}
	marker, ok := nativePeerAwaitMarker(root, 2*time.Second, 10*time.Millisecond)
	if !ok || strings.TrimSpace(string(marker)) != "100.64.0.2" {
		t.Fatalf("marker within the wait: %q %v", marker, ok)
	}
}

func TestNativePeerViewAttemptsAreCountsOnly(t *testing.T) {
	root := t.TempDir()
	var attempts nativePeerAttempts
	attempts.reached.Add(2)
	attempts.admitted.Add(1)
	attempts.write(root)
	data, err := os.ReadFile(filepath.Join(root, "screen-attempts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if json.Unmarshal(data, &got) != nil || len(got) != 2 || got["reached"] != float64(2) || got["admitted"] != float64(1) {
		t.Fatalf("attempts file: %s", data)
	}
}
