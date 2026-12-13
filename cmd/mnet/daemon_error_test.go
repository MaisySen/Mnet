//go:build !windows

package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/localapi"
)

func TestCLIDaemonErrorProcess(t *testing.T) {
	if os.Getenv("MNET_DAEMON_ERROR_TEST_PROCESS") != "1" {
		return
	}
	os.Args = append([]string{"mnet", "--state", os.Getenv("MNET_DAEMON_ERROR_TEST_STATE")}, strings.Fields(os.Getenv("MNET_DAEMON_ERROR_TEST_ARGS"))...)
	main()
	os.Exit(0)
}

// The most common failure is simply that mnetd is not running (or runs with
// another state directory or user). The CLI printed the raw transport error,
// such as `Post "http://mnetd/localapi/down": dial unix ...: connection
// refused`, which names an internal URL and gives no next step.
func TestCLIExplainsUnreachableDaemon(t *testing.T) {
	run := func(dir, args string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLIDaemonErrorProcess$")
		command.Env = append(os.Environ(), "MNET_DAEMON_ERROR_TEST_PROCESS=1", "MNET_DAEMON_ERROR_TEST_STATE="+dir, "MNET_DAEMON_ERROR_TEST_ARGS="+args)
		output, err := command.CombinedOutput()
		if err == nil {
			t.Fatalf("mnet %s succeeded without a daemon: %s", args, output)
		}
		return string(output)
	}
	// Never started here: no capability file in the selected directory.
	empty := t.TempDir()
	for _, args := range []string{"status", "down", "up", "ip", "ping peer"} {
		output := run(empty, args)
		if strings.Contains(output, "http://mnetd") || !strings.Contains(output, "start mnetd") || !strings.Contains(output, "--state") {
			t.Errorf("mnet %s without daemon state: %q", args, output)
		}
	}
	// Stopped uncleanly: capability and a dead socket remain.
	dir, err := os.MkdirTemp("/tmp", "mnet-dead-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if _, err := localapi.EnsureToken(dir); err != nil {
		t.Fatal(err)
	}
	network, address := daemon.SocketPath(dir)
	listener, err := net.Listen(network, address)
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	listener.Close()
	if _, err := os.Lstat(filepath.Join(dir, "mnetd.sock")); err != nil {
		t.Fatal("fixture did not leave a dead socket")
	}
	for _, args := range []string{"status", "down", "up"} {
		output := run(dir, args)
		if strings.Contains(output, "http://mnetd") || strings.Contains(output, "dial unix") || !strings.Contains(output, "start mnetd") {
			t.Errorf("mnet %s with a stopped daemon: %q", args, output)
		}
	}
}
