package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// stateMulties stands in for Multies' state routes for these tests: one
// scope, the write decisions of the contract, and a switch to make reads
// fail.
type stateMulties struct {
	srv *httptest.Server

	mu                sync.Mutex
	failReads         bool
	generation, epoch int64
	writeID, blob     string
	puts              []string // "claim" or "write"
}

func newStateMulties(t *testing.T) *stateMulties {
	m := &stateMulties{}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *stateMulties) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.URL.Path != "/api/mnet/service/state" || r.Header.Get("Authorization") != "Bearer "+fixtureMultiesSecret {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method == http.MethodGet {
		if m.failReads {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if m.generation == 0 {
			w.Header().Set("X-Mnet-State-Exists", "false")
			return
		}
		sum := sha256.Sum256([]byte(m.blob))
		w.Header().Set("X-Mnet-State-Exists", "true")
		w.Header().Set("X-Mnet-State-Generation", strconv.FormatInt(m.generation, 10))
		w.Header().Set("X-Mnet-State-Epoch", strconv.FormatInt(m.epoch, 10))
		w.Header().Set("X-Mnet-State-Write-Id", m.writeID)
		w.Header().Set("X-Mnet-State-Sha256", base64.RawURLEncoding.EncodeToString(sum[:]))
		io.WriteString(w, m.blob)
		return
	}
	base, _ := strconv.ParseInt(r.Header.Get("X-Mnet-State-Base"), 10, 64)
	claim := r.Header.Get("X-Mnet-State-Claim") == "true"
	epoch, _ := strconv.ParseInt(r.Header.Get("X-Mnet-State-Epoch"), 10, 64)
	id := r.Header.Get("X-Mnet-State-Write-Id")
	answer := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	switch {
	case id == m.writeID:
	case !claim && m.epoch > epoch:
		answer(409, map[string]any{"error": map[string]string{"code": "state_superseded"}, "generation": m.generation, "epoch": m.epoch})
		return
	case base != m.generation || (!claim && (epoch != m.epoch || base == 0)):
		answer(412, map[string]any{"error": map[string]string{"code": "state_conflict"}, "generation": m.generation, "epoch": m.epoch})
		return
	default:
		m.generation, m.writeID, m.blob = base+1, id, string(raw)
		if claim {
			m.epoch++
			m.puts = append(m.puts, "claim")
		} else {
			m.puts = append(m.puts, "write")
		}
	}
	answer(200, map[string]int64{"generation": m.generation, "epoch": m.epoch})
}

func (m *stateMulties) writes() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.puts...)
}

func fixtureStateKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// -state-store multies without everything it needs stops before listening,
// with one sentence that names what is missing and shows no secret.
func TestStateStoreMultiesNeedsItsSettings(t *testing.T) {
	key := fixtureStateKey(t)
	for _, c := range []struct {
		name string
		env  []string
		args []string
		want string
	}{
		{"no Multies", []string{"MNET_STATE_KEY=" + key}, nil, "-multies-url"},
		{"no secret", []string{"MNET_STATE_KEY=" + key, "MNET_MULTIES_URL=http://127.0.0.1:9"}, nil, "service secret"},
		{"no key", []string{"MNET_MULTIES_URL=http://127.0.0.1:9", "MNET_MULTIES_SECRET=" + fixtureMultiesSecret}, nil, "MNET_STATE_KEY"},
		{"bad key", []string{"MNET_STATE_KEY=" + key[:40], "MNET_MULTIES_URL=http://127.0.0.1:9", "MNET_MULTIES_SECRET=" + fixtureMultiesSecret}, nil, "MNET_STATE_KEY"},
		{"bad previous key", []string{"MNET_STATE_KEY=" + key, "MNET_STATE_KEY_PREVIOUS=not-a-key", "MNET_MULTIES_URL=http://127.0.0.1:9", "MNET_MULTIES_SECRET=" + fixtureMultiesSecret}, nil, "MNET_STATE_KEY_PREVIOUS"},
		{"bad scope", []string{"MNET_STATE_KEY=" + key, "MNET_MULTIES_URL=http://127.0.0.1:9", "MNET_MULTIES_SECRET=" + fixtureMultiesSecret}, []string{"-state-scope", "Not_A_Scope"}, "-state-scope"},
		{"no scope", []string{"MNET_STATE_KEY=" + key, "MNET_MULTIES_URL=http://127.0.0.1:9", "MNET_MULTIES_SECRET=" + fixtureMultiesSecret}, []string{"-base-url", "https://control.example.test"}, "-state-scope"},
		{"bad store", nil, []string{"-state-store", "disk"}, "-state-store must be file or multies"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		args := append([]string{"-listen", "127.0.0.1:0", "-data", filepath.Join(t.TempDir(), "state.json"), "-admin-password", "fixture"}, c.args...)
		if c.name != "bad store" {
			args = append(args, "-state-store", "multies")
		}
		cmd := exec.CommandContext(ctx, os.Args[0], args...)
		cmd.Env = append([]string{"MNET_CONTROL_TEST_RUN_MAIN=1"}, c.env...)
		out, err := cmd.CombinedOutput()
		cancel()
		text := string(out)
		if err == nil || !strings.Contains(text, c.want) || strings.Contains(text, "listening on") || strings.Count(strings.TrimSpace(text), "\n") != 0 {
			t.Errorf("%s: started or failed without one plain reason: %v\n%s", c.name, err, text)
		}
		if strings.Contains(text, key) || strings.Contains(text, key[:40]) || strings.Contains(text, fixtureMultiesSecret) {
			t.Errorf("%s: a secret is in the output:\n%s", c.name, text)
		}
	}
}

func healthState(t *testing.T, base string) string {
	t.Helper()
	resp, err := http.Get(base + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("healthz %d", resp.StatusCode)
	}
	return resp.Header.Get("X-Mnet-State")
}

// The server listens at once, answers "starting" while it cannot read the
// state, then stores generation 1 with the default network by a claim and
// serves. The -data file is never written; the key never printed.
func TestStateStoreMultiesLoadsBeforeServing(t *testing.T) {
	m := newStateMulties(t)
	m.mu.Lock()
	m.failReads = true
	m.mu.Unlock()
	key := fixtureStateKey(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-listen", addr, "-data", filepath.Join(dir, "state.json"), "-admin-password", "fixture", "-default-network", "home", "-state-store", "multies", "-multies-url", m.srv.URL, "-state-scope", "control.test")
	cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1", "MNET_MULTIES_SECRET=" + fixtureMultiesSecret, "MNET_STATE_KEY=" + key}
	logs := &lockedBuffer{}
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	base := "http://" + addr
	deadline := time.Now().Add(20 * time.Second)
	for {
		if resp, err := http.Get(base + "/healthz"); err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not listening: %s", logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := healthState(t, base); got != "loading" {
		t.Fatalf("state %q while Multies cannot be read", got)
	}
	join := func() *http.Response {
		body := `{"network":"home","name":"phone","pubkey":"` + base64.StdEncoding.EncodeToString(make([]byte, 32)) + `"}`
		resp, err := http.Post(base+"/api/join", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if resp := join(); resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "5" {
		t.Fatalf("join while loading: %d %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if len(m.writes()) != 0 {
		t.Fatal("wrote while Multies could not be read")
	}
	m.mu.Lock()
	m.failReads = false
	m.mu.Unlock()
	for healthState(t, base) != "ready" {
		if time.Now().After(deadline.Add(20 * time.Second)) {
			t.Fatalf("never ready: %s", logs.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if resp := join(); resp.StatusCode != 200 {
		t.Fatalf("join when ready: %d\n%s", resp.StatusCode, logs.String())
	}
	if w := m.writes(); len(w) != 2 || w[0] != "claim" || w[1] != "write" {
		t.Fatalf("writes %v", w)
	}
	if _, err := os.Stat(filepath.Join(dir, "state.json")); !os.IsNotExist(err) {
		t.Fatal("the -data file was written")
	}
	// The audit line comes through the child's output pipe, which may lag the
	// answer to the join by a moment.
	out := logs.String()
	for end := time.Now().Add(5 * time.Second); !strings.Contains(out, `"event":"join"`) && time.Now().Before(end); out = logs.String() {
		time.Sleep(20 * time.Millisecond)
	}
	if strings.Contains(out, key) || strings.Contains(out, fixtureMultiesSecret) {
		t.Fatal("the state key or the service secret was printed")
	}
	if !strings.Contains(out, `"event":"join"`) {
		t.Fatalf("audit events are not on standard output:\n%s", out)
	}
}

func TestUsageDoesNotPrintTheStateKey(t *testing.T) {
	key := fixtureStateKey(t)
	cmd := exec.Command(os.Args[0], "-h")
	cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1", "MNET_STATE_KEY=" + key, "MNET_STATE_KEY_PREVIOUS=" + key}
	out, _ := cmd.CombinedOutput()
	if !strings.Contains(string(out), "-state-store") || !strings.Contains(string(out), "-state-scope") || strings.Contains(string(out), key) {
		t.Fatalf("usage:\n%s", out)
	}
}

// Joining through Multies with the state file is for a server on this
// machine only: on a public server the file loses every enrolled device
// at the next restart. Elsewhere -multies-url needs -state-store multies.
func TestMultiesWithTheStateFileOnlyOnThisMachine(t *testing.T) {
	for _, base := range []string{"https://control.example.test", "http://192.0.2.10:8080"} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0], "-listen", "127.0.0.1:0", "-data", filepath.Join(t.TempDir(), "state.json"), "-admin-password", "fixture", "-base-url", base)
		cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1", "MNET_MULTIES_URL=https://multies.example", "MNET_MULTIES_SECRET=" + fixtureMultiesSecret}
		out, err := cmd.CombinedOutput()
		cancel()
		text := string(out)
		if err == nil || !strings.Contains(text, "-state-store multies") || strings.Contains(text, "listening on") || strings.Contains(text, fixtureMultiesSecret) {
			t.Errorf("-base-url %s with the state file and Multies: %v\n%s", base, err, text)
		}
	}
	// On this machine it still starts (the existing start-up tests use the
	// default local origin); so does a public server without Multies.
	for _, base := range []string{"http://localhost:8080", "http://[::1]:8080"} {
		_, logs := startWithEnv(t, []string{"MNET_MULTIES_URL=http://127.0.0.1:9", "MNET_MULTIES_SECRET=" + fixtureMultiesSecret}, "-base-url", base)
		if !strings.Contains(logs.String(), "multies: ON") {
			t.Fatalf("-base-url %s: %s", base, logs.String())
		}
	}
	startWithEnv(t, nil, "-base-url", "https://control.example.test")
}
