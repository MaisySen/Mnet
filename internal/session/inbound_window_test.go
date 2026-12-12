package session

import (
	"bytes"
	"crypto/sha256"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The inbound budget is a 16 MiB window, not a per-session allowance: the host
// and viewer loops return each frame's charge as they consume it. This moves
// more than one window through the host's input and chat loops, the viewer's chat
// and screen loops and one file transfer, and requires every charge returned.
func TestInboundWindowIsReturnedByHostAndViewerLoops(t *testing.T) {
	jpegBytes := fixtureJPEG(t, 0)
	c1, c2 := net.Pipe()
	ln := &oneShotListener{ch: make(chan net.Conn, 1)}
	ln.ch <- c2
	hosted := make(chan *Host, 1)
	fileDir := t.TempDir()
	chatAtHost := make(chan int, 64)
	inj := &fakeInjector{}
	go func() {
		m, err := Listen(ln, "desk-1", func(Hello, net.Addr) (bool, string) { return true, "" })
		if err != nil {
			hosted <- nil
			return
		}
		hosted <- ServeHostWithOptions(m, fakeCapturer{img: jpegBytes}, inj, 60, HostOptions{FileDir: fileDir, OnChat: func(cm ChatMessage) { chatAtHost <- len(cm.Text) }})
	}()
	m, err := Dial(c1, "laptop-1")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	chatAtViewer := make(chan int, 64)
	frames := make(chan struct{}, 1)
	v := ConnectViewerWithOptions(m, ViewerOptions{OnChat: func(cm ChatMessage) { chatAtViewer <- len(cm.Text) }, OnFrame: func(ScreenFrame) {
		select {
		case frames <- struct{}{}:
		default:
		}
	}})
	host := <-hosted
	if host == nil {
		t.Fatal("host handshake failed")
	}
	defer host.Stop()

	// 20 x 900 KiB in each direction is more than the 16 MiB window.
	text := strings.Repeat("m", 900<<10)
	const lines = 20
	for i := 0; i < lines; i++ {
		if err := v.SendChat("laptop-1", text); err != nil {
			t.Fatal(err)
		}
		if err := host.SendChat("desk-1", text); err != nil {
			t.Fatal(err)
		}
		if err := v.SendInput(InputEvent{Kind: "key", Text: text[:1000]}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		got  chan int
	}{{"host", chatAtHost}, {"viewer", chatAtViewer}} {
		for i := 0; i < lines; i++ {
			select {
			case n := <-c.got:
				if n != len(text) {
					t.Fatalf("%s chat line %d had %d bytes", c.name, i, n)
				}
			case <-m.Closed():
				t.Fatalf("session closed after %d of %d %s chat lines", i, lines, c.name)
			case <-time.After(20 * time.Second):
				t.Fatalf("%s chat stalled after %d of %d lines", c.name, i, lines)
			}
		}
	}

	// A 20 MiB file crosses the same window through a dynamic stream.
	data := bytes.Repeat([]byte("mnet-window-"), (20<<20)/12)
	source := filepath.Join(t.TempDir(), "large.bin")
	if err := os.WriteFile(source, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SendFile(m, source); err != nil {
		t.Fatalf("large transfer: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(fileDir, "large.bin"))
	if err != nil || sha256.Sum256(got) != sha256.Sum256(data) {
		t.Fatalf("received file differs: %v (%d bytes)", err, len(got))
	}
	select {
	case <-frames:
	case <-time.After(5 * time.Second):
		t.Fatal("screen stopped after the transfers")
	}
	// Everything consumed: only frames still queued for a loop may be charged.
	deadline := time.Now().Add(5 * time.Second)
	for host.Mux.inboundBytes.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := host.Mux.inboundBytes.Load(); n != 0 {
		t.Fatalf("host kept %d bytes of inbound budget after consuming every frame", n)
	}
	inj.mu.Lock()
	injected := len(inj.evs)
	inj.mu.Unlock()
	if injected != lines {
		t.Fatalf("host applied %d of %d input events", injected, lines)
	}
	if n := m.inboundBytes.Load(); n < 0 || n > maxInboundBytes {
		t.Fatalf("viewer inbound budget out of range: %d", n)
	}
	select {
	case <-m.Closed():
		t.Fatal("session did not survive moving more than one window")
	default:
	}
}
