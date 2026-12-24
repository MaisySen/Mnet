//go:build !windows

package main

import (
	"context"
	"encoding/json"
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
)

// `mnet session` printed a usage that left out `point`; `session send` and
// `session log` ignored trailing words; and a file that cannot be sent was
// only noticed after the host had been dialed (and, when attended, asked).
// Each is refused from the arguments alone, before any daemon request.
func TestSessionCommandLineIsCheckedBeforeAnyConnection(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "mnet-session-usage-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	token, err := localapi.EnsureToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	audit := `{"at":"2026-01-02T03:04:05Z","event":"accept","viewer":"laptop","source_ip":"100.64.0.9"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "sessions.jsonl"), []byte(audit), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	network, address := daemon.SocketPath(dir)
	listener, err := net.Listen(network, address)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := &http.Server{Handler: localapi.RequireToken(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_ = json.NewEncoder(w).Encode(daemon.Status{Status: "down"})
	}))}
	go server.Serve(listener)
	defer server.Close()
	run := func(args string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLIExtraArgsProcess$")
		command.Env = append(os.Environ(), "MNET_EXTRA_TEST_PROCESS=1", "MNET_EXTRA_TEST_STATE="+dir, "MNET_EXTRA_TEST_ARGS="+args)
		output, err := command.CombinedOutput()
		return string(output), err
	}
	output, err := run("session")
	if err == nil {
		t.Fatalf("bare `mnet session` succeeded: %q", output)
	}
	for _, line := range []string{"mnet session browse", "mnet session web <peer>", "mnet session view <peer>", "mnet session point <peer>", "mnet session connect <peer>", "mnet session send <peer> <file>", "mnet session host", "mnet session log"} {
		if !strings.Contains(output, line) {
			t.Errorf("session usage omits %q: %q", line, output)
		}
	}
	missing := filepath.Join(dir, "absent.bin")
	for _, c := range []struct{ args, want string }{
		{"session send laptop " + filepath.Join(dir, "sessions.jsonl") + " extra", "usage: mnet session send <peer> <file>"},
		{"session log extra", "usage: mnet session log"},
		{"session web laptop phone", "usage: mnet session web <peer>"},
		{"session host", "Windows"}, // and nothing is shared here
		{"session host laptop", "usage: mnet session host"},
		{"session connect laptop --send-file " + missing, "absent.bin"},
		{"session send laptop " + missing, "absent.bin"},
		{"session connect laptop --send-file " + filepath.Join(dir, "folder"), "not a regular file"},
		{"session send laptop " + filepath.Join(dir, "folder"), "not a regular file"},
	} {
		output, err := run(c.args)
		if err == nil || !strings.Contains(output, c.want) {
			t.Errorf("mnet %s: err=%v output=%q, want refusal mentioning %q", c.args, err, output, c.want)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("refused session commands still made %d daemon request(s)", requests.Load())
	}
	// The exact commands keep working.
	if output, err := run("session log"); err != nil || !strings.Contains(output, "laptop") {
		t.Fatalf("mnet session log: %v %q", err, output)
	}
}
