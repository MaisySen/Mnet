//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/session"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// Actual native host approval/capture and the built CLI viewer, on separate
// owned X displays. Local API identity evidence is an explicit fixture, not
// proof of a live workspace/Multies integration or physical computers.
func TestAttendedX11BuiltViewOnlyClient(t *testing.T) { builtNativeViewerFixture(t, false) }
func TestAttendedX11BuiltPointerClient(t *testing.T)  { builtNativeViewerFixture(t, true) }
func builtNativeViewerFixture(t *testing.T, pointer bool) {
	if os.Getenv("MNET_NATIVE_VIEWER_TEST") != "1" {
		t.Skip("requires two disposable X displays and built viewer")
	}
	fixturePeer := "Fixture native view-only client"
	if pointer {
		fixturePeer = "Fixture native pointer client"
	}
	dir := os.Getenv("MNET_ATTENDED_ARTIFACTS")
	viewerBin := os.Getenv("MNET_VIEWER_EXECUTABLE")
	viewerDisplay := os.Getenv("MNET_VIEWER_DISPLAY")
	if dir == "" || viewerBin == "" || viewerDisplay == "" {
		t.Fatal("explicit fixture paths/displays required")
	}
	mode := os.Getenv("MNET_VIEWER_CASE")
	if mode == "" {
		mode = "local-end"
	}
	switch mode {
	case "local-end", "pending-close", "decline", "host-end", "authority-loss", "display-loss", "pointer", "pending-terminate", "live-terminate", "pending-root-shrink", "live-root-shrink", "live-root-transient", "pointer-root-shrink", "pointer-root-transient", "first-screen-stall":
	default:
		t.Fatal("unsupported fixture case")
	}
	current := func() bool { _, err := os.Stat(filepath.Join(dir, "withdraw-authority")); return os.IsNotExist(err) }
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	state := t.TempDir()
	token, err := localapi.EnsureToken(state)
	if err != nil {
		t.Fatal(err)
	}
	network, addr := daemon.SocketPath(state)
	api, err := net.Listen(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	// Keep the product session port, but own a separate loopback address for
	// this disposable fixture. Concurrent viewers must not borrow its host.
	var suffix [3]byte
	if _, err = rand.Read(suffix[:]); err != nil {
		t.Fatal(err)
	}
	address := fmt.Sprintf("127.%d.%d.%d", suffix[0], suffix[1], int(suffix[2])%254+1)
	ln, err := net.Listen("tcp", net.JoinHostPort(address, "5909"))
	if err != nil {
		t.Fatal("owned fixture loopback session unavailable", err)
	}
	defer ln.Close()
	peer := daemon.SessionPeer{Name: "fixture-host", IPv4: address, PublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}
	server := &http.Server{Handler: localapi.RequireToken(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/localapi/status":
			json.NewEncoder(w).Encode(&daemon.Status{Status: "up", NodeName: "fixture-viewer", Peers: []daemon.PeerStatus{{Name: peer.Name, IPv4: peer.IPv4}}})
		case "/localapi/session-peers":
			if current() {
				json.NewEncoder(w).Encode([]daemon.SessionPeer{peer})
			} else {
				json.NewEncoder(w).Encode([]daemon.SessionPeer{})
			}
		default:
			http.NotFound(w, r)
		}
	}))}
	go server.Serve(api)
	defer server.Close()
	ui, err := newAttendedUI()
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(filepath.Join(dir, "viewer.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	entry := "view"
	if pointer {
		entry = "point"
	}
	args := []string{"--state", state, "session", entry, peer.Name}
	if os.Getenv("MNET_VIEWER_CHOOSER") == "1" {
		args = []string{"--state", state, "session", "browse"}
	}
	if os.Getenv("MNET_VIEWER_HOME") == "1" {
		args = []string{"--state", state, "open"}
	}
	cmd := exec.CommandContext(ctx, viewerBin, args...)
	cmd.Env = append([]string{}, os.Environ()...)
	for i, v := range cmd.Env {
		if strings.HasPrefix(v, "DISPLAY=") {
			cmd.Env[i] = "DISPLAY=" + viewerDisplay
		}
	}
	cmd.Stdout = log
	cmd.Stderr = log
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	stage := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, "stage"), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "viewer.pid"), []byte(fmt.Sprint(cmd.Process.Pid)), 0600); err != nil {
		t.Fatal(err)
	}
	stage("view")
	// Same rule as the product host loop: the control stream is negotiated
	// only for a hello that advertises it, never from this fixture's own mode.
	negotiateControl := false
	host, err := listenAttendedSessionWithApproval(ln, peer.Name, 15*time.Second, func(h session.Hello, from net.Addr, conn net.Conn) (bool, string) {
		if h.NodeName != "fixture-viewer" {
			return false, "wrong fixture peer"
		}
		// No host capture/input exists until the real local prompt accepts.
		if !approveAttendedConnection(ctx, ui, fixturePeer, conn, current) {
			return false, "local viewing decision"
		}
		negotiateControl = h.ControlV1
		return true, "local viewing decision"
	})
	if mode == "pending-close" || mode == "pending-terminate" || mode == "decline" || mode == "pending-root-shrink" {
		if err == nil {
			host.Close()
			t.Fatal("retired/declined view reached capture")
		}
		err = cmd.Wait()
		if (mode == "pending-close" || mode == "pending-terminate") && err != nil {
			t.Fatal(err)
		}
		if mode == "pending-root-shrink" && err == nil {
			t.Fatal("changed local root did not report failure")
		}
		if mode == "decline" && err == nil {
			t.Fatal("decline did not report refusal")
		}
		stage("done")
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	var target *xgb.Conn
	var targetWindow xproto.Window
	var nativeClicks, nativeKeys, nativeScroll atomic.Int32
	targetJoined := make(chan struct{})
	if pointer {
		target, err = xgb.NewConn()
		if err != nil {
			t.Fatal(err)
		}
		defer target.Close()
		screen := xproto.Setup(target).DefaultScreen(target)
		targetWindow, err = xproto.NewWindowId(target)
		if err != nil {
			t.Fatal(err)
		}
		if err = xproto.CreateWindowChecked(target, screen.RootDepth, targetWindow, screen.Root, 0, 0, screen.WidthInPixels, screen.HeightInPixels, 0, xproto.WindowClassInputOutput, screen.RootVisual, xproto.CwBackPixel|xproto.CwEventMask, []uint32{0x416fa8, xproto.EventMaskButtonPress | xproto.EventMaskKeyPress}).Check(); err != nil {
			t.Fatal(err)
		}
		defer xproto.DestroyWindow(target, targetWindow)
		xproto.MapWindowChecked(target, targetWindow).Check()
		target.Sync()
		go func() {
			defer close(targetJoined)
			for {
				ev, err := target.WaitForEvent()
				if err != nil || ev == nil {
					return
				}
				switch e := ev.(type) {
				case xproto.ButtonPressEvent:
					if e.Detail == 1 {
						n := nativeClicks.Add(1)
						os.WriteFile(filepath.Join(dir, "native-clicks"), []byte(fmt.Sprint(n)), 0600)
					}
					if e.Detail == 4 {
						n := nativeScroll.Add(1)
						os.WriteFile(filepath.Join(dir, "native-scroll"), []byte(fmt.Sprint(n)), 0600)
					}
				case xproto.KeyPressEvent:
					nativeKeys.Add(1)
				case xproto.ClientMessageEvent:
					if e.Type == xproto.AtomString && e.Data.Data32[0] == 0x4d4e4554 {
						return
					}
				}
			}
		}()
		defer func() { target.Close(); <-targetJoined }()
	}
	rawCapture, err := newCapturer(state)
	if err != nil {
		t.Fatal(err)
	}
	safety, err := newAttendedSafety()
	if err != nil {
		t.Fatal(err)
	}
	defer safety.Close()
	var injected atomic.Int32
	capture := &observedViewCapture{Capturer: rawCapture, t: t, suppress: mode == "first-screen-stall"}
	if negotiateControl != pointer {
		t.Fatalf("built viewer advertised control_v1=%v for pointer=%v", negotiateControl, pointer)
	}
	_, sessionDone := serveAttendedSession(ctx, host, fixturePeer, negotiateControl, namesStop{ui, safety.Shortcut()}, capture, func() (session.Injector, error) {
		injected.Add(1)
		if pointer {
			backend, err := testAttendedProcessInjector()
			if err != nil {
				return nil, err
			}
			return &observedPointerProcess{backend.(*attendedProcessInjector), t}, nil
		}
		return nil, errors.New("view-only must not create input")
	}, attendedSafetyAuthorized(safety, current), nil)
	done := bindAttendedSafety(ctx, host, safety, sessionDone, func(err error) { t.Errorf("native safety cleanup: %v", err) })
	stage("live")
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err = <-exited:
		cleanExit := mode == "local-end" || mode == "pointer" || mode == "live-terminate" || mode == "first-screen-stall" && os.Getenv("MNET_VIEWER_HOME") == "1"
		if cleanExit && err != nil {
			t.Fatal(err)
		}
		if !cleanExit && err == nil {
			t.Fatal("failure path did not report viewer termination")
		}
	case <-ctx.Done():
		t.Fatal("viewer did not stop", ctx.Err())
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("host owned capture/UI not joined")
	}
	if pointer {
		if injected.Load() != 3 {
			t.Fatal("pointer grants should create exactly three native owners; declines/revoked view never create one", injected.Load())
		}
		// Joined native cleanup has completed. A same-connection event marker
		// drains all preceding target events before asserting exact counts.
		marker := xproto.ClientMessageEvent{Format: 32, Window: targetWindow, Type: xproto.AtomString, Data: xproto.ClientMessageDataUnionData32New([]uint32{0x4d4e4554, 0, 0, 0, 0})}
		if err = xproto.SendEventChecked(target, false, targetWindow, 0, string(marker.Bytes())).Check(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-targetJoined:
		case <-ctx.Done():
			t.Fatal("native event drain not joined")
		}
		presses, keys, scrolls := nativeClicks.Load(), nativeKeys.Load(), nativeScroll.Load()
		if presses != 2 || keys != 0 || scrolls != 1 {
			t.Fatal("actual target expected two allowed native clicks and no keyboard/declined/revoked input", presses, keys, scrolls)
		}
		screen := xproto.Setup(target).DefaultScreen(target)
		point, err := xproto.QueryPointer(target, screen.Root).Reply()
		if err != nil || point.Mask&xproto.ButtonMask1 != 0 {
			t.Fatal("native button left held", point, err)
		}
	} else if injected.Load() != 0 {
		t.Fatal("view-only created host injector")
	}
	if mode == "local-end" && capture.deltas.Load() == 0 {
		t.Fatal("actual captured desktop delta was not sent")
	}
	stage("done")
}

type observedViewCapture struct {
	session.Capturer
	deltas   atomic.Int32
	calls    atomic.Int32
	t        *testing.T
	suppress bool
}

func (c *observedViewCapture) CaptureDelta() ([]byte, []session.Tile, error) {
	source, ok := c.Capturer.(session.DeltaCapturer)
	if !ok {
		return nil, nil, errors.New("fixture requires actual delta capturer")
	}
	call := c.calls.Add(1)
	if c.t != nil && call == 1 {
		c.t.Log("capture diagnostic: first call started")
	}
	started := time.Now()
	if c.suppress {
		return nil, nil, nil
	}
	full, tiles, err := source.CaptureDelta()
	if c.t != nil && (call == 1 || err != nil) {
		// Fixed aggregate evidence only. Never log desktop content, image
		// hashes, exact sizes, private paths or a backend's arbitrary error.
		elapsed := "under100ms"
		if time.Since(started) >= time.Second {
			elapsed = "atleast1s"
		} else if time.Since(started) >= 100*time.Millisecond {
			elapsed = "100ms-to1s"
		}
		c.t.Logf("capture diagnostic: first=%t full=%t tiles=%t failed=%t duration=%s", call == 1, len(full) > 0, len(tiles) > 0, err != nil, elapsed)
	}
	if err == nil && len(full) == 0 && len(tiles) > 0 {
		c.deltas.Add(1)
	}
	return full, tiles, err
}

// ScreenSize is what the input of this screen is checked against, which a
// scaled picture of it is not.
func (c *observedViewCapture) ScreenSize() (int, int) { return screenSize(c.Capturer) }
func (c *observedViewCapture) Close() error {
	if closer, ok := c.Capturer.(interface{ Close() error }); ok {
		return closer.Close()
	}
	return nil
}

// Preserve every native-process interface while retaining the exact failing
// operation in the fixture log. This adds no retries or changed outcomes.
type observedPointerProcess struct {
	*attendedProcessInjector
	t *testing.T
}

func (p *observedPointerProcess) InjectAuthorized(ev session.InputEvent, live func() bool) error {
	err := p.attendedProcessInjector.InjectAuthorized(ev, live)
	if err != nil {
		p.t.Logf("native pointer dispatch kind=%s action=%s failed: %v", ev.Kind, ev.Action, err)
	}
	return err
}
func (p *observedPointerProcess) Close() error {
	err := p.attendedProcessInjector.Close()
	p.t.Logf("native pointer owner Close: %v", err)
	return err
}
