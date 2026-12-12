//go:build !windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/invite"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

func TestCLIInviteProcess(t *testing.T) {
	if os.Getenv("MNET_INVITE_TEST_PROCESS") != "1" {
		return
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("MNET_INVITE_TEST_ARGS")), &args); err != nil {
		t.Fatal(err)
	}
	os.Args = append([]string{"mnet"}, args...)
	main()
	os.Exit(0)
}

// runInviteCLI runs the real command line in its own process, with the
// arguments exactly as a shell would hand them over after quoting.
func runInviteCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	encoded, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLIInviteProcess$")
	command.Env = append(os.Environ(), "MNET_INVITE_TEST_PROCESS=1", "MNET_INVITE_TEST_ARGS="+string(encoded))
	output, err := command.CombinedOutput()
	return string(output), err
}

// lockedLog collects daemon log lines written from several goroutines.
type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// inviteControl is a real control plane with one network named home. Its
// invites come from the same endpoint the dashboard uses.
type inviteControl struct {
	t         *testing.T
	base      string
	cookie    string
	networkID string
}

func newInviteControl(t *testing.T) *inviteControl {
	t.Helper()
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	// The server writes its own address into each invite, so it must know
	// that address before it starts.
	listener := httptest.NewUnstartedServer(nil)
	server, _, err := control.NewServer(store, relay.NewHub(), "http://"+listener.Listener.Addr().String(), "pw")
	if err != nil {
		t.Fatal(err)
	}
	listener.Config.Handler = server.Handler()
	listener.Start()
	t.Cleanup(listener.Close)
	c := &inviteControl{t: t, base: listener.URL}
	body, _ := json.Marshal(map[string]string{"password": "pw"})
	login, err := http.Post(c.base+"/admin/api/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	login.Body.Close()
	if len(login.Cookies()) == 0 {
		t.Fatal("admin login set no session")
	}
	c.cookie = login.Cookies()[0].String()
	var network netmap.Network
	c.post("/admin/api/networks", map[string]string{"name": "home"}, &network)
	c.networkID = network.ID
	return c
}

func (c *inviteControl) post(path string, body, out any) {
	c.t.Helper()
	encoded, _ := json.Marshal(body)
	request, _ := http.NewRequest(http.MethodPost, c.base+path, bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Cookie", c.cookie)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		c.t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK {
		c.t.Fatalf("%s: HTTP %d %s", path, response.StatusCode, raw)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		c.t.Fatal(err)
	}
}

// invite asks for an invite the way the dashboard's Add a device button
// does, and returns the link and the one-time key inside it.
func (c *inviteControl) invite() (link, key string) {
	c.t.Helper()
	var created struct {
		Link string `json:"link"`
	}
	c.post("/admin/api/invites", map[string]any{"network_id": c.networkID}, &created)
	server, network, key, err := invite.Parse(created.Link)
	if err != nil || server != c.base || network != "home" {
		c.t.Fatalf("dashboard invite: server=%q network=%q err=%v", server, network, err)
	}
	return created.Link, key
}

// startInviteDaemon runs a real daemon on an in-memory tunnel with its own
// state directory and local API, and returns that directory.
func startInviteDaemon(t *testing.T) string {
	t.Helper()
	_, state := startInviteNode(t)
	return state
}

// startInviteNode is startInviteDaemon for a test that also needs the
// daemon, to hand it the tunnel of a second start.
func startInviteNode(t *testing.T) (*daemon.Daemon, string) {
	t.Helper()
	// Short path: the local API socket lives in it.
	state, err := os.MkdirTemp("", "mnet-invite-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(state) })
	d, err := daemon.New(daemon.Config{StateDir: state, TUN: tuntest.NewChannelTUN().TUN(), ManagedIface: false})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan error, 1)
	done := make(chan error, 1)
	go func() { done <- d.ServeLocalAPIContext(ctx, ready) }()
	if err := <-ready; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		d.Close()
		<-done
	})
	return d, state
}

// The whole point of an invite: one quoted argument joins a computer. Two
// computers each use their own invite for the same network and then list
// each other. The one-time key is in the link and nowhere else: not in
// what the command prints, not in status, not in the daemon log.
func TestInviteLinkJoinsTwoComputersEndToEnd(t *testing.T) {
	logs := &lockedLog{}
	previous := log.Writer()
	log.SetOutput(logs)
	defer log.SetOutput(previous)

	controlPlane := newInviteControl(t)
	host := strings.TrimPrefix(controlPlane.base, "http://")
	var secrets []string
	var printed strings.Builder
	states := map[string]string{}
	for _, name := range []string{"laptop", "desk"} {
		link, key := controlPlane.invite()
		secrets = append(secrets, key)
		state := startInviteDaemon(t)
		states[name] = state
		output, err := runInviteCLI(t, "--state", state, "up", link, "--name", name)
		printed.WriteString(output)
		if err != nil {
			t.Fatalf("mnet up with an invite for %s: %v\n%s", name, err, output)
		}
		if first, _, _ := strings.Cut(output, "\n"); first != "Joining home on "+host {
			t.Fatalf("first line for %s = %q, want %q", name, first, "Joining home on "+host)
		}
		if !strings.Contains(output, "\nConnected to home as "+name+" (100.") {
			t.Fatalf("mnet up for %s did not say it connected:\n%s", name, output)
		}
	}
	status := func(name string, extra ...string) string {
		t.Helper()
		output, err := runInviteCLI(t, append([]string{"--state", states[name], "status"}, extra...)...)
		printed.WriteString(output)
		if err != nil {
			t.Fatalf("mnet status for %s: %v\n%s", name, err, output)
		}
		return output
	}
	for name, other := range map[string]string{"laptop": "desk", "desk": "laptop"} {
		deadline := time.Now().Add(30 * time.Second)
		for {
			output := status(name)
			if strings.Contains(output, "status:  up\n") && strings.Contains(output, "network: home\n") &&
				strings.Contains(output, "server:  "+controlPlane.base+"\n") && strings.Contains(output, "this node: "+name+" (") &&
				strings.Contains(output, "\n"+other+" ") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s never showed itself up in home beside %s:\n%s", name, other, output)
			}
			time.Sleep(100 * time.Millisecond)
		}
		status(name, "--json")
	}
	everything := printed.String() + logs.String()
	for _, key := range secrets {
		if strings.Contains(everything, key) || strings.Contains(everything, url.QueryEscape(key)) {
			t.Fatal("the invite's one-time key appeared in command output or the daemon log")
		}
	}
	if !strings.Contains(printed.String(), `"status": "up"`) && !strings.Contains(printed.String(), `"status":"up"`) {
		t.Fatalf("status --json did not report up:\n%s", printed.String())
	}
}

// A refused invite is decided from the words alone: nothing is asked of the
// daemon, so the answer is about the link even when no daemon is running.
func TestCLIRefusesABadInviteBeforeAskingTheDaemon(t *testing.T) {
	empty := t.TempDir()
	cut, _, _ := strings.Cut(fixtureInvite("https://control.example.com"), "&")
	for _, args := range [][]string{
		{"up", "home"},
		{"up", cut},
		{"up", fixtureInvite("https://control.example.com"), "--network", "office"},
		{"up", "--server", fixtureInvite("https://control.example.com")},
	} {
		output, err := runInviteCLI(t, append([]string{"--state", empty}, args...)...)
		if err == nil || !strings.HasPrefix(output, "mnet: ") || !strings.Contains(output, "invite link") {
			t.Errorf("mnet %q: err=%v output=%q", args, err, output)
		}
		if strings.Contains(output, "daemon") || strings.Contains(output, fixtureInviteKey) {
			t.Errorf("mnet %q reached for the daemon or repeated the key: %q", args, output)
		}
	}
}

// An invite works once. Using it again on another computer must fail out
// loud: a non-zero exit and a sentence about the invite, not "starting up".
func TestUsedInviteFailsOutLoud(t *testing.T) {
	logs := &lockedLog{}
	previous := log.Writer()
	log.SetOutput(logs)
	defer log.SetOutput(previous)

	controlPlane := newInviteControl(t)
	link, key := controlPlane.invite()
	if output, err := runInviteCLI(t, "--state", startInviteDaemon(t), "up", link, "--name", "first"); err != nil {
		t.Fatalf("first use of the invite: %v\n%s", err, output)
	}
	output, err := runInviteCLI(t, "--state", startInviteDaemon(t), "up", link, "--name", "second")
	if err == nil {
		t.Fatalf("a used invite exited successfully:\n%s", output)
	}
	if !strings.Contains(output, "mnet: this invite has already been used or has expired") {
		t.Fatalf("a used invite was not explained:\n%s", output)
	}
	if strings.Contains(output, "Connected") || strings.Contains(output, key) || strings.Contains(output, "auth key") {
		t.Fatalf("a used invite printed the wrong thing:\n%s", output)
	}
}

// A computer that joined one network leaves it with `mnet leave` and then
// joins a network on another server with the same daemon and state
// directory. Leaving twice is not an error.
func TestLeaveThenJoinAnotherServerEndToEnd(t *testing.T) {
	first, second := newInviteControl(t), newInviteControl(t)
	d, state := startInviteNode(t)
	link, _ := first.invite()
	if output, err := runInviteCLI(t, "--state", state, "up", link, "--name", "roamer"); err != nil || !strings.Contains(output, "Connected to home as roamer") {
		t.Fatalf("first join: %v\n%s", err, output)
	}
	other, _ := second.invite()
	output, err := runInviteCLI(t, "--state", state, "up", other, "--name", "roamer")
	if err == nil || !strings.Contains(output, "already enrolled") {
		t.Fatalf("joining another server without leaving: %v\n%s", err, output)
	}
	output, err = runInviteCLI(t, "--state", state, "leave")
	if err != nil || !strings.HasPrefix(output, "Left home") || strings.Count(output, "\n") != 1 {
		t.Fatalf("leave: %v\n%s", err, output)
	}
	output, err = runInviteCLI(t, "--state", state, "status")
	if err != nil || !strings.HasPrefix(output, "status:  down\n") || strings.Contains(output, "home") {
		t.Fatalf("status after leave: %v\n%s", err, output)
	}
	output, err = runInviteCLI(t, "--state", state, "leave")
	if err != nil || output != "This device is not on a network.\n" {
		t.Fatalf("second leave: %v\n%q", err, output)
	}
	// The first start consumed the in-memory tunnel; the second needs its own.
	if err := d.SetTUN(tuntest.NewChannelTUN().TUN()); err != nil {
		t.Fatal(err)
	}
	output, err = runInviteCLI(t, "--state", state, "up", other, "--name", "roamer")
	if err != nil || !strings.Contains(output, "Connected to home as roamer") {
		t.Fatalf("join on the second server after leaving: %v\n%s", err, output)
	}
	output, err = runInviteCLI(t, "--state", state, "leave", "now")
	if err == nil || !strings.Contains(output, "no arguments") {
		t.Fatalf("leave with a trailing word: %v\n%s", err, output)
	}
}

// `mnet up` on a computer that cannot reach its server yet says so at once,
// ends with status 75, and leaves the daemon trying: when the server comes
// back the computer connects without anyone running the command again.
func TestUpKeepsTryingWhileTheServerIsUnreachableEndToEnd(t *testing.T) {
	store, err := control.Open(t.TempDir() + "/control.json")
	if err != nil {
		t.Fatal(err)
	}
	network, err := store.CreateNetwork("home")
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAuthKey(network.ID, "fixture", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	// An address nothing listens on yet.
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	reserved.Close()

	state := startInviteDaemon(t)
	output, err := runInviteCLI(t, "--state", state, "up", "--server", "http://"+address, "--network", "home", "--auth-key", key.Key, "--name", "laptop")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 75 {
		t.Fatalf("up with the server unreachable: %v\n%s", err, output)
	}
	want := "Can't reach " + address + " yet. Mnet keeps trying; `mnet status` shows progress and `mnet down` stops it.\n"
	if output != want {
		t.Fatalf("up printed %q, want %q", output, want)
	}
	output, err = runInviteCLI(t, "--state", state, "status")
	if err != nil || !strings.Contains(output, "retry:   start attempt") || strings.Contains(output, key.Key) {
		t.Fatalf("status while retrying: %v\n%s", err, output)
	}

	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Skipf("the reserved address was taken: %v", err)
	}
	server, _, err := control.NewServer(store, relay.NewHub(), "http://"+address, "pw")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(server.Handler())
	ts.Listener.Close()
	ts.Listener = listener
	ts.Start()
	defer func() {
		// The daemon outlives this function and holds a long poll open.
		ts.CloseClientConnections()
		ts.Close()
	}()
	output, err = runInviteCLI(t, "--state", state, "wait", "--timeout", "45s")
	if err != nil || !strings.HasPrefix(output, "up: ") {
		t.Fatalf("the daemon did not connect once the server was back: %v\n%s", err, output)
	}
	// Asking again on a connected computer is a success.
	output, err = runInviteCLI(t, "--state", state, "up")
	if err != nil || !strings.Contains(output, "Connected to home as laptop") {
		t.Fatalf("up on the connected computer: %v\n%s", err, output)
	}
}

// `mnet down` ends the retrying that an unanswered `mnet up` left behind.
func TestDownStopsAnUpThatIsStillTryingEndToEnd(t *testing.T) {
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	reserved.Close()
	state := startInviteDaemon(t)
	output, err := runInviteCLI(t, "--state", state, "up", "--server", "http://"+address, "--network", "home")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 75 || !strings.HasPrefix(output, "Can't reach "+address+" yet.") {
		t.Fatalf("up with the server unreachable: %v\n%s", err, output)
	}
	if output, err = runInviteCLI(t, "--state", state, "down"); err != nil || output != "down\n" {
		t.Fatalf("down: %v\n%s", err, output)
	}
	output, err = runInviteCLI(t, "--state", state, "status")
	if err != nil || strings.Contains(output, "retry:") || !strings.HasPrefix(output, "status:  down\n") {
		t.Fatalf("status after down: %v\n%s", err, output)
	}
}
