//go:build !windows

package main

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// On SIGTERM the server stores last-seen times and endpoints once, inside
// the grace, and exits cleanly.
func TestTerminationFlushesTheStateKeptByMulties(t *testing.T) {
	m := newStateMulties(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	cmd := exec.Command(os.Args[0], "-listen", addr, "-data", filepath.Join(t.TempDir(), "state.json"), "-admin-password", "fixture", "-default-network", "home", "-state-store", "multies", "-multies-url", m.srv.URL, "-state-scope", "control.test")
	cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1", "MNET_MULTIES_SECRET=" + fixtureMultiesSecret, "MNET_STATE_KEY=" + fixtureStateKey(t)}
	logs := &lockedBuffer{}
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	base := "http://" + addr
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.Header.Get("X-Mnet-State") == "ready" {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("never ready: %s", logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	body := `{"network":"home","name":"phone","pubkey":"` + base64.StdEncoding.EncodeToString(make([]byte, 32)) + `"}`
	resp, err := http.Post(base+"/api/join", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var joined netmap.JoinResponse
	json.NewDecoder(resp.Body).Decode(&joined)
	resp.Body.Close()
	// The device joins again with its credential: only its last-seen time
	// changes, which waits for a flush.
	req, _ := http.NewRequest("POST", base+"/api/join", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Node-ID", joined.NodeID)
	req.Header.Set("X-Node-Token", joined.NodeToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("repeat join: %v %v", err, resp)
	}
	resp.Body.Close()
	before := len(m.writes())
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("exit after SIGTERM: %v\n%s", err, logs.String())
		}
	case <-time.After(9 * time.Second):
		t.Fatalf("still running 9 seconds after SIGTERM\n%s", logs.String())
	}
	if got := m.writes(); len(got) != before+1 || got[len(got)-1] != "write" {
		t.Fatalf("writes on stop %v (before %d)\n%s", got, before, logs.String())
	}
}
