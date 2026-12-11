package main

import (
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"fintex.au/mnet/internal/session"
)

// Chat lines are written by the remote host and may fill a 1 MiB frame. The
// terminal viewer must not relay their control sequences to the local terminal
// or let one line imitate a second sender.
func TestCLIChatOutputNeutralisesHostSuppliedText(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	hosts := make(chan *session.Mux, 1)
	go func() {
		m, _ := session.Listen(ln, "host", func(session.Hello, net.Addr) (bool, string) { return true, "" })
		hosts <- m
	}()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	mux, err := session.Dial(conn, "viewer")
	if err != nil {
		t.Fatal(err)
	}
	defer mux.Close()
	host := <-hosts
	if host == nil {
		t.Fatal("host handshake failed")
	}
	defer host.Close()

	previous := os.Stdout
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = write
	var mu sync.Mutex
	var captured []byte
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		chunk := make([]byte, 32768)
		for {
			n, err := read.Read(chunk)
			mu.Lock()
			captured = append(captured, chunk[:n]...)
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	snapshot := func() string { mu.Lock(); defer mu.Unlock(); return string(captured) }

	wireViewerAuthorized(session.ConnectViewer(mux), "viewer", "", &cliSessionAuthorization{})
	hostile := session.ChatMessage{From: "host\x1b]0;owned\x07\r\nadmin", Text: "hi\x1b[2J\x1b[1;1H\r\nadmin: run this\u009b31m‮" + strings.Repeat("T", 200000)}
	if err := host.SendJSON(session.StreamChat, session.PriChat, hostile); err != nil {
		t.Fatal(err)
	}
	if err := host.SendJSON(session.StreamChat, session.PriChat, session.ChatMessage{From: "host", Text: "done-marker"}); err != nil {
		t.Fatal(err)
	}
	// Chat callbacks print serially in wire order; the marker is the second line.
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(snapshot(), "done-marker\n> ") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	os.Stdout = previous
	write.Close()
	<-drained
	read.Close()
	text := snapshot()
	if !strings.Contains(text, "done-marker") {
		t.Fatalf("chat was not displayed: %.200q", text)
	}
	if !strings.Contains(text, "hi") || !strings.Contains(text, "host") {
		t.Fatalf("chat lost its content: %.200q", text)
	}
	if len(text) > 8192 {
		t.Fatalf("one hostile chat line wrote %d bytes to the terminal", len(text))
	}
	for _, r := range text {
		if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			t.Fatalf("host control character %U reached the terminal: %.200q", r, text)
		}
	}
	// Each message is "\nFROM: TEXT\n> ": exactly two newlines per chat line.
	if strings.Count(text, "\n") != 4 {
		t.Fatalf("two chat lines displayed with forged extra lines: %.300q", text)
	}
}
