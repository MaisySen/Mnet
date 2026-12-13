package session

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
)

// Refusal reasons are written by the remote endpoint and surface verbatim in
// CLI and app error text. They can fill a 1 MiB DATA frame and carry terminal
// control sequences, so the returned error must be bounded and printable.
func TestRemoteRefusalReasonsAreBoundedPrintableErrors(t *testing.T) {
	hostile := "no\x1b[2J\x1b]0;owned\x07\r\nmnet: session established\u009b‮" + strings.Repeat("R", 200000)
	check := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("refusal reported success")
		}
		text := err.Error()
		if !strings.Contains(text, "refused: no") {
			t.Fatalf("refusal lost its reason: %.80q", text)
		}
		if len(text) > 512 {
			t.Fatalf("remote reason produced a %d byte error", len(text))
		}
		for _, r := range text {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				t.Fatalf("remote control character %U reached error text %.120q", r, text)
			}
		}
	}
	t.Run("hello", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		go Listen(ln, "host", func(Hello, net.Addr) (bool, string) { return false, hostile })
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		m, err := Dial(conn, "viewer")
		if m != nil {
			m.Close()
		}
		check(t, err)
	})
	t.Run("file", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		hosts := make(chan *Mux, 1)
		go func() {
			m, _ := Listen(ln, "host", func(Hello, net.Addr) (bool, string) { return true, "" })
			hosts <- m
		}()
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		viewer, err := Dial(conn, "viewer")
		if err != nil {
			t.Fatal(err)
		}
		defer viewer.Close()
		host := <-hosts
		if host == nil {
			t.Fatal("host handshake failed")
		}
		defer host.Close()
		host.OnStream(func(s Stream) {
			_ = host.SendJSON(s.ID, PriBulk, FileAccept{OK: false, Reason: hostile})
		})
		path := filepath.Join(t.TempDir(), "offer.txt")
		if err := os.WriteFile(path, []byte("payload"), 0o600); err != nil {
			t.Fatal(err)
		}
		check(t, SendFile(viewer, path))
	})
}
