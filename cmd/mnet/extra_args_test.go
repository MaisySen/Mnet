//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/localapi"
)

func TestCLIExtraArgsProcess(t *testing.T) {
	if os.Getenv("MNET_EXTRA_TEST_PROCESS") != "1" {
		return
	}
	os.Args = append([]string{"mnet", "--state", os.Getenv("MNET_EXTRA_TEST_STATE")}, strings.Fields(os.Getenv("MNET_EXTRA_TEST_ARGS"))...)
	main()
	os.Exit(0)
}

// The global --state flag is only read before the command. `mnet down --state
// DIR` ignored the trailing words and stopped the daemon of the state
// directory selected so far (the default one), not DIR's. Commands that take
// no arguments must refuse extra words before contacting any daemon.
func TestCLICommandsWithoutArgumentsRefuseExtraWords(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "mnet-extra-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	token, err := localapi.EnsureToken(dir)
	if err != nil {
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
		_ = json.NewEncoder(w).Encode(daemon.Status{Status: "up", IPv4: "100.64.0.7"})
	}))}
	go server.Serve(listener)
	defer server.Close()
	run := func(args string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLIExtraArgsProcess$")
		command.Env = append(os.Environ(), "MNET_EXTRA_TEST_PROCESS=1", "MNET_EXTRA_TEST_STATE="+dir, "MNET_EXTRA_TEST_ARGS="+args)
		output, err := command.CombinedOutput()
		return string(output), err
	}
	for _, args := range []string{"down --state /other/state", "down now", "ip --state /other/state", "version --json"} {
		output, err := run(args)
		if err == nil || !strings.Contains(output, "usage: mnet "+strings.Fields(args)[0]) {
			t.Errorf("mnet %s: err=%v output=%q", args, err, output)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("refused commands still made %d daemon request(s)", requests.Load())
	}
	// The exact commands keep working.
	if output, err := run("down"); err != nil || strings.TrimSpace(output) != "down" {
		t.Fatalf("mnet down: %v %q", err, output)
	}
	if output, err := run("ip"); err != nil || strings.TrimSpace(output) != "100.64.0.7" {
		t.Fatalf("mnet ip: %v %q", err, output)
	}
	if output, err := run("version"); err != nil || !strings.HasPrefix(output, "mnet ") {
		t.Fatalf("mnet version: %v %q", err, output)
	}
}
