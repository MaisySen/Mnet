//go:build !windows

package main

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A service manager stops the control plane with SIGTERM on every restart
// and upgrade. A request that is in flight at that moment must still be
// answered, a device waiting in a map long poll must not hold the stop up,
// and the process must end by itself with a clean status.
func TestTerminationAnswersRequestsInFlightAndExitsCleanly(t *testing.T) {
	base, cmd, logs := startControl(t, "-default-network", "home")
	addr := strings.TrimPrefix(base, "http://")

	// A device waiting for approval, parked in a map long poll.
	_, joined := joinKeyless(t, base, 1)
	poll, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer poll.Close()
	fmt.Fprintf(poll, "GET /api/map?since=999999 HTTP/1.1\r\nHost: %s\r\nX-Node-ID: %s\r\nX-Node-Token: %s\r\n\r\n", addr, joined.NodeID, joined.NodeToken)

	// An operator sign-in whose body has not arrived yet.
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	body := `{"password":"fixture"}`
	fmt.Fprintf(conn, "POST /admin/api/login HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", addr, len(body))
	time.Sleep(300 * time.Millisecond)

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprint(conn, body)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("a request in flight when the server was told to stop got no answer: %v\n%s", err, logs.String())
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("in-flight sign-in: %s", resp.Status)
	}

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("exit after SIGTERM: %v\n%s", err, logs.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatalf("still running 8 seconds after SIGTERM with one long poll open\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "stopped") {
		t.Fatalf("the log does not record the stop:\n%s", logs.String())
	}
}
