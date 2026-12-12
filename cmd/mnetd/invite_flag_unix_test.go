//go:build !windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/invite"
	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/netmap"
)

func TestInviteFlagProcess(t *testing.T) {
	if os.Getenv("MNETD_INVITE_TEST_PROCESS") != "1" {
		return
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("MNETD_INVITE_TEST_ARGS")), &args); err != nil {
		t.Fatal(err)
	}
	os.Args = append([]string{"mnetd"}, args...)
	main()
	os.Exit(0)
}

// inviteDaemonCommand prepares the real daemon entry point in its own
// process, with the arguments exactly as a shell hands them over.
func inviteDaemonCommand(t *testing.T, ctx context.Context, args ...string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	encoded, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInviteFlagProcess$")
	command.Env = append(os.Environ(), "MNETD_INVITE_TEST_PROCESS=1", "MNETD_INVITE_TEST_ARGS="+string(encoded),
		"HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, "config"))
	output := &bytes.Buffer{}
	command.Stdout, command.Stderr = output, output
	return command, output
}

// `mnetd -invite "<link>"` is the whole first start of a computer that
// runs the daemon unattended. The link's network and one-time key must
// reach every join attempt, including the ones made again after the
// control plane could not be reached, and the key must stay out of the
// daemon's log and its status.
func TestInviteFlagJoinsAndKeepsRetryingWithTheInvite(t *testing.T) {
	var reachable atomic.Bool
	var mu sync.Mutex
	var joins []netmap.JoinRequest
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/join":
			var request netmap.JoinRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("join request: %v", err)
			}
			mu.Lock()
			joins = append(joins, request)
			mu.Unlock()
			if !reachable.Load() {
				// Drop the connection without an answer, as an outage does.
				if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
					conn.Close()
				}
				return
			}
			json.NewEncoder(w).Encode(netmap.JoinResponse{NodeID: "node", NodeToken: "fixture", Approved: true})
		case "/api/map":
			json.NewEncoder(w).Encode(netmap.Map{Version: 1, Network: netmap.Network{Name: "home"}, Self: netmap.Node{Approved: true, Name: "laptop", IPv4: "100.64.0.9"}})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer control.Close()
	state, err := os.MkdirTemp("", "mnet-invite-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(state)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	command, output := inviteDaemonCommand(t, ctx, "-state", state, "-fake-tun", "-name", "laptop", "-invite", fixtureInvite(control.URL))
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		command.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(15 * time.Second):
			command.Process.Kill()
			<-exited
			t.Error("daemon did not stop on SIGTERM")
		}
	}
	defer stop()

	network, address := daemon.SocketPath(state)
	base := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	defer base.CloseIdleConnections()
	client := &http.Client{Transport: localapi.Transport{StateDir: state, Base: base}, Timeout: 5 * time.Second}
	var statuses strings.Builder
	until := func(label string, ok func(daemon.Status) bool) daemon.Status {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			var st daemon.Status
			select {
			case err := <-exited:
				exited <- err
				t.Fatalf("%s: daemon exited: %v\n%s", label, err, output.String())
			default:
			}
			// Not answering yet is expected while the process starts.
			if response, err := client.Get("http://mnetd/localapi/status"); err == nil {
				raw, _ := io.ReadAll(response.Body)
				response.Body.Close()
				statuses.Write(raw)
				if json.Unmarshal(raw, &st) == nil && ok(st) {
					return st
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: status %q error %q retry %v", label, st.Status, st.LastError, st.StartRetry)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	until("retry after an unreachable control plane", func(st daemon.Status) bool {
		return st.Status == "down" && st.StartRetry != nil && st.StartRetry.Attempt >= 3
	})
	reachable.Store(true)
	st := until("start after the outage", func(st daemon.Status) bool { return st.Status == "up" })
	if st.Network != "home" || st.Server != control.URL || st.NodeName != "laptop" || st.IPv4 != "100.64.0.9" {
		t.Fatalf("status after joining with an invite: %+v", st)
	}
	mu.Lock()
	seen := append([]netmap.JoinRequest(nil), joins...)
	mu.Unlock()
	if len(seen) < 3 {
		t.Fatalf("%d join attempts, want the failed ones and the one that worked", len(seen))
	}
	for i, join := range seen {
		if join.Network != "home" || join.AuthKey != fixtureInviteKey || join.Name != "laptop" {
			t.Fatalf("join attempt %d lost the invite: network %q name %q key given=%v", i+1, join.Network, join.Name, join.AuthKey != "")
		}
	}
	stop()
	logged := output.String()
	notice := "joining home on " + strings.TrimPrefix(control.URL, "http://")
	if strings.Count(logged, notice) != 1 {
		t.Errorf("want the line %q once in the log:\n%s", notice, logged)
	}
	if strings.Contains(logged, fixtureInviteKey) || strings.Contains(statuses.String(), fixtureInviteKey) {
		t.Errorf("the invite's key appeared in the daemon log or status:\n%s", logged)
	}
}

// A refused invite stops the daemon before it creates a state directory,
// takes the lock or opens the local API, and says why.
func TestInviteFlagRefusalStartsNothing(t *testing.T) {
	requested := filepath.Join(t.TempDir(), "requested-state")
	link := invite.Link("https://control.example.com", "home", fixtureInviteKey)
	for _, args := range [][]string{
		{"-state", requested, "-fake-tun", "-up", "-invite", link, "-network", "office"},
		{"-state", requested, "-fake-tun", "-up", "-invite", "home"},
		{"-state", requested, "-fake-tun", "-up", "-server", link},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		command, output := inviteDaemonCommand(t, ctx, args...)
		err := command.Run()
		if ctx.Err() != nil {
			t.Fatalf("mnetd %q kept running: %s", args, output.String())
		}
		cancel()
		if err == nil || !strings.Contains(output.String(), "mnetd: ") || !strings.Contains(output.String(), "invite link") {
			t.Errorf("mnetd %q: err=%v output=%q", args, err, output.String())
		}
		if strings.Contains(output.String(), fixtureInviteKey) {
			t.Errorf("mnetd %q repeated the key: %q", args, output.String())
		}
		if _, err := os.Lstat(requested); !os.IsNotExist(err) {
			t.Fatalf("mnetd %q created its state directory", args)
		}
	}
}

// `mnetd -h` shows how to join before it lists every flag: the quoted
// invite form first, the older flags on the line after it.
func TestDaemonHelpLeadsWithTheInviteForm(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	command, output := inviteDaemonCommand(t, ctx, "-h")
	if err := command.Run(); err != nil {
		t.Fatalf("mnetd -h: %v\n%s", err, output.String())
	}
	lines := strings.Split(output.String(), "\n")
	if len(lines) < 4 || !strings.HasPrefix(lines[0], "mnetd - the Mnet node daemon") || lines[1] != "" {
		t.Fatalf("unexpected start of mnetd -h: %q", lines[:min(len(lines), 4)])
	}
	if !strings.HasPrefix(lines[2], `  mnetd -up -invite "INVITE-LINK" [-name NAME]`) || !strings.Contains(lines[2], "quotes") {
		t.Errorf("first usage line is not the quoted invite form: %q", lines[2])
	}
	if !strings.HasPrefix(lines[3], "  mnetd -up -server https://control.example.com -network mynet [-auth-key KEY] [-name NAME]") {
		t.Errorf("second usage line is not the flag form: %q", lines[3])
	}
	// The full flag list still follows.
	for _, flag := range []string{"\n  -invite string\n", "\n  -state string\n", "\n  -up\n"} {
		if !strings.Contains(output.String(), flag) {
			t.Errorf("mnetd -h no longer lists %q", strings.TrimSpace(flag))
		}
	}
}
