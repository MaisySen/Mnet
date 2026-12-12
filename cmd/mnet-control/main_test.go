package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// Without -base-url the server advertises a local origin derived from
// -listen. That origin is the relay URL sent to devices and the only Origin
// the admin and account routes accept, so it must be a real URL for every
// listen form net.Listen takes, not only the bare ":port" default.
func TestDefaultPublicBaseFollowsListenAddress(t *testing.T) {
	for listen, want := range map[string]string{
		":8080":                 "http://localhost:8080",
		"0.0.0.0:8080":          "http://localhost:8080",
		"[::]:8080":             "http://localhost:8080",
		"127.0.0.1:9000":        "http://127.0.0.1:9000",
		"192.0.2.10:8080":       "http://192.0.2.10:8080",
		"[::1]:8080":            "http://[::1]:8080",
		"control.internal:8443": "http://control.internal:8443",
	} {
		if got, err := defaultPublicBase(listen); err != nil || got != want {
			t.Errorf("-listen %q: public base %q (%v), want %q", listen, got, err, want)
		}
	}
	for _, listen := range []string{"", "8080", "localhost", "[::1]"} {
		if got, err := defaultPublicBase(listen); err == nil {
			t.Errorf("-listen %q without a port produced %q", listen, got)
		}
	}
}

// The test binary doubles as the server so start-up behaviour can be
// observed without a separate build.
func TestMain(m *testing.M) {
	if os.Getenv("MNET_CONTROL_TEST_RUN_MAIN") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

// SSO is switched on by the issuer alone. Client or admission settings
// supplied without it leave the server on manual approval; the operator who
// set them must be told, not left to discover it from a device's join.
func TestOIDCSettingsWithoutIssuerAreReportedAtStartup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-listen", "127.0.0.1:0", "-data", filepath.Join(t.TempDir(), "state.json"), "-admin-password", "fixture", "-oidc-client-id", "client", "-oidc-allowed-email-domains", "example.com")
	cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1"}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	var log strings.Builder
	lines := bufio.NewScanner(stderr)
	for lines.Scan() {
		log.WriteString(lines.Text() + "\n")
		if strings.Contains(lines.Text(), "listening on") {
			break
		}
	}
	out := log.String()
	if !strings.Contains(out, "listening on") {
		t.Fatalf("server did not start: %s", out)
	}
	if !strings.Contains(out, "-oidc-client-id") || !strings.Contains(out, "-oidc-allowed-email-domains") || !strings.Contains(out, "-oidc-issuer") || strings.Contains(out, "-oidc-client-secret") {
		t.Fatalf("ignored SSO settings not reported at start-up: %s", out)
	}
}

// startControl runs this test binary as mnet-control on a free loopback
// port and returns its base URL once it answers.
func startControl(t *testing.T, args ...string) (base string, cmd *exec.Cmd, logs *lockedBuffer) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	cmd = exec.Command(os.Args[0], append([]string{"-listen", addr, "-data", filepath.Join(t.TempDir(), "state.json"), "-admin-password", "fixture"}, args...)...)
	cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1"}
	logs = &lockedBuffer{}
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	base = "http://" + addr
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
			return base, cmd, logs
		}
		if time.Now().After(deadline) {
			t.Fatalf("control did not start: %v\n%s", err, logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func joinKeyless(t *testing.T, base string, n byte) (int, netmap.JoinResponse) {
	t.Helper()
	key := make([]byte, 32)
	key[0] = n
	body, _ := json.Marshal(netmap.JoinRequest{Network: "home", Name: "device", PubKey: base64.StdEncoding.EncodeToString(key)})
	resp, err := http.Post(base+"/api/join", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out netmap.JoinResponse
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// The pending-request bounds are operator settings. The limit must reach
// the join route, and expiry must run by itself: a waiting device is
// released without any later join arriving to trigger it.
func TestPendingRequestFlagsBoundAndExpireRequests(t *testing.T) {
	base, _, logs := startControl(t, "-default-network", "home", "-max-pending-per-network", "1", "-pending-max-age", "2s")
	code, first := joinKeyless(t, base, 1)
	if code != 200 || first.Approved {
		t.Fatalf("first request: %d %+v", code, first)
	}
	if code, _ = joinKeyless(t, base, 2); code != http.StatusTooManyRequests {
		t.Fatalf("second request with -max-pending-per-network 1: %d\n%s", code, logs.String())
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		resp, err := http.Get(base + "/api/join/status?node_id=" + first.NodeID + "&token=" + first.NodeToken)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("request not expired by -pending-max-age 2s: status %d\n%s", resp.StatusCode, logs.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	if code, _ = joinKeyless(t, base, 3); code != 200 {
		t.Fatalf("request after expiry freed the queue: %d", code)
	}
}

func TestNegativePendingRequestFlagsStopStartup(t *testing.T) {
	for _, args := range [][]string{{"-max-pending-per-network", "-1"}, {"-pending-max-age", "-1h"}} {
		cmd := exec.Command(os.Args[0], append([]string{"-listen", "127.0.0.1:0", "-data", filepath.Join(t.TempDir(), "state.json"), "-admin-password", "fixture"}, args...)...)
		cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1"}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "cannot be negative") {
			t.Errorf("%v: started or failed without the reason: %v\n%s", args, err, out)
		}
	}
}

// The audit log limit is an operator setting. It must reach the server: a
// small limit leaves a kept file beside the log after a few events.
func TestAuditMaxBytesFlagRotatesTheLog(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	base, _, logs := startControl(t, "-data", state, "-default-network", "home", "-audit-max-bytes", "400")
	for i := byte(1); i <= 12; i++ {
		if code, _ := joinKeyless(t, base, i); code != 200 {
			t.Fatalf("join %d: %d\n%s", i, code, logs.String())
		}
	}
	current, err := os.Stat(state + ".audit.jsonl")
	if err != nil || current.Size() > 400 {
		t.Fatalf("audit log after 12 joins with -audit-max-bytes 400: %v %v", current, err)
	}
	if kept, err := os.Stat(state + ".audit.jsonl.1"); err != nil || kept.Size() == 0 || kept.Size() > 400 {
		t.Fatalf("kept audit log: %v %v", kept, err)
	}
}

func TestNegativeAuditMaxBytesStopsStartup(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-listen", "127.0.0.1:0", "-data", filepath.Join(t.TempDir(), "state.json"), "-admin-password", "fixture", "-audit-max-bytes", "-1")
	cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1"}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "-audit-max-bytes") || !strings.Contains(string(out), "cannot be negative") {
		t.Errorf("started or failed without the reason: %v\n%s", err, out)
	}
}

// Left alone, the limit is 10 MiB, and the usage text says what 0 means.
func TestAuditMaxBytesDefault(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-h")
	cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1"}
	out, _ := cmd.CombinedOutput()
	usage := string(out)
	at := strings.Index(usage, "-audit-max-bytes")
	if at < 0 || !strings.Contains(usage[at:], "default 10485760") || !strings.Contains(usage[at:], "0 for no limit") {
		t.Fatalf("usage does not describe -audit-max-bytes:\n%s", usage)
	}
}

// The app address is an operator setting that ends up in front of the
// people they invite. It must reach the invite page, and a value that is
// not an https address must stop start-up with the reason.
func TestAppURLFlagReachesTheInvitePage(t *testing.T) {
	page := func(base string) string {
		resp, err := http.Get(base + "/invite")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body bytes.Buffer
		body.ReadFrom(resp.Body)
		return body.String()
	}
	with, _, _ := startControl(t, "-app-url", "https://get.example.test/mnet?from=invite&lang=en")
	if got := page(with); !strings.Contains(got, `href="https://get.example.test/mnet?from=invite&amp;lang=en"`) || !strings.Contains(got, ">Get the app</a>") {
		t.Fatalf("-app-url did not reach the invite page: %s", got)
	}
	without, _, _ := startControl(t)
	if got := page(without); strings.Contains(got, "Get the app") || strings.Contains(got, "https://") {
		t.Fatalf("a server without -app-url offers an app link: %s", got)
	}
}

func TestBadAppURLStopsStartup(t *testing.T) {
	for _, value := range []string{"http://get.example.test/mnet", "get.example.test", "https://user:pw@get.example.test/", "javascript:alert(1)"} {
		cmd := exec.Command(os.Args[0], "-listen", "127.0.0.1:0", "-data", filepath.Join(t.TempDir(), "state.json"), "-admin-password", "fixture", "-app-url", value)
		cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1"}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "-app-url") || !strings.Contains(string(out), "https://") || strings.Contains(string(out), "listening on") {
			t.Errorf("-app-url %q: started or failed without the reason: %v\n%s", value, err, out)
		}
	}
}
